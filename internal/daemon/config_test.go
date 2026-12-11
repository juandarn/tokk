package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDefaultConfig(t *testing.T) {
	want := Config{MaxConcurrent: 8, SessionTTL: 30 * time.Minute, MaxSessions: 10}
	if got := DefaultConfig(); got != want {
		t.Fatalf("DefaultConfig() = %+v, want %+v", got, want)
	}
}

func writeConfig(t *testing.T, body string) func(string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "tokk"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tokk", "config.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return func(k string) string {
		if k == "XDG_CONFIG_HOME" {
			return dir
		}
		return ""
	}
}

func TestLoadConfig(t *testing.T) {
	tests := []struct {
		name    string
		body    string // empty: no file at all
		want    Config
		wantErr string
	}{
		{"no file keeps the defaults", "", DefaultConfig(), ""},
		{"empty object keeps the defaults", `{}`, DefaultConfig(), ""},
		{
			"every key",
			`{"max_concurrent":3,"session_ttl":"10m","max_sessions":2}`,
			Config{MaxConcurrent: 3, SessionTTL: 10 * time.Minute, MaxSessions: 2}, "",
		},
		{"only max_concurrent", `{"max_concurrent":1}`, Config{MaxConcurrent: 1, SessionTTL: 30 * time.Minute, MaxSessions: 10}, ""},
		{"unknown keys are ignored", `{"max_concurrent":2,"future":true}`, Config{MaxConcurrent: 2, SessionTTL: 30 * time.Minute, MaxSessions: 10}, ""},
		{"malformed json", `{nope`, Config{}, "config.json"},
		{"max_concurrent must be positive", `{"max_concurrent":0}`, Config{}, "max_concurrent must be 1 or greater"},
		{"max_concurrent negative", `{"max_concurrent":-4}`, Config{}, "max_concurrent must be 1 or greater"},
		{"max_sessions must be positive", `{"max_sessions":0}`, Config{}, "max_sessions must be 1 or greater"},
		{"session_ttl must parse", `{"session_ttl":"soon"}`, Config{}, "session_ttl"},
		{"session_ttl must be positive", `{"session_ttl":"0s"}`, Config{}, "session_ttl must be positive"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			getenv := func(string) string { return "" }
			if tt.body != "" {
				getenv = writeConfig(t, tt.body)
			} else {
				dir := t.TempDir()
				getenv = func(k string) string {
					if k == "XDG_CONFIG_HOME" {
						return dir
					}
					return ""
				}
			}
			got, err := LoadConfig(getenv)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("got %+v, %v; want %+v", got, err, tt.want)
			}
		})
	}
}

func TestOptionsOverrideTheConfig(t *testing.T) {
	s := New(&fakeReader{}, WithMaxConcurrent(3), WithSessionTTL(time.Minute), WithMaxSessions(4))
	want := Config{MaxConcurrent: 3, SessionTTL: time.Minute, MaxSessions: 4}
	if s.cfg != want {
		t.Fatalf("cfg = %+v, want %+v", s.cfg, want)
	}
	s = New(&fakeReader{}, WithConfig(Config{MaxConcurrent: 5, SessionTTL: time.Hour, MaxSessions: 6}))
	if want := (Config{MaxConcurrent: 5, SessionTTL: time.Hour, MaxSessions: 6}); s.cfg != want {
		t.Fatalf("cfg = %+v, want %+v", s.cfg, want)
	}
}
