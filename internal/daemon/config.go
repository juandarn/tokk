package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Config holds the host settings of the daemon. They come from
// $XDG_CONFIG_HOME/tokk/config.json (design section 8), never from flags.
type Config struct {
	// MaxConcurrent bounds the operations (reads and acts) running in the
	// browser at once. A later --jobs fans out under this same cap.
	MaxConcurrent int
	// SessionTTL is how long a session may sit idle before it is closed.
	SessionTTL time.Duration
	// MaxSessions bounds the open sessions (each is a browser context).
	MaxSessions int
}

// DefaultConfig returns the defaults of design sections 2, 8 and 9.
func DefaultConfig() Config {
	return Config{MaxConcurrent: 8, SessionTTL: 30 * time.Minute, MaxSessions: 10}
}

// LoadConfig reads config.json from $XDG_CONFIG_HOME/tokk (default
// ~/.config/tokk). A missing file means the defaults; keys it omits keep them.
func LoadConfig(getenv func(string) string) (Config, error) {
	cfg := DefaultConfig()
	dir := getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return cfg, nil
		}
		dir = filepath.Join(home, ".config")
	}
	path := filepath.Join(dir, "tokk", "config.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return Config{}, fmt.Errorf("read %s: %w", path, err)
	}
	var f struct {
		MaxConcurrent *int    `json:"max_concurrent"`
		SessionTTL    *string `json:"session_ttl"`
		MaxSessions   *int    `json:"max_sessions"`
	}
	if err := json.Unmarshal(data, &f); err != nil {
		return Config{}, fmt.Errorf("parse %s: %w", path, err)
	}
	if f.MaxConcurrent != nil {
		if *f.MaxConcurrent < 1 {
			return Config{}, fmt.Errorf("%s: max_concurrent must be 1 or greater, got %d", path, *f.MaxConcurrent)
		}
		cfg.MaxConcurrent = *f.MaxConcurrent
	}
	if f.MaxSessions != nil {
		if *f.MaxSessions < 1 {
			return Config{}, fmt.Errorf("%s: max_sessions must be 1 or greater, got %d", path, *f.MaxSessions)
		}
		cfg.MaxSessions = *f.MaxSessions
	}
	if f.SessionTTL != nil {
		d, err := time.ParseDuration(*f.SessionTTL)
		if err != nil {
			return Config{}, fmt.Errorf("%s: session_ttl: %w", path, err)
		}
		if d <= 0 {
			return Config{}, fmt.Errorf("%s: session_ttl must be positive, got %s", path, d)
		}
		cfg.SessionTTL = d
	}
	return cfg, nil
}

// Option adjusts the Config of a Server.
type Option func(*Config)

// WithConfig replaces the whole Config.
func WithConfig(c Config) Option { return func(dst *Config) { *dst = c } }

// WithMaxConcurrent sets max_concurrent; values below 1 keep the default.
func WithMaxConcurrent(n int) Option {
	return func(c *Config) {
		if n >= 1 {
			c.MaxConcurrent = n
		}
	}
}

// WithSessionTTL sets the idle TTL; values of zero or less keep the default.
func WithSessionTTL(d time.Duration) Option {
	return func(c *Config) {
		if d > 0 {
			c.SessionTTL = d
		}
	}
}

// WithMaxSessions sets the session cap; values below 1 keep the default.
func WithMaxSessions(n int) Option {
	return func(c *Config) {
		if n >= 1 {
			c.MaxSessions = n
		}
	}
}
