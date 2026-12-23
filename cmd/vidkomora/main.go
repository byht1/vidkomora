// Command vidkomora is a self-hosted video downloader.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"vidkomora/internal/auth"
	"vidkomora/internal/diag"
	"vidkomora/internal/egress"
	"vidkomora/internal/engine"
	"vidkomora/internal/ffmpeg"
	"vidkomora/internal/httpapi"
	"vidkomora/internal/library"
	"vidkomora/internal/queue"
	"vidkomora/internal/settings"
	"vidkomora/internal/store"
	"vidkomora/internal/ytdlp"
	"vidkomora/web"
)

var version = "dev"

func env(name, def string) string {
	if v := os.Getenv("VIDKOMORA_" + name); v != "" {
		return v
	}
	return def
}

type config struct {
	config, downloads, tmp string
	listen, base           string
	trusted, noLogin       []netip.Prefix
	bundled, deno, ffmpeg  string
}

func load() (c config, err error) {
	c = config{config: env("CONFIG_DIR", "/config"), downloads: env("DOWNLOADS_DIR", "/downloads"), tmp: env("TMP_DIR", "/tmp-downloads"),
		listen: env("LISTEN", ":8080"), bundled: env("YTDLP_DIR", "/opt/yt-dlp"), deno: env("DENO", "/usr/local/bin/deno"), ffmpeg: env("FFMPEG_DIR", "/usr/bin")}
	if c.base = "/" + strings.Trim(env("BASE_PATH", ""), "/"); c.base == "/" {
		c.base = ""
	}
	if strings.ContainsAny(c.base, "\"'<>?#% ") {
		return c, errors.New("VIDKOMORA_BASE_PATH has unsupported characters")
	}
	if c.trusted, err = prefixes("TRUSTED_PROXIES"); err != nil {
		return c, err
	}
	if c.noLogin, err = prefixes("NO_LOGIN_NETWORKS"); err != nil {
		return c, err
	}
	for _, p := range c.noLogin {
		if !homeNetwork(p) {
			return c, fmt.Errorf("VIDKOMORA_NO_LOGIN_NETWORKS: %s is not a private network", p)
		}
	}
	return c, nil
}

func prefixes(name string) (out []netip.Prefix, err error) {
	for p := range strings.SplitSeq(env(name, ""), ",") {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		if ip, err := netip.ParseAddr(p); err == nil {
			out = append(out, netip.PrefixFrom(ip, ip.BitLen()))
			continue
		}
		pfx, err := netip.ParsePrefix(p)
		if err != nil {
			return nil, fmt.Errorf("VIDKOMORA_%s: %w", name, err)
		}
		out = append(out, pfx)
	}
	return out, nil
}

// homeNetwork accepts only networks that are private as a whole.
func homeNetwork(p netip.Prefix) bool {
	for _, n := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "127.0.0.0/8", "::1/128", "fc00::/7", "fe80::/10"} {
		if w := netip.MustParsePrefix(n); p.Bits() >= w.Bits() && w.Contains(p.Addr()) {
			return true
		}
	}
	return false
}

func main() {
	logs()
	c, err := load()
	if err == nil {
		cmd := "serve"
		if len(os.Args) > 1 {
			cmd = os.Args[1]
		}
		switch cmd {
		case "serve":
			if err = dropRoot(c.config, c.downloads, c.tmp); err == nil {
				err = serve(c)
			}
		case "healthcheck":
			err = healthcheck(c)
		case "reset-password":
			if err = dropRoot(); err == nil {
				err = resetPassword(c, os.Args[2:])
			}
		case "restore":
			if len(os.Args) != 3 {
				err = errors.New("usage: vidkomora restore <backup.zip>")
			} else if err = dropRoot(); err == nil {
				if err = diag.Restore(c.config, os.Args[2]); err == nil {
					fmt.Println("Restored. Start the application now.")
				}
			}
		case "version":
			fmt.Println(version)
		default:
			err = fmt.Errorf("unknown command %q; use serve, healthcheck, reset-password, restore or version", cmd)
		}
	}
	if err != nil {
		slog.Error("stopped", "error", err)
		os.Exit(1)
	}
}

func logs() {
	var level slog.Level
	_ = level.UnmarshalText([]byte(env("LOG_LEVEL", "info")))
	o := &slog.HandlerOptions{Level: level}
	var h slog.Handler = slog.NewTextHandler(os.Stderr, o)
	if env("LOG_FORMAT", "text") == "json" {
		h = slog.NewJSONHandler(os.Stderr, o)
	}
	slog.SetDefault(slog.New(h))
}

func serve(c config) error {
	for _, d := range []string{c.config, c.downloads, c.tmp} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return fmt.Errorf("%w. Check the volume and the PUID and PGID variables", err)
		}
	}
	_ = os.Setenv("TMPDIR", c.tmp) // the container may have a read-only root
	httpapi.RemoveOldCovers()
	db, err := store.Open(c.config)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer db.Close()
	set, err := settings.Load(db)
	if err != nil {
		return err
	}
	lib, err := library.Open(c.downloads)
	if err != nil {
		return err
	}
	defer lib.Close()
	policy := &egress.Policy{AllowedHosts: func() []string { return set.List("allowed_private_hosts") }}
	proxy, err := egress.NewProxy(policy)
	if err != nil {
		return err
	}
	defer proxy.Close()

	eng := engine.New(filepath.Join(c.config, "engine"), c.bundled)
	tools := &ffmpeg.Tools{Dir: c.ffmpeg, Hardware: func() bool { return set.Bool("hardware_acceleration") }}
	runner := &ytdlp.Runner{Bin: eng.Bin, Deno: c.deno, FFmpeg: c.ffmpeg, Proxy: proxy}
	q := &queue.Manager{DB: db, Settings: set, Engine: runner, Tools: tools, Library: lib, Tmp: c.tmp, Config: c.config, Fetch: policy.Client()}
	if err = q.Start(); err != nil {
		return err
	}
	defer q.Stop()
	au, err := auth.New(db)
	if err != nil {
		return err
	}
	ui, _ := fs.Sub(web.Dist, "dist")
	d := &diag.Service{Version: version, Config: c.config, Downloads: c.downloads, Tmp: c.tmp, DB: db, Settings: set, Engine: eng, Tools: tools}
	api := &httpapi.Server{DB: db, Auth: au, Queue: q, Settings: set, Engine: eng, Runner: runner, Tools: tools, Diag: d, UI: ui, BasePath: c.base, Trusted: c.trusted, NoLogin: c.noLogin}

	if len(c.noLogin) > 0 {
		slog.Warn("these networks enter without a password and get full access", "networks", c.noLogin)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go eng.Watch(ctx, func() bool { return set.Bool("engine_update_check") })
	srv := &http.Server{Addr: c.listen, Handler: api.Handler(), ReadHeaderTimeout: 15 * time.Second, IdleTimeout: 2 * time.Minute,
		BaseContext: func(net.Listener) context.Context { return ctx }} // ends event streams on shutdown
	ln, err := net.Listen("tcp", c.listen)
	if err != nil {
		return err
	}
	slog.Info("VidKomora is ready", "version", version, "address", ln.Addr().String(), "base_path", c.base+"/", "yt_dlp", eng.Status().Current)
	fail := make(chan error, 1)
	go func() { fail <- srv.Serve(ln) }()
	select {
	case err = <-fail:
		return err
	case <-ctx.Done():
	}
	slog.Info("shutting down, unfinished downloads continue after the next start")
	q.Stop()
	sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if srv.Shutdown(sctx) != nil {
		_ = srv.Close()
	}
	return nil
}

func healthcheck(c config) error {
	_, port, err := net.SplitHostPort(c.listen)
	if err != nil {
		return err
	}
	res, err := (&http.Client{Timeout: 5 * time.Second}).Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return errors.New(res.Status)
	}
	return nil
}

// resetPassword reads the new password from standard input, so it does not
// appear in the process list or the shell history.
func resetPassword(c config, args []string) error {
	f := flag.NewFlagSet("reset-password", flag.ContinueOnError)
	name := f.String("user", "", "user name")
	if err := f.Parse(args); err != nil {
		return err
	}
	db, err := store.Open(c.config)
	if err != nil {
		return err
	}
	defer db.Close()
	if *name == "" {
		if err = db.QueryRow("SELECT username FROM users ORDER BY id LIMIT 1").Scan(name); err != nil {
			return errors.New("no user exists yet, open the web page")
		}
	}
	fmt.Fprintf(os.Stderr, "New password for %s (at least 10 characters): ", *name)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if line = strings.TrimRight(line, "\r\n"); line == "" {
		return errors.Join(errors.New("no password was given; run docker exec with -i"), err)
	}
	au, err := auth.New(db)
	if err != nil {
		return err
	}
	if err = au.SetPassword(context.Background(), *name, line); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "Password changed. All sessions are closed.")
	return nil
}
