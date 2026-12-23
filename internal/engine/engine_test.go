package engine

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"

	"vidkomora/internal/apperr"
)

func TestBundledKeyIsReadable(t *testing.T) {
	if verify(signingKey, []byte("x"), nil) == nil {
		t.Error("empty signature accepted")
	}
	if r, err := openpgp.ReadArmoredKeyRing(bytes.NewReader(signingKey)); err != nil || len(r) == 0 {
		t.Fatal(err)
	}
}

type release struct{ zip, sums, sig []byte }

func build(t *testing.T, signer *openpgp.Entity, v string) release {
	t.Helper()
	name, _ := asset()
	var z bytes.Buffer
	w := zip.NewWriter(&z)
	f, _ := w.Create(name)
	fmt.Fprintf(f, "#!/bin/sh\necho %s\n", v)
	f, _ = w.Create("_internal/lib.txt")
	fmt.Fprint(f, "x")
	w.Close()
	r := release{zip: z.Bytes(), sums: fmt.Appendf(nil, "%x  %s.zip\n", sha256.Sum256(z.Bytes()), name)}
	var s bytes.Buffer
	if err := openpgp.DetachSign(&s, signer, bytes.NewReader(r.sums), nil); err != nil {
		t.Fatal(err)
	}
	r.sig = s.Bytes()
	return r
}

func TestInstallAndRollback(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("engine updates run on Linux")
	}
	good, _ := openpgp.NewEntity("a", "", "a@example.com", nil)
	evil, _ := openpgp.NewEntity("b", "", "b@example.com", nil)
	var key bytes.Buffer
	aw, _ := armor.Encode(&key, openpgp.PublicKeyType, nil)
	good.Serialize(aw)
	aw.Close()

	tag, r := "2026.02.02", release{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		switch filepath.Ext(q.URL.Path) {
		case ".zip":
			w.Write(r.zip)
		case ".sig":
			w.Write(r.sig)
		case "":
			if filepath.Base(q.URL.Path) == "latest" {
				fmt.Fprintf(w, `{"tag_name":%q}`, tag)
				return
			}
			w.Write(r.sums)
		}
	}))
	defer srv.Close()
	bundled := t.TempDir()
	os.WriteFile(filepath.Join(bundled, "VERSION"), []byte("2026.01.01\n"), 0o644)
	dir := filepath.Join(t.TempDir(), "engine")
	open := func() *Manager {
		m := New(dir, bundled)
		m.API, m.Files, m.Key = srv.URL+"/latest", srv.URL, key.Bytes()
		return m
	}
	m, ctx := open(), context.Background()
	expect := func(want string) {
		t.Helper()
		code, _ := apperr.CodeOf(m.Install(ctx))
		if code != want || m.Status().Current != "2026.01.01" {
			t.Errorf("code %s, current %s", code, m.Status().Current)
		}
	}
	r = build(t, evil, tag)
	expect("engine_signature")
	r = build(t, good, tag)
	r.zip = append([]byte{}, r.zip...)
	r.zip[40] ^= 1
	expect("engine_checksum")
	r = build(t, good, "2025.01.01") // signed, but it is not what it says
	expect("engine_broken")

	r = build(t, good, tag)
	if err := m.Install(ctx); err != nil {
		t.Fatal(err)
	}
	if s := open().Status(); s.Current != tag || s.Rollback != "2026.01.01" {
		t.Errorf("after restart %+v", s)
	}
	if err := m.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if s := open().Status(); s.Current != "2026.01.01" || !m.Status().Update {
		t.Errorf("after rollback %+v", s)
	}
	left, _ := filepath.Glob(filepath.Join(dir, "tmp-*"))
	if len(left) != 0 {
		t.Errorf("left behind %v", left)
	}
}
