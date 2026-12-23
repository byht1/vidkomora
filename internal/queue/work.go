package queue

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"vidkomora/internal/apperr"
	"vidkomora/internal/ffmpeg"
	"vidkomora/internal/library"
	"vidkomora/internal/media"
	"vidkomora/internal/naming"
	"vidkomora/internal/store"
	"vidkomora/internal/ytdlp"
)

func itoa(n int) string { return strconv.Itoa(n) }

func (m *Manager) minFree() int64 { return int64(m.Settings.Int("min_free_space_mb")) << 20 }

func (m *Manager) space(need int64, device bool) error {
	dirs := []string{m.Tmp, m.Library.Dir}
	if device {
		dirs = dirs[:1]
	}
	for _, d := range dirs {
		if free, err := library.FreeBytes(d); err == nil && free < need+m.minFree() {
			return apperr.New("disk_full", "")
		}
	}
	return nil
}

func dirSize(dir string) (n int64) {
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if i, err := d.Info(); err == nil {
				n += i.Size()
			}
		}
		return nil
	})
	return n
}

func (m *Manager) work(ctx context.Context, j *Job, r *run) error {
	// A crash after the file became visible must not download it again.
	if j.Claim != "" {
		if s, err := m.Library.Stat(j.Claim); err == nil && s.Size() == j.Size && j.Probe != nil {
			return m.record(j, nil)
		}
		j.Claim = ""
	}
	dir := m.dir(j.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return apperr.Classify("ERROR: " + err.Error())
	}
	if j.Accepted && j.Ready != "" {
		return m.verifyAndPublish(ctx, j, r, filepath.Join(dir, j.Ready))
	}
	cookies := ""
	if j.Request.CookieID != "" {
		cookies = m.Cookie(j.Request.CookieID)
	}
	if j.Request.Option == nil {
		m.stage(j, r, Progress{Stage: StageAnalyzing, Percent: -1})
		if err := m.choose(ctx, j, cookies); err != nil {
			return err
		}
		if err := m.save(j); err != nil {
			return err
		}
	}
	o := *j.Request.Option
	if o.NeedsConfirm() && !j.Request.AllowTranscode {
		return decision{"transcode_needed"}
	}
	maxSize := int64(m.Settings.Int("max_file_size_mb")) << 20
	if maxSize > 0 && o.Size > maxSize {
		return apperr.New("too_large", "")
	}
	if err := m.space(o.Size, j.Request.ToDevice); err != nil {
		return err
	}

	res, err := m.download(ctx, j, r, ytdlp.Job{URL: j.Request.URL, Dir: dir, Option: o, Extras: j.Request.Extras, Cookies: cookies, MaxSize: maxSize})
	if err != nil {
		if code, _ := apperr.CodeOf(err); code == "format_unavailable" && context.Cause(ctx) == nil {
			return decision{"quality_gone"} // never replaced silently
		}
		return err
	}
	file := res.File
	if o.VideoID != "" && o.Action != media.Copy {
		if file, err = m.convert(ctx, j, r, res); err != nil {
			return err
		}
	}
	return m.verifyAndPublish(ctx, j, r, file)
}

// choose applies the stored rules when nobody picked an option by hand.
func (m *Manager) choose(ctx context.Context, j *Job, cookies string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	a, err := m.Engine.Analyze(ctx, j.Request.URL, false, cookies)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return apperr.New("stalled", "")
		}
		return err
	}
	if a.Kind != "video" {
		return apperr.New("nested_playlist", "")
	}
	thumb := j.Info.Thumb
	j.Info = InfoOf(a)
	j.Info.Thumb = thumb || a.Thumbnail != "" && m.SaveThumbnail(ctx, a.Thumbnail, m.Thumb(j.ID)) == nil
	opts, err := media.Options(a, j.Request.Profile, j.Request.Container)
	if err != nil {
		return apperr.New("bad_request", err.Error())
	}
	o, why := media.Pick(opts, j.Request.Height, j.Request.AllowLower, j.Request.AllowTranscode)
	if why != "" {
		return decision{why}
	}
	j.Request.Option = &o
	return nil
}

// download runs yt-dlp and watches for silence, free space and size.
func (m *Manager) download(ctx context.Context, j *Job, r *run, job ytdlp.Job) (*ytdlp.Result, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var last atomic.Int64
	var post atomic.Bool // merging may be silent for long
	last.Store(time.Now().UnixNano())
	go func() {
		t := time.NewTicker(min(2*time.Second, m.Stall/2))
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			if !post.Load() && time.Since(time.Unix(0, last.Load())) > m.Stall {
				cancel(apperr.New("stalled", ""))
			}
			if free, err := library.FreeBytes(m.Tmp); err == nil && free < m.minFree() {
				cancel(apperr.New("disk_full", ""))
			}
			// Merging needs both the parts and the result.
			if job.MaxSize > 0 && dirSize(job.Dir) > job.MaxSize*5/2 {
				cancel(apperr.New("too_large", ""))
			}
		}
	}()
	m.stage(j, r, Progress{Stage: StageDownloading})
	parts := 1.0
	if job.Option.VideoID != "" && job.Option.AudioID != "" {
		parts = 2
	}
	return m.Engine.Download(ctx, job, func(p ytdlp.Progress) {
		last.Store(time.Now().UnixNano())
		if p.Stage != "" {
			post.Store(true)
			m.stage(j, r, Progress{Stage: StageProcessing, Percent: -1})
			return
		}
		post.Store(false)
		out := Progress{Stage: StageDownloading, Percent: -1, Speed: p.Speed, ETA: p.ETA}
		if p.Fraction >= 0 {
			// The picture is the large part: count it as 90 %.
			switch {
			case parts == 1:
				out.Percent = p.Fraction * 100
			case p.Part <= 1:
				out.Percent = p.Fraction * 90
			default:
				out.Percent = 90 + p.Fraction*10
			}
		}
		m.stage(j, r, out)
	})
}

func (m *Manager) convert(ctx context.Context, j *Job, r *run, res *ytdlp.Result) (string, error) {
	m.stage(j, r, Progress{Stage: StageWaiting, Percent: -1})
	release, err := m.convertSlot(ctx, r)
	if err != nil {
		return "", err
	}
	defer release()
	src, err := m.Tools.Probe(ctx, res.File)
	if err != nil {
		return "", err
	}
	o := *j.Request.Option
	out := filepath.Join(m.dir(j.ID), "final."+o.Container)
	m.stage(j, r, Progress{Stage: StageTranscoding})
	job := ffmpeg.Job{In: res.File, Out: out, Cover: res.Cover, Option: o, Duration: src.Duration, SourceHDR: src.HDR}
	started := time.Now()
	j.Encoder, err = m.Tools.Transcode(ctx, job, func(f, speed float64) {
		p := Progress{Stage: StageTranscoding, Percent: f * 100}
		if f > 0.01 {
			p.ETA = time.Since(started).Seconds() * (1 - f) / f
		}
		m.stage(j, r, p)
	})
	return out, err
}

func (m *Manager) verifyAndPublish(ctx context.Context, j *Job, r *run, file string) error {
	m.stage(j, r, Progress{Stage: StageVerifying, Percent: -1})
	p, err := m.Tools.Probe(ctx, file)
	if err != nil {
		return err
	}
	j.Probe, j.Mismatch = p, media.Mismatch(j.Request.Option, p)
	if len(j.Mismatch) > 0 && !j.Accepted {
		j.Ready = filepath.Base(file)
		return decision{"mismatch"}
	}
	tmpl := j.Request.Template
	if tmpl == "" {
		tmpl = m.Settings.String("output_template")
	}
	base := naming.Render(tmpl, Fields(j.Info, j.Request, p))
	subs, _ := filepath.Glob(filepath.Join(m.dir(j.ID), "media.*.srt"))
	if j.Request.ToDevice {
		named := map[string]string{}
		for _, s := range subs {
			named[subLang(s)] = s
		}
		return m.handOver(j, file, base, named)
	}
	m.stage(j, r, Progress{Stage: StagePublishing, Percent: -1})
	st, err := os.Stat(file)
	if err != nil {
		return err
	}
	if free, err := library.FreeBytes(m.Library.Dir); err == nil && free < st.Size() {
		return apperr.New("disk_full", "")
	}
	j.Size = st.Size()
	ext := filepath.Ext(file)
	rel, err := m.Library.Publish(ctx, j.ID, file, base, ext, func(rel string) error { j.Claim = rel; return m.save(j) })
	if err != nil {
		return err
	}
	// From here on the file is visible; finish even if a cancel arrives.
	var names []string
	for _, s := range subs {
		n, err := m.Library.Publish(context.Background(), j.ID, s, strings.TrimSuffix(rel, ext)+subLang(s), ".srt", nil)
		if err != nil {
			slog.Warn("subtitle was not saved", "job", j.ID, "error", err)
			continue
		}
		names = append(names, n)
	}
	return m.record(j, names)
}

// subLang returns ".uk" for media.uk.srt.
func subLang(file string) string {
	return naming.Part("x" + strings.TrimSuffix(strings.TrimPrefix(filepath.Base(file), "media"), ".srt"))[1:]
}

// Fields are the template values of a job.
func Fields(i Info, r Request, p *media.Probe) map[string]string {
	f := map[string]string{"title": i.Title, "uploader": i.Uploader, "id": i.VideoID, "site": i.Site, "playlist": r.Playlist,
		"profile": r.Profile.Name, "quality": quality(p), "codec": p.VCodec}
	if p.VCodec == "" {
		f["codec"] = p.ACodec
	}
	if len(i.Date) == 8 {
		f["year"], f["date"] = i.Date[:4], i.Date[:4]+"-"+i.Date[4:6]+"-"+i.Date[6:]
	}
	if r.Index > 0 {
		f["index"] = strconv.Itoa(1000 + r.Index)[1:]
		if r.Index > 999 {
			f["index"] = itoa(r.Index)
		}
	}
	return f
}

// record adds the published file to the library.
func (m *Manager) record(j *Job, subs []string) error {
	if subs == nil {
		subs = []string{}
	}
	if j.Mismatch == nil {
		j.Mismatch = []string{}
	}
	md := &Media{ID: j.ID, Title: j.Info.Title, Uploader: j.Info.Uploader, Path: j.Claim, Subtitles: subs, Size: j.Size, SourceURL: j.Request.URL,
		Site: j.Info.Site, Duration: j.Probe.Duration, Profile: j.Request.Profile.Slug, Expected: *j.Request.Option, Actual: *j.Probe,
		Mismatch: j.Mismatch, Encoder: j.Encoder, CreatedAt: store.Now()}
	if j.Info.Thumb {
		md.Thumb = copyFile(m.Thumb(j.ID), m.Thumb("m-"+j.ID)) == nil
	}
	b, err := json.Marshal(md)
	if err != nil {
		return err
	}
	tx, err := m.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("INSERT OR REPLACE INTO media(id,user_id,title,uploader,rel_path,data,created_at) VALUES(?,?,?,?,?,?,?)",
		md.ID, j.UserID, md.Title, md.Uploader, md.Path, string(b), md.CreatedAt); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM media_fts WHERE id=?", md.ID); err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT INTO media_fts(id,title,uploader) VALUES(?,?,?)", md.ID, md.Title, md.Uploader); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	j.MediaID, j.Ready = md.ID, ""
	m.emit(j.UserID, "media_added", md)
	return nil
}
