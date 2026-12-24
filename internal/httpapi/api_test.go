package httpapi

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"gopkg.in/yaml.v3"

	"vidkomora/internal/auth"
	"vidkomora/internal/diag"
	"vidkomora/internal/egress"
	"vidkomora/internal/engine"
	"vidkomora/internal/faketools"
	"vidkomora/internal/ffmpeg"
	"vidkomora/internal/library"
	"vidkomora/internal/queue"
	"vidkomora/internal/settings"
	"vidkomora/internal/store"
	"vidkomora/internal/ytdlp"
)

type client struct {
	t      *testing.T
	base   string
	http   *http.Client
	csrf   string
	bearer string
	s      *Server
	config string
	logs   *bytes.Buffer
}

func start(t *testing.T) *client {
	t.Helper()
	t.Setenv("VIDKOMORA_MIN_FREE_SPACE_MB", "0")
	logs := &bytes.Buffer{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	tools, config, downloads, tmp := faketools.Build(t), t.TempDir(), t.TempDir(), t.TempDir()
	fatal := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	db, err := store.Open(config)
	fatal(err)
	set, err := settings.Load(db)
	fatal(err)
	lib, err := library.Open(downloads)
	fatal(err)
	proxy, err := egress.NewProxy(&egress.Policy{})
	fatal(err)
	run := &ytdlp.Runner{Bin: func() string { return filepath.Join(tools, faketools.Exe("yt-dlp")) }, FFmpeg: tools, Proxy: proxy}
	ff := &ffmpeg.Tools{Dir: tools}
	q := &queue.Manager{DB: db, Settings: set, Engine: run, Tools: ff, Library: lib, Tmp: tmp, Config: config, Fetch: http.DefaultClient}
	fatal(q.Start())
	au, err := auth.New(db)
	fatal(err)
	eng := engine.New(filepath.Join(config, "engine"), tools)
	s := &Server{DB: db, Auth: au, Queue: q, Settings: set, Engine: eng, Runner: run, Tools: ff, BasePath: "/downloader",
		Diag: &diag.Service{Version: "test", Config: config, Downloads: downloads, Tmp: tmp, DB: db, Settings: set, Engine: eng, Tools: ff},
		UI:   fstest.MapFS{"index.html": {Data: []byte("<html><head></head></html>")}, "assets/a.js": {Data: []byte("1")}}}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
		q.Stop()
		proxy.Close()
		lib.Close()
		db.Close()
	})
	jar, _ := cookiejar.New(nil)
	return &client{t: t, base: srv.URL + "/downloader", http: &http.Client{Jar: jar}, s: s, config: config, logs: logs}
}

func (c *client) do(method, path string, body, out any) int {
	c.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.base+"/api/v1"+path, r)
	if c.csrf != "" {
		req.Header.Set("X-CSRF-Token", c.csrf)
	}
	if c.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+c.bearer)
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if out != nil {
		if err = json.Unmarshal(b, out); err != nil {
			c.t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, b)
		}
	}
	return res.StatusCode
}

type j = map[string]any

func (c *client) setup() {
	c.t.Helper()
	code := regexp.MustCompile(`setup_code=(\S+)`).FindStringSubmatch(c.logs.String())[1]
	var out struct {
		CSRF string `json:"csrf_token"`
	}
	if st := c.do("POST", "/setup/complete", j{"code": code, "username": "admin", "password": "correct horse", "locale": "uk"}, &out); st != 200 {
		c.t.Fatal(st)
	}
	c.csrf = out.CSRF
}

func (c *client) expect(status int, method, path string, body any, code string) {
	c.t.Helper()
	var p struct{ Code string }
	var out any
	if code != "" {
		out = &p
	}
	if st := c.do(method, path, body, out); st != status || p.Code != code {
		c.t.Errorf("%s %s: %d %q, want %d %q", method, path, st, p.Code, status, code)
	}
}

func TestFullPath(t *testing.T) {
	c := start(t)
	c.expect(401, "GET", "/jobs", nil, "login_needed")
	c.expect(400, "POST", "/setup/complete", j{"code": "x", "username": "a", "password": "correct horse", "locale": "en"}, "bad_setup_code")
	c.setup()
	c.expect(400, "POST", "/setup/complete", j{"code": "", "username": "b", "password": "correct horse", "locale": "en"}, "setup_done")

	var a struct {
		ID      string
		Formats []any
	}
	if st := c.do("POST", "/analyses", j{"url": "https://x.test/ok"}, &a); st != 201 || len(a.Formats) != 4 {
		t.Fatalf("%d %+v", st, a)
	}
	var opts []struct {
		ID, Action string
		Class      int
	}
	c.do("POST", "/analyses/"+a.ID+"/options", j{"profile": "tv"}, &opts)
	pick := func(class int, action string) string {
		for _, o := range opts {
			if o.Class == class && o.Action == action {
				return o.ID
			}
		}
		t.Fatalf("no %d %s in %+v", class, action, opts)
		return ""
	}
	body := j{"analysis_id": a.ID, "option_id": pick(2160, "video_transcode"), "profile": "tv"}
	c.expect(409, "POST", "/jobs", body, "transcode_needed")
	body["option_id"] = pick(2160, "copy")
	var jobs []struct{ ID, State string }
	if st := c.do("POST", "/jobs", body, &jobs); st != 201 || len(jobs) != 1 {
		t.Fatal(st, jobs)
	}
	var m struct {
		Actual struct{ Height int }
		Title  string
	}
	for end := time.Now().Add(10 * time.Second); c.do("GET", "/media/"+jobs[0].ID, nil, &m) != 200; time.Sleep(30 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no file")
		}
	}
	if m.Actual.Height != 2160 {
		t.Errorf("%+v", m)
	}
	res, _ := c.http.Get(c.base + "/api/v1/media/" + jobs[0].ID + "/file")
	if d := res.Header.Get("Content-Disposition"); res.StatusCode != 200 || !strings.HasPrefix(d, "attachment") {
		t.Errorf("%d %q", res.StatusCode, d)
	}
	res.Body.Close()

	// A playlist becomes one job per chosen item.
	c.do("POST", "/analyses", j{"url": "https://x.test/playlist", "playlist": true}, &a)
	if st := c.do("POST", "/jobs", j{"analysis_id": a.ID, "items": []int{1, 3}, "profile": "archive", "height": 1080, "template": "{playlist}/{index} {title}"}, &jobs); st != 201 || len(jobs) != 2 {
		t.Errorf("%d %+v", st, jobs)
	}
	c.expect(400, "POST", "/jobs", j{"url": "file:///etc/passwd"}, "bad_url")
	c.expect(400, "POST", "/jobs", j{"url": "https://x.test/ok", "template": "{nope}"}, "bad_template")
	c.expect(422, "POST", "/analyses", j{"url": "https://x.test/drm"}, "drm")
	c.expect(404, "GET", "/nothing", nil, "not_found")
}

func TestSeveralLinksAndArchive(t *testing.T) {
	c := start(t)
	c.setup()
	var jobs []struct{ ID, State string }
	c.expect(400, "POST", "/jobs", j{"urls": []string{"https://x.test/ok", "ftp://x.test/a"}}, "bad_url")
	c.expect(400, "POST", "/jobs", j{"urls": slices.Repeat([]string{"https://x.test/ok"}, maxLinks+1)}, "too_many_links")
	if c.do("GET", "/jobs", nil, &jobs); len(jobs) != 0 {
		t.Fatalf("a refused request added jobs: %+v", jobs)
	}
	// The fake site has 1080p and 2160p, so 1440p is missing: it asks.
	if st := c.do("POST", "/jobs", j{"urls": []string{"https://x.test/ok?1"}, "profile": "archive", "height": 1440}, &jobs); st != 201 {
		t.Fatal(st)
	}
	ask := jobs[0].ID
	subs := j{"thumbnail": false, "metadata": true, "chapters": true, "subtitles": j{"mode": "file", "langs": []string{"uk"}, "auto": false}}
	if st := c.do("POST", "/jobs", j{"urls": []string{"https://x.test/ok?2", "https://x.test/ok?3"}, "profile": "archive", "height": 1080, "extras": subs}, &jobs); st != 201 || len(jobs) != 2 {
		t.Fatal(st, jobs)
	}
	var one struct {
		State string
		Code  string `json:"error_code"`
	}
	wait := func(id, state string) {
		t.Helper()
		for end := time.Now().Add(15 * time.Second); one.State != state; time.Sleep(30 * time.Millisecond) {
			if c.do("GET", "/jobs/"+id, nil, &one); time.Now().After(end) {
				t.Fatalf("%s: %+v", id, one)
			}
		}
	}
	wait(jobs[0].ID, "completed")
	one.State = ""
	wait(jobs[1].ID, "completed")
	one.State = ""
	wait(ask, "needs_decision")
	if one.Code != "quality_unavailable" {
		t.Errorf("%+v", one)
	}

	ids := jobs[0].ID + "," + jobs[1].ID
	res, err := c.http.Get(c.base + "/api/v1/media/archive?ids=" + ids + "," + jobs[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil || res.StatusCode != 200 || res.ContentLength != int64(len(b)) || res.Header.Get("Content-Type") != "application/zip" {
		t.Fatalf("%v %d %d %d", err, res.StatusCode, res.ContentLength, len(b))
	}
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		if n, err := io.Copy(io.Discard, r); err != nil || n == 0 { // checks the sum too
			t.Errorf("%s: %d %v", f.Name, n, err)
		}
		if names[strings.ToLower(f.Name)] || strings.ContainsAny(f.Name, `/\\`) || time.Since(f.Modified) > 48*time.Hour {
			t.Errorf("bad entry %q %v", f.Name, f.Modified)
		}
		names[strings.ToLower(f.Name)] = true
	}
	if len(names) != 4 {
		t.Errorf("two videos with subtitles are expected: %v", names)
	}

	c.expect(400, "GET", "/media/archive?ids=,", nil, "bad_request")
	c.expect(404, "GET", "/media/archive?ids="+ids+",nope", nil, "not_found")
	var m struct{ Path string }
	c.do("GET", "/media/"+jobs[0].ID, nil, &m)
	if err = c.s.Queue.Library.Remove(m.Path); err != nil {
		t.Fatal(err)
	}
	c.expect(404, "GET", "/media/archive?ids="+ids, nil, "file_missing")
	c.expect(404, "HEAD", "/media/archive?ids="+ids, nil, "")
	c.http.Jar, _ = cookiejar.New(nil)
	c.expect(401, "GET", "/media/archive?ids="+ids, nil, "login_needed")
}

// Files over 4 GB change the format of a zip. The length must still be right.
func TestArchiveLengthOver4GB(t *testing.T) {
	big := []packed{{name: "a.mkv", size: 5 << 30}, {name: "b.srt", size: 3}, {name: "c.mkv", size: 1<<32 - 1}}
	var a, b counter
	n := func(w io.Writer, f packed) (uint32, error) { return 0, zeros(w, f.size) }
	if err := pack(&a, big, n); err != nil {
		t.Fatal(err)
	}
	err := pack(&b, big, func(w io.Writer, f packed) (uint32, error) { return 0xffffffff, zeros(w, f.size) })
	if err != nil || a != b || int64(a) <= 9<<30 {
		t.Errorf("%v %d %d", err, a, b)
	}
}

func TestCSRFAndTokens(t *testing.T) {
	c := start(t)
	c.setup()
	good := c.csrf
	c.csrf = "wrong"
	c.expect(403, "POST", "/auth/logout", nil, "csrf")
	c.csrf = good
	req, _ := http.NewRequest("POST", c.base+"/api/v1/auth/logout", nil)
	req.Header.Set("X-CSRF-Token", good)
	req.Header.Set("Origin", "https://evil.example")
	if res, _ := c.http.Do(req); res.StatusCode != 403 {
		t.Errorf("foreign origin: %d", res.StatusCode)
	}
	secret := func(scope string) string {
		var out struct{ Secret string }
		if st := c.do("POST", "/tokens", j{"name": "x", "scope": scope}, &out); st != 201 {
			t.Fatal(st)
		}
		return out.Secret
	}
	readOnly, full := secret("read"), secret("full")
	c.http.Jar, _ = cookiejar.New(nil)
	c.csrf, c.bearer = "", readOnly
	c.expect(200, "GET", "/jobs", nil, "")
	c.expect(403, "POST", "/jobs", j{"url": "https://x.test/ok"}, "token_scope")
	c.bearer = full
	c.expect(201, "POST", "/jobs", j{"url": "https://x.test/ok", "profile": "archive"}, "")
	c.expect(403, "GET", "/tokens", nil, "token_scope")
	c.expect(403, "GET", "/system/backup", nil, "token_scope")
	c.bearer = "vk_wrong"
	c.expect(401, "GET", "/jobs", nil, "login_needed")
}

func TestSecretsStaySecret(t *testing.T) {
	c := start(t)
	c.setup()
	text := "# Netscape HTTP Cookie File\n#HttpOnly_.site.test\tTRUE\t/\tTRUE\t0\tSID\tTOPSECRET\n"
	var saved struct {
		ID      string
		Domains []string
	}
	if st := c.do("POST", "/cookies", j{"name": "site", "content": text}, &saved); st != 201 || !slices.Equal(saved.Domains, []string{"site.test"}) {
		t.Fatalf("%d %+v", st, saved)
	}
	c.expect(400, "POST", "/cookies", j{"name": "site", "content": "SID=TOPSECRET"}, "bad_cookies")
	if st, err := os.Stat(filepath.Join(c.config, "cookies", saved.ID)); err != nil || os.PathSeparator == '/' && st.Mode().Perm() != 0o600 {
		t.Errorf("%v %v", st, err)
	}
	c.do("POST", "/jobs", j{"url": "https://private.test/login?token=TOPSECRET", "cookie_id": saved.ID}, nil)
	time.Sleep(500 * time.Millisecond)
	for _, p := range []string{"/cookies", "/system/report", "/system/diagnostics", "/system/backup"} {
		res, err := c.http.Get(c.base + "/api/v1" + p)
		if err != nil || res.StatusCode != 200 {
			t.Fatalf("%s: %v %v", p, res, err)
		}
		b, _ := io.ReadAll(res.Body)
		if bytes.Contains(b, []byte("TOPSECRET")) || p == "/system/report" && bytes.Contains(b, []byte("private.test")) {
			t.Errorf("%s leaks", p)
		}
	}
	if strings.Contains(c.logs.String(), "TOPSECRET") || strings.Contains(c.logs.String(), "private.test") {
		t.Errorf("log leaks: %s", c.logs)
	}
	c.expect(204, "DELETE", "/cookies/"+saved.ID, nil, "")
}

func TestBasePathAndHeaders(t *testing.T) {
	c := start(t)
	root := strings.TrimSuffix(c.base, "/downloader")
	for _, u := range []string{c.base + "/", c.base + "/library", root + "/"} { // the last one: a proxy that strips
		res, err := http.Get(u)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		if !strings.Contains(string(b), `<base href="/downloader/">`) || !strings.Contains(res.Header.Get("Content-Security-Policy"), "script-src 'self'") {
			t.Errorf("%s: %s %v", u, b, res.Header)
		}
	}
	for u, want := range map[string]int{c.base + "/assets/a.js": 200, c.base + "/assets/none.js": 404, c.base + "/healthz": 200} {
		if res, _ := http.Get(u); res.StatusCode != want {
			t.Errorf("%s: %d", u, res.StatusCode)
		}
	}
}

func TestEventsStartWithSnapshot(t *testing.T) {
	c := start(t)
	c.setup()
	res, err := c.http.Get(c.base + "/api/v1/events")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	c.do("POST", "/jobs", j{"url": "https://x.test/ok", "profile": "archive"}, nil)
	var got string
	buf := make([]byte, 64<<10)
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end) && !strings.Contains(got, "event: media_added"); {
		n, err := res.Body.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		got += string(buf[:n])
	}
	if !strings.HasPrefix(got, "event: snapshot\ndata: []") || !strings.Contains(got, `"stage":"downloading"`) || !strings.Contains(got, "event: media_added") {
		t.Errorf("%s", got)
	}
}

func TestOpenAPIMatchesRoutes(t *testing.T) {
	b, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]any
	}
	if err = yaml.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	var spec []string
	for p, ops := range doc.Paths {
		for m := range ops {
			if m != "parameters" {
				spec = append(spec, strings.ToUpper(m)+" "+p)
			}
		}
	}
	routes := slices.Clone(start(t).s.Routes)
	slices.Sort(spec)
	slices.Sort(routes)
	if !slices.Equal(spec, routes) {
		t.Errorf("spec and routes differ\nspec:   %v\nroutes: %v", spec, routes)
	}
}

func TestClientIP(t *testing.T) {
	c := start(t)
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.0.0.2:1"
	r.Header.Set("X-Forwarded-For", "6.6.6.6, 9.9.9.9")
	if ip := c.s.clientIP(r); ip != "10.0.0.2" {
		t.Errorf("untrusted header used: %s", ip)
	}
	c.s.Trusted = append(c.s.Trusted, netip.MustParsePrefix("10.0.0.0/8"))
	if ip := c.s.clientIP(r); ip != "9.9.9.9" {
		t.Errorf("got %s", ip)
	}
}
