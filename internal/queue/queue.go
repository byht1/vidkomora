package queue

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"vidkomora/internal/apperr"
	"vidkomora/internal/ffmpeg"
	"vidkomora/internal/library"
	"vidkomora/internal/media"
	"vidkomora/internal/settings"
	"vidkomora/internal/store"
	"vidkomora/internal/ytdlp"
)

var (
	errCanceled = errors.New("canceled by the user")
	errShutdown = errors.New("shutting down")
	// ErrNotFound means no such job or file for this user.
	ErrNotFound = errors.New("not_found")
	// ErrState means the action does not fit the state of the job.
	ErrState = errors.New("wrong_state")
)

// Manager owns the queue.
type Manager struct {
	DB       *store.DB
	Settings *settings.Settings
	Engine   *ytdlp.Runner
	Tools    *ffmpeg.Tools
	Library  *library.Store
	Tmp      string       // work folders
	Config   string       // cookies and thumbnails
	Fetch    *http.Client // thumbnails, behind the egress policy
	Stall    time.Duration

	mu       sync.Mutex
	runs     map[string]*run
	coding   int           // active conversions
	changed  chan struct{} // closed when a conversion slot may be free
	stopping bool
	reading  map[string]int // open device files per job
	quit     chan struct{}
	wg       sync.WaitGroup

	subMu sync.Mutex
	subs  map[chan Event]int64
}

type run struct {
	cancel   context.CancelCauseFunc
	done     chan struct{}
	network  bool // holds a download slot
	progress Progress
}

// Start recovers interrupted jobs and begins to work.
func (m *Manager) Start() error {
	m.runs, m.subs, m.changed = map[string]*run{}, map[chan Event]int64{}, make(chan struct{})
	m.reading, m.quit = map[string]int{}, make(chan struct{})
	if m.Stall == 0 {
		m.Stall = 10 * time.Minute
	}
	if _, err := m.DB.Exec("UPDATE jobs SET state=? WHERE state=?", Queued, Running); err != nil {
		return err
	}
	keep := map[string]bool{}
	rows, err := m.DB.Query("SELECT id FROM jobs WHERE state IN (?,?,?) OR json_extract(data,'$.kept_since')>0", Queued, Failed, NeedsDecision)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		keep[id] = true
	}
	rows.Close()
	dirs, _ := os.ReadDir(m.jobsDir())
	for _, d := range dirs {
		if !keep[d.Name()] {
			_ = os.RemoveAll(filepath.Join(m.jobsDir(), d.Name()))
		}
	}
	m.Settings.OnChange(func() { m.freed(); m.pump() })
	m.wg.Go(m.reapLoop)
	m.pump()
	return nil
}

// Stop ends all processes. The jobs continue after the next start.
func (m *Manager) Stop() {
	m.mu.Lock()
	if !m.stopping {
		close(m.quit)
	}
	m.stopping = true
	for _, r := range m.runs {
		r.cancel(errShutdown)
	}
	m.mu.Unlock()
	m.wg.Wait()
}

func (m *Manager) jobsDir() string      { return filepath.Join(m.Tmp, "jobs") }
func (m *Manager) dir(id string) string { return filepath.Join(m.jobsDir(), id) }
func (m *Manager) Thumb(id string) string {
	return filepath.Join(m.Config, "thumbnails", filepath.Base(id))
}
func (m *Manager) Cookie(id string) string {
	return filepath.Join(m.Config, "cookies", filepath.Base(id))
}

// --- storage ---

type scanner interface{ Scan(...any) error }

const jobCols = "id,user_id,state,position,data,created_at"

func scanJob(s scanner) (*Job, error) {
	var r record
	var id, state, data string
	var user, pos, created int64
	if err := s.Scan(&id, &user, &state, &pos, &data, &created); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if err := json.Unmarshal([]byte(data), &r); err != nil {
		return nil, err
	}
	j := r.Job
	j.ID, j.UserID, j.State, j.Position, j.CreatedAt = id, user, state, pos, created
	j.Accepted, j.Claim, j.Size, j.Encoder, j.Ready = r.Accepted, r.Claim, r.Size, r.Encoder, r.Ready
	return &j, nil
}

func (m *Manager) save(j *Job) error {
	r := record{Job: *j, Accepted: j.Accepted, Claim: j.Claim, Size: j.Size, Encoder: j.Encoder, Ready: j.Ready}
	r.Progress, r.ExpiresAt = nil, 0
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = m.DB.Exec(`INSERT INTO jobs(`+jobCols+`) VALUES(?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET state=excluded.state, position=excluded.position, data=excluded.data`,
		j.ID, j.UserID, j.State, j.Position, string(b), j.CreatedAt)
	return err
}

func (m *Manager) update(j *Job) {
	if err := m.save(j); err != nil {
		slog.Error("cannot save job", "job", j.ID, "error", err)
	}
	m.publish(j)
}

func (m *Manager) live(j *Job) *Job {
	if j.KeptSince > 0 {
		c := *j
		c.ExpiresAt = c.KeptSince + m.keepMillis()
		return &c
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.runs[j.ID]; r != nil && j.State == Running {
		p := r.progress
		c := *j
		c.Progress = &p
		return &c
	}
	return j
}

// Get returns one job.
func (m *Manager) Get(user int64, id string) (*Job, error) {
	j, err := scanJob(m.DB.QueryRow("SELECT "+jobCols+" FROM jobs WHERE id=? AND user_id=?", id, user))
	if err != nil {
		return nil, err
	}
	return m.live(j), nil
}

// List returns the active jobs and the latest finished ones.
func (m *Manager) List(user int64) ([]*Job, error) {
	rows, err := m.DB.Query("SELECT "+jobCols+" FROM jobs WHERE user_id=? ORDER BY state IN ('completed','canceled'), position DESC LIMIT 1500", user)
	if err != nil {
		return nil, err
	}
	out := []*Job{}
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, j)
	}
	rows.Close()
	for i := range out {
		out[i] = m.live(out[i])
	}
	return out, rows.Err()
}

// --- events ---

// Subscribe returns events of one user.
func (m *Manager) Subscribe(user int64) (<-chan Event, func()) {
	c := make(chan Event, 256)
	m.subMu.Lock()
	m.subs[c] = user
	m.subMu.Unlock()
	return c, func() {
		m.subMu.Lock()
		defer m.subMu.Unlock()
		if _, ok := m.subs[c]; ok {
			delete(m.subs, c)
			close(c)
		}
	}
}

func (m *Manager) emit(user int64, typ string, data any) {
	m.subMu.Lock()
	defer m.subMu.Unlock()
	for c, u := range m.subs {
		if u != user {
			continue
		}
		select {
		case c <- Event{Type: typ, Data: data}:
		default: // too slow: it reconnects and gets a full snapshot
			delete(m.subs, c)
			close(c)
		}
	}
}

// publish sends a copy, because the worker keeps changing its job.
func (m *Manager) publish(j *Job) {
	c := *m.live(j)
	m.emit(j.UserID, "job", &c)
}

// --- commands ---

// Add puts requests at the end of the queue.
func (m *Manager) Add(user int64, reqs []Request, infos []Info, thumbs []string) ([]*Job, error) {
	out := make([]*Job, 0, len(reqs))
	base := time.Now().UnixMicro()
	for i, r := range reqs {
		j := &Job{ID: strings.ToLower(rand.Text()[:16]), UserID: user, State: Queued, Position: base + int64(i), CreatedAt: store.Now(), Request: r, Info: infos[i]}
		if thumbs[i] != "" {
			j.Info.Thumb = copyFile(thumbs[i], m.Thumb(j.ID)) == nil
		}
		if err := m.save(j); err != nil {
			return out, err
		}
		m.publish(j)
		out = append(out, j)
	}
	m.pump()
	return out, nil
}

// Cancel stops a job, its processes, and deletes its temporary files.
func (m *Manager) Cancel(user int64, id string) error {
	j, err := m.Get(user, id)
	if err != nil {
		return err
	}
	if j.State == Completed || j.State == Canceled {
		return ErrState
	}
	m.halt(id)
	// The job may have finished in the meantime.
	if j, err = m.Get(user, id); err != nil || j.State == Completed {
		return err
	}
	j.State, j.FinishedAt, j.Ready, j.Claim = Canceled, store.Now(), "", ""
	err = os.RemoveAll(m.dir(id))
	m.update(j)
	m.pump()
	return err
}

func (m *Manager) halt(id string) {
	m.mu.Lock()
	r := m.runs[id]
	if r == nil { // keep pump from starting it now
		_, _ = m.DB.Exec("UPDATE jobs SET state=? WHERE id=? AND state=?", Canceled, id, Queued)
	}
	m.mu.Unlock()
	if r != nil {
		r.cancel(errCanceled)
		<-r.done
	}
}

// Delete removes a job from the list. Library files stay.
func (m *Manager) Delete(user int64, id string) error {
	j, err := m.Get(user, id)
	if err != nil {
		return err
	}
	if j.State == Running || j.State == Queued {
		if err = m.Cancel(user, id); err != nil && !errors.Is(err, ErrState) {
			return err
		}
	}
	if _, err = m.DB.Exec("DELETE FROM jobs WHERE id=?", id); err != nil {
		return err
	}
	_ = os.RemoveAll(m.dir(id))
	_ = os.Remove(m.Thumb(id))
	m.emit(user, "job_removed", map[string]string{"id": id})
	return nil
}

// Retry queues a failed or canceled job again. Partial files are reused.
func (m *Manager) Retry(user int64, id string) error {
	j, err := m.Get(user, id)
	if err != nil {
		return err
	}
	if j.State != Failed && j.State != Canceled && !(j.State == Completed && j.Expired) {
		return ErrState
	}
	return m.requeue(j)
}

func (m *Manager) requeue(j *Job) error {
	j.State, j.ErrorCode, j.ErrorDetail, j.FinishedAt, j.Mismatch, j.Probe = Queued, "", "", 0, nil, nil
	j.Expired = false
	if err := m.save(j); err != nil {
		return err
	}
	m.publish(j)
	m.pump()
	return nil
}

// Accept publishes a file that differs from the promise.
func (m *Manager) Accept(user int64, id string) error {
	j, err := m.Get(user, id)
	if err != nil {
		return err
	}
	if j.State != NeedsDecision || j.Ready == "" {
		return ErrState
	}
	j.Accepted = true
	return m.requeue(j)
}

// Replace answers a decision with a new choice.
func (m *Manager) Replace(user int64, id string, r Request, info Info) error {
	j, err := m.Get(user, id)
	if err != nil {
		return err
	}
	if j.State != NeedsDecision && j.State != Failed {
		return ErrState
	}
	if err = os.RemoveAll(m.dir(id)); err != nil {
		return err
	}
	r.Playlist, r.Index = j.Request.Playlist, j.Request.Index
	info.Thumb = j.Info.Thumb
	j.Request, j.Info, j.Ready, j.Accepted = r, info, "", false
	return m.requeue(j)
}

// --- scheduling ---

func (m *Manager) pump() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for !m.stopping {
		n := 0
		for _, r := range m.runs {
			if r.network {
				n++
			}
		}
		if n >= m.Settings.Int("max_downloads") {
			return
		}
		j, err := scanJob(m.DB.QueryRow("SELECT "+jobCols+" FROM jobs WHERE state=? ORDER BY position LIMIT 1", Queued))
		if err != nil {
			if !errors.Is(err, ErrNotFound) {
				slog.Error("cannot read the queue", "error", err)
			}
			return
		}
		ctx, cancel := context.WithCancelCause(context.Background())
		r := &run{cancel: cancel, done: make(chan struct{}), network: true, progress: Progress{Stage: StageAnalyzing, Percent: -1}}
		j.State = Running
		j.Attempts++
		if err = m.save(j); err != nil {
			slog.Error("cannot start job", "job", j.ID, "error", err)
			cancel(nil)
			return
		}
		m.runs[j.ID] = r
		m.wg.Go(func() {
			err := m.work(ctx, j, r)
			m.finish(ctx, j, r, err)
			cancel(nil)
			m.pump()
		})
	}
}

type decision struct{ code string }

func (d decision) Error() string { return d.code }

func (m *Manager) finish(ctx context.Context, j *Job, r *run, err error) {
	m.mu.Lock()
	delete(m.runs, j.ID)
	m.mu.Unlock()
	defer close(r.done)
	var d decision
	switch {
	case errors.Is(err, errShutdown), errors.Is(err, errCanceled):
		return // Start requeues; Cancel writes the final state
	case err == nil:
		j.State = Completed
		if len(j.Files) == 0 {
			_ = os.RemoveAll(m.dir(j.ID))
		}
	case errors.As(err, &d):
		j.State, j.ErrorCode = NeedsDecision, d.code
	default:
		j.State = Failed
		j.ErrorCode, j.ErrorDetail = apperr.CodeOf(err)
		slog.Warn("job failed", "job", j.ID, "code", j.ErrorCode, "detail", j.ErrorDetail)
	}
	j.FinishedAt = store.Now()
	m.update(j)
}

func (m *Manager) stage(j *Job, r *run, p Progress) {
	m.mu.Lock()
	r.progress = p
	m.mu.Unlock()
	m.publish(j)
}

func (m *Manager) freed() {
	m.mu.Lock()
	close(m.changed)
	m.changed = make(chan struct{})
	m.mu.Unlock()
}

// convertSlot waits for a conversion slot. The download slot is given back
// meanwhile, so a long conversion does not block the queue.
func (m *Manager) convertSlot(ctx context.Context, r *run) (release func(), err error) {
	m.mu.Lock()
	r.network = false
	m.mu.Unlock()
	go m.pump()
	for {
		m.mu.Lock()
		if m.coding < m.Settings.Int("max_transcodes") {
			m.coding++
			m.mu.Unlock()
			return func() {
				m.mu.Lock()
				m.coding--
				m.mu.Unlock()
				m.freed()
			}, nil
		}
		wait := m.changed
		m.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, context.Cause(ctx)
		case <-wait:
		}
	}
}

// --- thumbnails ---

// SaveThumbnail downloads a cover through the egress policy.
func (m *Manager) SaveThumbnail(ctx context.Context, url, path string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
		return errors.New("bad thumbnail link")
	}
	res, err := m.Fetch.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK || !imageRe.MatchString(http.DetectContentType(b)) {
		return errors.New("not an image")
	}
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

var imageRe = regexp.MustCompile(`^image/(jpeg|png|webp|gif)$`)

func copyFile(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o600)
}

func quality(p *media.Probe) string {
	if p.Class == 0 {
		return "audio"
	}
	return itoa(p.Class) + "p"
}
