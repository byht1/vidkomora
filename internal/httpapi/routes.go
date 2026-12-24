package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"vidkomora/internal/apperr"
	"vidkomora/internal/auth"
	"vidkomora/internal/egress"
	"vidkomora/internal/media"
	"vidkomora/internal/naming"
	"vidkomora/internal/queue"
	"vidkomora/internal/store"
	"vidkomora/internal/ytdlp"
)

var locales = []string{"en", "uk"}

func (s *Server) routes() {
	s.setupRoutes()
	s.downloadRoutes()
	s.libraryRoutes()
	s.configRoutes()
}

// --- first start and login ---

func (s *Server) setupRoutes() {
	s.handle("GET /setup", open, func(w http.ResponseWriter, _ *http.Request, _ *caller) error {
		need, err := s.Auth.NeedsSetup()
		if err != nil {
			return err
		}
		return ok(w, map[string]bool{"required": need})
	})
	s.handle("POST /setup/check", open, func(w http.ResponseWriter, r *http.Request, _ *caller) error {
		var b struct{ Code string }
		if err := read(w, r, &b); err != nil {
			return err
		}
		if err := s.Auth.CheckCode(b.Code); err != nil {
			return err
		}
		return ok(w, map[string]any{"folders": s.Diag.Folders()})
	})
	s.handle("POST /setup/complete", open, func(w http.ResponseWriter, r *http.Request, _ *caller) error {
		var b struct{ Code, Username, Password, Locale string }
		if err := read(w, r, &b); err != nil {
			return err
		}
		if !slices.Contains(locales, b.Locale) {
			b.Locale = "en"
		}
		u, err := s.Auth.Setup(r.Context(), b.Code, b.Username, b.Password, b.Locale)
		if err != nil {
			return err
		}
		t, err := s.Auth.Open(r.Context(), u.ID)
		if err != nil {
			return err
		}
		s.setCookie(w, r, t)
		return ok(w, map[string]any{"user": u, "csrf_token": auth.CSRF(t)})
	})
	s.handle("POST /auth/login", open, func(w http.ResponseWriter, r *http.Request, _ *caller) error {
		var b struct{ Username, Password string }
		if err := read(w, r, &b); err != nil {
			return err
		}
		u, t, err := s.Auth.Login(r.Context(), s.clientIP(r), b.Username, b.Password)
		if err != nil {
			return err
		}
		s.setCookie(w, r, t)
		return ok(w, map[string]any{"user": u, "csrf_token": auth.CSRF(t)})
	})
	s.handle("GET /auth/me", open, func(w http.ResponseWriter, r *http.Request, _ *caller) error {
		c, err := s.authorize(r, session)
		if err != nil {
			if r.Header.Get("Authorization") != "" || !s.passwordless(r) {
				return err
			}
			u, t, lerr := s.Auth.LocalLogin(r.Context())
			if lerr != nil {
				return err // no account yet
			}
			s.setCookie(w, r, t)
			c = &caller{user: u, session: t}
		}
		return ok(w, map[string]any{"user": c.user, "csrf_token": auth.CSRF(c.session)})
	})
	s.handle("PATCH /auth/me", session, func(w http.ResponseWriter, r *http.Request, c *caller) error {
		var b struct{ Locale string }
		if err := read(w, r, &b); err != nil {
			return err
		}
		if !slices.Contains(locales, b.Locale) {
			return bad("bad_request", "unknown locale")
		}
		if err := s.Auth.SetLocale(r.Context(), c.user.ID, b.Locale); err != nil {
			return err
		}
		return done(w)
	})
	s.handle("POST /auth/password", session, func(w http.ResponseWriter, r *http.Request, c *caller) error {
		var b struct{ Current, Password string }
		if err := read(w, r, &b); err != nil {
			return err
		}
		if err := s.Auth.ChangePassword(r.Context(), s.clientIP(r), c.user, b.Current, b.Password); err != nil {
			if errors.Is(err, auth.ErrCredentials) {
				return bad("bad_credentials", "") // 401 would mean "log in again"
			}
			return err
		}
		t, err := s.Auth.Open(r.Context(), c.user.ID)
		if err != nil {
			return err
		}
		s.setCookie(w, r, t)
		return ok(w, map[string]any{"user": c.user, "csrf_token": auth.CSRF(t)})
	})
	s.handle("POST /auth/logout", session, func(w http.ResponseWriter, r *http.Request, c *caller) error {
		s.setCookie(w, r, "")
		if err := s.Auth.Logout(r.Context(), c.session); err != nil {
			return err
		}
		return done(w)
	})
}

// --- analysis and queue ---

type analysis struct {
	*media.Analysis
	ID        string `json:"id"`
	Thumbnail bool   `json:"thumbnail"`
	user      int64
	cookie    string
	file      string // cached cover
	expires   time.Time
}

// cache keeps recent analyses. Stream links expire anyway, so nothing is saved.
type cache struct {
	mu sync.Mutex
	m  map[string]*analysis
}

const coverPrefix = "vidkomora-cover-"

// RemoveOldCovers deletes covers of analyses that a restart has forgotten.
func RemoveOldCovers() {
	old, _ := filepath.Glob(filepath.Join(os.TempDir(), coverPrefix+"*"))
	for _, f := range old {
		_ = os.Remove(f)
	}
}

func (c *cache) put(a *analysis) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]*analysis{}
	}
	for id, x := range c.m {
		if time.Now().After(x.expires) || len(c.m) > 100 {
			delete(c.m, id)
			_ = os.Remove(x.file)
		}
	}
	c.m[a.ID] = a
}

func (c *cache) get(user int64, id string) (*analysis, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a := c.m[id]
	if a == nil || a.user != user || time.Now().After(a.expires) {
		return nil, &httpError{http.StatusNotFound, "analysis_expired", ""}
	}
	return a, nil
}

func (s *Server) profile(slug string) (media.Profile, error) {
	for _, p := range media.Builtin {
		if p.Slug == slug {
			return p, nil
		}
	}
	var spec string
	var p media.Profile
	if err := s.DB.QueryRow("SELECT spec FROM profiles WHERE slug=?", slug).Scan(&spec); err != nil {
		return p, bad("unknown_profile", slug)
	}
	return p, json.Unmarshal([]byte(spec), &p)
}

func (s *Server) cookieFile(ctx context.Context, user int64, id string) (string, error) {
	if id == "" {
		return "", nil
	}
	var n int
	if err := s.DB.QueryRowContext(ctx, "SELECT count(*) FROM cookie_files WHERE id=? AND user_id=?", id, user).Scan(&n); err != nil {
		return "", err
	}
	if n == 0 {
		return "", bad("cookies_missing", "")
	}
	return s.Queue.Cookie(id), nil
}

type jobBody struct {
	URL            string        `json:"url"`
	URLs           []string      `json:"urls"`
	AnalysisID     string        `json:"analysis_id"`
	OptionID       string        `json:"option_id"`
	Items          []int         `json:"items"`
	Profile        string        `json:"profile"`
	Container      string        `json:"container"`
	Height         int           `json:"height"`
	AllowLower     bool          `json:"allow_lower"`
	AllowTranscode bool          `json:"allow_transcode"`
	Extras         *ytdlp.Extras `json:"extras"`
	CookieID       string        `json:"cookie_id"`
	Template       string        `json:"template"`
	ToDevice       bool          `json:"to_device"`
}

// build turns the body into validated queue requests.
func (s *Server) build(r *http.Request, c *caller, b jobBody) ([]queue.Request, []queue.Info, string, error) {
	fail := func(err error) ([]queue.Request, []queue.Info, string, error) { return nil, nil, "", err }
	if b.Profile == "" {
		b.Profile = s.Settings.String("default_profile")
	}
	p, err := s.profile(b.Profile)
	if err != nil {
		return fail(err)
	}
	if b.Container != "" {
		if _, err = media.Options(&media.Analysis{}, p, b.Container); err != nil {
			return fail(bad("bad_request", err.Error()))
		}
	}
	if b.Height < 0 || b.Height > 8640 {
		return fail(bad("bad_request", "height is out of range"))
	}
	if b.Template != "" {
		if err = naming.Check(b.Template); err != nil {
			return fail(bad("bad_template", err.Error()))
		}
	}
	req := queue.Request{Profile: p, Container: b.Container, Height: b.Height, AllowLower: b.AllowLower, AllowTranscode: b.AllowTranscode,
		Extras: ytdlp.Extras{Metadata: true, Chapters: true, Thumbnail: true}, CookieID: b.CookieID, Template: b.Template, ToDevice: b.ToDevice}
	if b.Extras != nil {
		req.Extras = *b.Extras
	}
	if err = req.Extras.Subtitles.CheckLangs(); err != nil {
		return fail(bad("bad_request", err.Error()))
	}
	if b.AnalysisID == "" {
		if _, err = s.cookieFile(r.Context(), c.user.ID, b.CookieID); err != nil {
			return fail(err)
		}
		links := b.URLs
		if len(links) == 0 {
			links = []string{b.URL}
		}
		if len(links) > maxLinks {
			return fail(bad("too_many_links", ""))
		}
		var reqs []queue.Request
		var infos []queue.Info
		for i, l := range links { // all or nothing: a wrong link adds no jobs
			x := req
			if x.URL, err = egress.CheckURL(l); err != nil {
				return fail(bad("bad_url", fmt.Sprintf("link %d", i+1)))
			}
			reqs = append(reqs, x)
			infos = append(infos, queue.Info{Title: x.URL})
		}
		return reqs, infos, "", nil
	}
	a, err := s.analyses.get(c.user.ID, b.AnalysisID)
	if err != nil {
		return fail(err)
	}
	req.CookieID = a.cookie
	if a.Kind == "playlist" {
		var reqs []queue.Request
		var infos []queue.Info
		for _, e := range a.Entries {
			if !slices.Contains(b.Items, e.Index) {
				continue
			}
			x := req
			if x.URL, err = egress.CheckURL(e.URL); err != nil {
				return fail(bad("bad_url", fmt.Sprintf("item %d", e.Index)))
			}
			x.Playlist, x.Index = a.Title, e.Index
			reqs = append(reqs, x)
			infos = append(infos, queue.Info{Title: e.Title, Duration: e.Duration})
		}
		if len(reqs) == 0 {
			return fail(bad("no_items", ""))
		}
		return reqs, infos, "", nil
	}
	req.URL = a.URL
	opts, err := media.Options(a.Analysis, p, b.Container)
	if err != nil {
		return fail(bad("bad_request", err.Error()))
	}
	i := slices.IndexFunc(opts, func(o media.Option) bool { return o.ID == b.OptionID })
	if i < 0 {
		return fail(bad("unknown_option", ""))
	}
	if opts[i].NeedsConfirm() && !b.AllowTranscode {
		return fail(&httpError{http.StatusConflict, "transcode_needed", ""})
	}
	req.Option = &opts[i]
	return []queue.Request{req}, []queue.Info{queue.InfoOf(a.Analysis)}, a.file, nil
}

func (s *Server) downloadRoutes() {
	s.handle("POST /analyses", any_, func(w http.ResponseWriter, r *http.Request, c *caller) error {
		var b struct {
			URL      string `json:"url"`
			Playlist bool   `json:"playlist"`
			CookieID string `json:"cookie_id"`
		}
		if err := read(w, r, &b); err != nil {
			return err
		}
		u, err := egress.CheckURL(b.URL)
		if err != nil {
			return bad("bad_url", "")
		}
		ck, err := s.cookieFile(r.Context(), c.user.ID, b.CookieID)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
		defer cancel()
		res, err := s.Runner.Analyze(ctx, u, b.Playlist, ck)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				return apperr.New("stalled", "")
			}
			return err
		}
		a := &analysis{Analysis: res, ID: rand.Text(), user: c.user.ID, cookie: b.CookieID, expires: time.Now().Add(2 * time.Hour)}
		if res.Thumbnail != "" {
			f := filepath.Join(os.TempDir(), coverPrefix+a.ID)
			tctx, stop := context.WithTimeout(ctx, 10*time.Second)
			if s.Queue.SaveThumbnail(tctx, res.Thumbnail, f) == nil {
				a.file, a.Thumbnail = f, true
			}
			stop()
		}
		s.analyses.put(a)
		return reply(w, http.StatusCreated, a)
	})
	s.handle("GET /analyses/{id}/thumbnail", any_, func(w http.ResponseWriter, r *http.Request, c *caller) error {
		a, err := s.analyses.get(c.user.ID, r.PathValue("id"))
		if err != nil {
			return err
		}
		return image(w, r, a.file)
	})
	s.handle("POST /analyses/{id}/options", any_, func(w http.ResponseWriter, r *http.Request, c *caller) error {
		var b struct{ Profile, Container string }
		if err := read(w, r, &b); err != nil {
			return err
		}
		a, err := s.analyses.get(c.user.ID, r.PathValue("id"))
		if err != nil {
			return err
		}
		p, err := s.profile(b.Profile)
		if err != nil {
			return err
		}
		o, err := media.Options(a.Analysis, p, b.Container)
		if err != nil {
			return bad("bad_request", err.Error())
		}
		return ok(w, o)
	})
	s.handle("GET /jobs", any_, func(w http.ResponseWriter, _ *http.Request, c *caller) error {
		l, err := s.Queue.List(c.user.ID)
		if err != nil {
			return err
		}
		return ok(w, l)
	})
	s.handle("POST /jobs", any_, func(w http.ResponseWriter, r *http.Request, c *caller) error {
		var b jobBody
		if err := read(w, r, &b); err != nil {
			return err
		}
		reqs, infos, cover, err := s.build(r, c, b)
		if err != nil {
			return err
		}
		covers := make([]string, len(reqs))
		covers[0] = cover
		jobs, err := s.Queue.Add(c.user.ID, reqs, infos, covers)
		if err != nil {
			return err
		}
		return reply(w, http.StatusCreated, jobs)
	})
	s.handle("GET /jobs/{id}", any_, func(w http.ResponseWriter, r *http.Request, c *caller) error {
		j, err := s.Queue.Get(c.user.ID, r.PathValue("id"))
		if err != nil {
			return err
		}
		return ok(w, j)
	})
	s.handle("GET /jobs/{id}/thumbnail", any_, func(w http.ResponseWriter, r *http.Request, c *caller) error {
		j, err := s.Queue.Get(c.user.ID, r.PathValue("id"))
		if err != nil {
			return err
		}
		return image(w, r, s.Queue.Thumb(j.ID))
	})
	s.handle("GET /jobs/{id}/files/{n}", any_, func(w http.ResponseWriter, r *http.Request, c *caller) error {
		n, err := strconv.Atoi(r.PathValue("n"))
		if err != nil {
			return queue.ErrNotFound
		}
		f, name, release, err := s.Queue.OpenFile(c.user.ID, r.PathValue("id"), n)
		if err != nil {
			return err
		}
		defer release()
		return attachment(w, r, f, name)
	})
	act := func(f func(int64, string) error) handler {
		return func(w http.ResponseWriter, r *http.Request, c *caller) error {
			if err := f(c.user.ID, r.PathValue("id")); err != nil {
				return err
			}
			return done(w)
		}
	}
	s.handle("POST /jobs/{id}/cancel", any_, act(s.Queue.Cancel))
	s.handle("POST /jobs/{id}/retry", any_, act(s.Queue.Retry))
	s.handle("POST /jobs/{id}/accept", any_, act(s.Queue.Accept))
	s.handle("DELETE /jobs/{id}", any_, act(s.Queue.Delete))
	s.handle("POST /jobs/{id}/replace", any_, func(w http.ResponseWriter, r *http.Request, c *caller) error {
		var b jobBody
		if err := read(w, r, &b); err != nil {
			return err
		}
		reqs, infos, _, err := s.build(r, c, b)
		if err != nil {
			return err
		}
		if len(reqs) != 1 {
			return bad("bad_request", "one item expected")
		}
		if err = s.Queue.Replace(c.user.ID, r.PathValue("id"), reqs[0], infos[0]); err != nil {
			return err
		}
		return done(w)
	})
	s.handle("GET /events", any_, s.events)
}

// events streams changes. A new connection starts with a full snapshot, so a
// client never has to ask what it missed.
func (s *Server) events(w http.ResponseWriter, r *http.Request, c *caller) error {
	sub, stop := s.Queue.Subscribe(c.user.ID)
	defer stop()
	jobs, err := s.Queue.List(c.user.ID)
	if err != nil {
		return err
	}
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	send := func(typ string, v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		_ = rc.SetWriteDeadline(time.Now().Add(30 * time.Second))
		if _, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", typ, b); err != nil {
			return err
		}
		return rc.Flush()
	}
	if send("snapshot", jobs) != nil {
		return nil
	}
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return nil
		case <-ping.C:
			// A closed session must not keep watching.
			if _, err := s.authorize(r, any_); err != nil || send("ping", 0) != nil {
				return nil
			}
		case e, live := <-sub:
			if !live || send(e.Type, e.Data) != nil {
				return nil
			}
		}
	}
}

func image(w http.ResponseWriter, r *http.Request, file string) error {
	f, err := os.Open(file)
	if err != nil {
		return queue.ErrNotFound
	}
	defer f.Close()
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, "", time.Time{}, f) // the type is sniffed; only images are saved
	return nil
}

func attachment(w http.ResponseWriter, r *http.Request, f *os.File, name string) error {
	st, err := f.Stat()
	if err != nil {
		return err
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("Content-Type", first(mime.TypeByExtension(path.Ext(name)), "application/octet-stream"))
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	http.ServeContent(w, r, "", st.ModTime(), f)
	return nil
}

// --- library ---

func (s *Server) libraryRoutes() {
	s.handle("GET /media", any_, func(w http.ResponseWriter, r *http.Request, c *caller) error {
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		offset, _ := strconv.Atoi(q.Get("offset"))
		if limit < 1 || limit > 200 {
			limit = 50
		}
		l, total, err := s.Queue.Search(c.user.ID, q.Get("q"), limit, max(offset, 0))
		if err != nil {
			return err
		}
		return ok(w, map[string]any{"items": l, "total": total})
	})
	s.handle("GET /media/archive", any_, s.archive)
	s.handle("GET /media/{id}", any_, func(w http.ResponseWriter, r *http.Request, c *caller) error {
		m, err := s.Queue.MediaByID(c.user.ID, r.PathValue("id"))
		if err != nil {
			return err
		}
		return ok(w, m)
	})
	s.handle("GET /media/{id}/thumbnail", any_, func(w http.ResponseWriter, r *http.Request, c *caller) error {
		m, err := s.Queue.MediaByID(c.user.ID, r.PathValue("id"))
		if err != nil {
			return err
		}
		return image(w, r, s.Queue.Thumb("m-"+m.ID))
	})
	s.handle("GET /media/{id}/file", any_, func(w http.ResponseWriter, r *http.Request, c *caller) error {
		m, err := s.Queue.MediaByID(c.user.ID, r.PathValue("id"))
		if err != nil {
			return err
		}
		f, err := s.Queue.Library.Open(m.Path)
		if errors.Is(err, fs.ErrNotExist) {
			return &httpError{http.StatusNotFound, "file_missing", ""}
		}
		if err != nil {
			return err
		}
		defer f.Close()
		return attachment(w, r, f, path.Base(m.Path))
	})
	s.handle("DELETE /media/{id}", any_, func(w http.ResponseWriter, r *http.Request, c *caller) error {
		if err := s.Queue.DeleteMedia(c.user.ID, r.PathValue("id"), r.URL.Query().Get("files") != "false"); err != nil {
			return err
		}
		return done(w)
	})
}

func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// --- configuration ---

func (s *Server) configRoutes() {
	s.handle("GET /profiles", any_, func(w http.ResponseWriter, r *http.Request, _ *caller) error {
		type item struct {
			media.Profile
			Builtin bool `json:"builtin"`
		}
		out := []item{}
		for _, p := range media.Builtin {
			out = append(out, item{p, true})
		}
		rows, err := s.DB.QueryContext(r.Context(), "SELECT spec FROM profiles ORDER BY created_at")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var spec string
			var p media.Profile
			if err = rows.Scan(&spec); err != nil {
				return err
			}
			if json.Unmarshal([]byte(spec), &p) == nil {
				out = append(out, item{p, false})
			}
		}
		if err = rows.Err(); err != nil {
			return err
		}
		return ok(w, out)
	})
	s.handle("PUT /profiles/{slug}", any_, func(w http.ResponseWriter, r *http.Request, _ *caller) error {
		var p media.Profile
		if err := read(w, r, &p); err != nil {
			return err
		}
		if p.Slug != r.PathValue("slug") {
			return bad("bad_profile", "slug differs from the address")
		}
		if err := p.Validate(); err != nil {
			return bad("bad_profile", err.Error())
		}
		if slices.ContainsFunc(media.Builtin, func(b media.Profile) bool { return b.Slug == p.Slug }) {
			return bad("builtin_profile", "")
		}
		b, _ := json.Marshal(p)
		if _, err := s.DB.ExecContext(r.Context(), "INSERT INTO profiles VALUES(?,?,?) ON CONFLICT(slug) DO UPDATE SET spec=excluded.spec", p.Slug, string(b), store.Now()); err != nil {
			return err
		}
		return ok(w, p)
	})
	s.handle("DELETE /profiles/{slug}", any_, func(w http.ResponseWriter, r *http.Request, _ *caller) error {
		if s.Settings.String("default_profile") == r.PathValue("slug") {
			return bad("profile_in_use", "")
		}
		if _, err := s.DB.ExecContext(r.Context(), "DELETE FROM profiles WHERE slug=?", r.PathValue("slug")); err != nil {
			return err
		}
		return done(w)
	})
	s.handle("GET /settings", session, func(w http.ResponseWriter, _ *http.Request, _ *caller) error { return ok(w, s.Settings.All()) })
	s.handle("PATCH /settings", session, func(w http.ResponseWriter, r *http.Request, _ *caller) error {
		var b map[string]any
		if err := read(w, r, &b); err != nil {
			return err
		}
		if v, has := b["default_profile"].(string); has {
			if _, err := s.profile(v); err != nil {
				return err
			}
		}
		if err := s.Settings.Update(b); err != nil {
			return err
		}
		return ok(w, s.Settings.All())
	})
	s.handle("POST /templates/preview", any_, func(w http.ResponseWriter, r *http.Request, c *caller) error {
		var b struct {
			Template   string `json:"template"`
			AnalysisID string `json:"analysis_id"`
		}
		if err := read(w, r, &b); err != nil {
			return err
		}
		if err := naming.Check(b.Template); err != nil {
			return bad("bad_template", err.Error())
		}
		info := queue.Info{Title: "Big Buck Bunny: 4K", Uploader: "Blender", VideoID: "aqz-KE-bpKQ", Site: "Youtube", Date: "20141110"}
		if a, err := s.analyses.get(c.user.ID, b.AnalysisID); err == nil {
			info = queue.InfoOf(a.Analysis)
		}
		f := queue.Fields(info, queue.Request{Playlist: "Playlist", Index: 1}, &media.Probe{Class: 2160, VCodec: "vp9"})
		return ok(w, map[string]string{"path": naming.Render(b.Template, f) + ".mkv"})
	})
	s.cookieRoutes()
	s.handle("GET /tokens", session, func(w http.ResponseWriter, r *http.Request, c *caller) error {
		l, err := s.Auth.Tokens(r.Context(), c.user.ID)
		if err != nil {
			return err
		}
		return ok(w, l)
	})
	s.handle("POST /tokens", session, func(w http.ResponseWriter, r *http.Request, c *caller) error {
		var b struct{ Name, Scope string }
		if err := read(w, r, &b); err != nil {
			return err
		}
		if b.Name = strings.TrimSpace(b.Name); b.Name == "" || len(b.Name) > 100 || b.Scope != "read" && b.Scope != "full" {
			return bad("bad_request", "name and scope (read or full) are required")
		}
		t, secret, err := s.Auth.NewToken(r.Context(), c.user.ID, b.Name, b.Scope)
		if err != nil {
			return err
		}
		return reply(w, http.StatusCreated, map[string]any{"token": t, "secret": secret})
	})
	s.handle("DELETE /tokens/{id}", session, func(w http.ResponseWriter, r *http.Request, c *caller) error {
		if err := s.Auth.DeleteToken(r.Context(), c.user.ID, r.PathValue("id")); err != nil {
			return err
		}
		return done(w)
	})
	s.handle("GET /system/engine", session, func(w http.ResponseWriter, _ *http.Request, _ *caller) error { return ok(w, s.Engine.Status()) })
	eng := func(f func(context.Context) error) handler {
		return func(w http.ResponseWriter, r *http.Request, _ *caller) error {
			if err := f(r.Context()); err != nil {
				return err
			}
			return ok(w, s.Engine.Status())
		}
	}
	s.handle("POST /system/engine/check", session, eng(s.Engine.Check))
	s.handle("POST /system/engine/update", session, eng(s.Engine.Install))
	s.handle("POST /system/engine/rollback", session, eng(s.Engine.Rollback))
	s.handle("GET /system/diagnostics", session, func(w http.ResponseWriter, r *http.Request, _ *caller) error {
		return ok(w, s.Diag.Collect(r.Context()))
	})
	s.handle("GET /system/report", session, func(w http.ResponseWriter, r *http.Request, _ *caller) error {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, err := w.Write([]byte(s.Diag.Collect(r.Context()).Markdown()))
		return err
	})
	s.handle("GET /system/backup", session, func(w http.ResponseWriter, r *http.Request, _ *caller) error {
		name := "vidkomora-backup-" + time.Now().UTC().Format("20060102-150405") + ".zip"
		return s.Diag.Backup(r.Context(), func() http.ResponseWriter {
			w.Header().Set("Content-Type", "application/zip")
			w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
			return w
		})
	})
}

type cookieInfo struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Domains   []string `json:"domains"`
	CreatedAt int64    `json:"created_at"`
}

// parseCookies checks the Netscape format and lists the sites, never values.
func parseCookies(text string) ([]string, error) {
	domains := []string{}
	n := 0
	for l := range strings.Lines(text) {
		l = strings.TrimRight(strings.TrimPrefix(l, "#HttpOnly_"), "\r\n")
		if strings.TrimSpace(l) == "" || strings.HasPrefix(l, "#") {
			continue
		}
		f := strings.Split(l, "\t")
		if len(f) != 7 {
			return nil, errors.New("not a Netscape cookies.txt file")
		}
		n++
		if d := strings.TrimPrefix(f[0], "."); !slices.Contains(domains, d) && len(domains) < 50 {
			domains = append(domains, d)
		}
	}
	if n == 0 {
		return nil, errors.New("the file has no cookies")
	}
	slices.Sort(domains)
	return domains, nil
}

func (s *Server) cookieRoutes() {
	s.handle("GET /cookies", any_, func(w http.ResponseWriter, r *http.Request, c *caller) error {
		rows, err := s.DB.QueryContext(r.Context(), "SELECT id,name,domains,created_at FROM cookie_files WHERE user_id=? ORDER BY created_at", c.user.ID)
		if err != nil {
			return err
		}
		defer rows.Close()
		out := []cookieInfo{}
		for rows.Next() {
			var i cookieInfo
			var d string
			if err = rows.Scan(&i.ID, &i.Name, &d, &i.CreatedAt); err != nil {
				return err
			}
			_ = json.Unmarshal([]byte(d), &i.Domains)
			out = append(out, i)
		}
		if err = rows.Err(); err != nil {
			return err
		}
		return ok(w, out)
	})
	s.handle("POST /cookies", session, func(w http.ResponseWriter, r *http.Request, c *caller) error {
		var b struct{ Name, Content string }
		if err := read(w, r, &b); err != nil {
			return bad("bad_cookies", "") // the parser message could quote the content
		}
		if b.Name = strings.TrimSpace(b.Name); b.Name == "" || len(b.Name) > 100 || len(b.Content) > 2<<20 {
			return bad("bad_cookies", "")
		}
		domains, err := parseCookies(b.Content)
		if err != nil {
			return bad("bad_cookies", err.Error())
		}
		i := cookieInfo{ID: strings.ToLower(rand.Text()[:16]), Name: b.Name, Domains: domains, CreatedAt: store.Now()}
		p := s.Queue.Cookie(i.ID)
		if err = os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return err
		}
		if err = os.WriteFile(p, []byte(b.Content), 0o600); err != nil {
			return err
		}
		d, _ := json.Marshal(domains)
		if _, err = s.DB.ExecContext(r.Context(), "INSERT INTO cookie_files VALUES(?,?,?,?,?)", i.ID, c.user.ID, i.Name, string(d), i.CreatedAt); err != nil {
			_ = os.Remove(p)
			return err
		}
		return reply(w, http.StatusCreated, i)
	})
	s.handle("DELETE /cookies/{id}", session, func(w http.ResponseWriter, r *http.Request, c *caller) error {
		p, err := s.cookieFile(r.Context(), c.user.ID, r.PathValue("id"))
		if err != nil {
			return queue.ErrNotFound
		}
		if err = os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if _, err = s.DB.ExecContext(r.Context(), "DELETE FROM cookie_files WHERE id=?", r.PathValue("id")); err != nil {
			return err
		}
		return done(w)
	})
}
