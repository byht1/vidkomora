// Package settings resolves configuration. An environment variable wins over a
// value from the UI, which wins over the default.
package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"vidkomora/internal/naming"
	"vidkomora/internal/store"
)

// Def describes one setting.
type Def struct {
	Key     string `json:"key"`
	Type    string `json:"type"` // int, bool, string, list
	Default any    `json:"default"`
	Min     int    `json:"min,omitempty"`
	Max     int    `json:"max,omitempty"`
	check   func(any) error
}

// Env returns the environment variable of a setting.
func (d Def) Env() string { return "VIDKOMORA_" + strings.ToUpper(d.Key) }

var hostRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*$`)

// Defs lists all settings.
var Defs = []Def{
	{Key: "max_downloads", Type: "int", Default: 2, Min: 1, Max: 10},
	{Key: "max_transcodes", Type: "int", Default: 1, Min: 1, Max: 4},
	{Key: "output_template", Type: "string", Default: naming.Default, check: func(v any) error { return naming.Check(v.(string)) }},
	{Key: "default_profile", Type: "string", Default: "tv"},
	{Key: "max_file_size_mb", Type: "int", Default: 0, Min: 0, Max: 10_000_000},
	{Key: "min_free_space_mb", Type: "int", Default: 1024, Min: 0, Max: 10_000_000},
	{Key: "device_file_minutes", Type: "int", Default: 60, Min: 1, Max: 43_200},
	{Key: "hardware_acceleration", Type: "bool", Default: true},
	{Key: "engine_update_check", Type: "bool", Default: true},
	{Key: "allowed_private_hosts", Type: "list", Default: []string{}, check: func(v any) error {
		for _, h := range v.([]string) {
			_, e1 := netip.ParseAddr(h)
			_, e2 := netip.ParsePrefix(h)
			if e1 != nil && e2 != nil && !hostRe.MatchString(h) {
				return fmt.Errorf("%q is not a host, an IP or a CIDR", h)
			}
		}
		return nil
	}},
}

// Item is a setting with its value and origin.
type Item struct {
	Def
	Value  any    `json:"value"`
	Source string `json:"source"` // env, saved, default
	EnvVar string `json:"env"`
}

// Settings is the live configuration.
type Settings struct {
	db     *store.DB
	mu     sync.RWMutex
	items  map[string]Item
	notify []func()
}

// ErrLocked is returned for a setting fixed by the environment.
var ErrLocked = errors.New("this setting is fixed by an environment variable")

func parse(d Def, raw any) (any, error) {
	var out any
	switch d.Type {
	case "int":
		var n int
		switch x := raw.(type) {
		case int:
			n = x
		case float64:
			n = int(x)
			if float64(n) != x {
				return nil, errors.New("must be a whole number")
			}
		case string:
			var err error
			if n, err = strconv.Atoi(strings.TrimSpace(x)); err != nil {
				return nil, errors.New("must be a whole number")
			}
		default:
			return nil, errors.New("must be a number")
		}
		if n < d.Min || n > d.Max {
			return nil, fmt.Errorf("must be from %d to %d", d.Min, d.Max)
		}
		out = n
	case "bool":
		switch x := raw.(type) {
		case bool:
			out = x
		case string:
			b, err := strconv.ParseBool(strings.TrimSpace(x))
			if err != nil {
				return nil, errors.New("must be true or false")
			}
			out = b
		default:
			return nil, errors.New("must be true or false")
		}
	case "string":
		s, ok := raw.(string)
		if !ok || len(s) > 1000 {
			return nil, errors.New("must be text")
		}
		out = strings.TrimSpace(s)
	case "list":
		l := []string{}
		add := func(s string) {
			if s = strings.TrimSpace(s); s != "" {
				l = append(l, s)
			}
		}
		switch x := raw.(type) {
		case string:
			for s := range strings.SplitSeq(x, ",") {
				add(s)
			}
		case []string:
			for _, s := range x {
				add(s)
			}
		case []any:
			for _, v := range x {
				s, ok := v.(string)
				if !ok {
					return nil, errors.New("must be a list of texts")
				}
				add(s)
			}
		default:
			return nil, errors.New("must be a list")
		}
		out = l
	}
	if d.check != nil {
		if err := d.check(out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Load reads all sources. A wrong environment value stops the start with a
// clear message.
func Load(db *store.DB) (*Settings, error) {
	s := &Settings{db: db, items: map[string]Item{}}
	saved := map[string]string{}
	rows, err := db.Query("SELECT key, value FROM settings")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err = rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		saved[k] = v
	}
	for _, d := range Defs {
		it := Item{Def: d, Value: d.Default, Source: "default", EnvVar: d.Env()}
		if raw, ok := saved[d.Key]; ok {
			var v any
			if json.Unmarshal([]byte(raw), &v) == nil {
				if v, err := parse(d, v); err == nil {
					it.Value, it.Source = v, "saved"
				}
			}
		}
		if raw, ok := os.LookupEnv(d.Env()); ok && raw != "" {
			v, err := parse(d, raw)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", d.Env(), err)
			}
			it.Value, it.Source = v, "env"
		}
		s.items[d.Key] = it
	}
	return s, rows.Err()
}

// OnChange registers a callback for saved changes.
func (s *Settings) OnChange(f func()) { s.notify = append(s.notify, f) }

// All lists the settings in a stable order.
func (s *Settings) All() []Item {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Item, 0, len(Defs))
	for _, d := range Defs {
		out = append(out, s.items[d.Key])
	}
	return out
}

func (s *Settings) get(k string) any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.items[k].Value
}

// Int returns a number.
func (s *Settings) Int(k string) int { return s.get(k).(int) }

// Bool returns a switch.
func (s *Settings) Bool(k string) bool { return s.get(k).(bool) }

// String returns a text.
func (s *Settings) String(k string) string { return s.get(k).(string) }

// List returns a copy of a list.
func (s *Settings) List(k string) []string { return slices.Clone(s.get(k).([]string)) }

// FieldError names the setting that was refused.
type FieldError struct {
	Key string
	Err error
}

func (e *FieldError) Error() string { return e.Key + ": " + e.Err.Error() }
func (e *FieldError) Unwrap() error { return e.Err }

// Update validates all values first and then saves all of them.
func (s *Settings) Update(patch map[string]any) error {
	next := map[string]any{}
	for k, raw := range patch {
		i := slices.IndexFunc(Defs, func(d Def) bool { return d.Key == k })
		if i < 0 {
			return &FieldError{k, errors.New("unknown setting")}
		}
		s.mu.RLock()
		locked := s.items[k].Source == "env"
		s.mu.RUnlock()
		if locked {
			return &FieldError{k, ErrLocked}
		}
		v, err := parse(Defs[i], raw)
		if err != nil {
			return &FieldError{k, err}
		}
		next[k] = v
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for k, v := range next {
		b, _ := json.Marshal(v)
		if _, err = tx.Exec("INSERT INTO settings VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", k, string(b)); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.mu.Lock()
	for k, v := range next {
		it := s.items[k]
		it.Value, it.Source = v, "saved"
		s.items[k] = it
	}
	s.mu.Unlock()
	for _, f := range s.notify {
		f()
	}
	return nil
}
