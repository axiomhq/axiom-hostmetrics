// Package config loads, persists, and validates the axiom-hostmetrics
// configuration. The on-disk format is TOML; the file lives under
// $XDG_CONFIG_HOME/axiom-hostmetrics/config.toml.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/adrg/xdg"
)

// CurrentVersion is the schema version this binary writes.
const CurrentVersion = 1

// Defaults populated when the user has not specified a value.
const (
	DefaultEndpoint = "https://us-east-1.aws.edge.axiom.co"
	DefaultInterval = "10s"
)

// MinInterval and MaxInterval bracket the accepted scrape cadence.
const (
	MinInterval = 1 * time.Second
	MaxInterval = 60 * time.Second
)

const (
	appDir   = "axiom-hostmetrics"
	filename = "config.toml"
)

// ErrNoConfig is returned by Load when the configuration file does not exist.
var ErrNoConfig = errors.New("config: no configuration file")

var (
	datasetRe = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
	tokenRe   = regexp.MustCompile(`^xaat-.+$`)
)

// Config is the on-disk configuration for axiom-hostmetrics. Interval is
// elided when it equals the default — the file stays minimal and the default
// is re-applied on load.
type Config struct {
	Version  int    `toml:"version"`
	Dataset  string `toml:"dataset"`
	Endpoint string `toml:"endpoint"`
	Token    string `toml:"token"`
	Interval string `toml:"interval,omitempty"`
}

// Default returns a Config pre-populated with sensible defaults but no token
// or dataset.
func Default() *Config {
	return &Config{
		Version:  CurrentVersion,
		Endpoint: DefaultEndpoint,
		Interval: DefaultInterval,
	}
}

// Path returns the canonical path of the configuration file.
func Path() string {
	return filepath.Join(xdg.ConfigHome, appDir, filename)
}

// Load reads the configuration file at the canonical path and applies any
// environment-variable overrides. It returns ErrNoConfig if the file is
// absent. It does not create the file.
func Load() (*Config, error) {
	return LoadFrom(Path())
}

// LoadFrom reads a configuration file from an explicit path. Useful for tests
// and for the --reconfigure flow.
func LoadFrom(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, ErrNoConfig
		}
		return nil, fmt.Errorf("config: read %s: %w", path, err)
	}
	cfg := Default()
	if err := toml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("config: parse %s: %w", path, err)
	}
	applyEnv(cfg)
	return cfg, nil
}

// Save writes the configuration to the canonical path. The parent directory
// is created with mode 0700 if needed; the file is written atomically with
// mode 0600.
func Save(cfg *Config) error {
	return SaveTo(cfg, Path())
}

// SaveTo writes the configuration to an explicit path. Same atomicity and
// mode guarantees as Save.
func SaveTo(cfg *Config, path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("config: create dir %s: %w", dir, err)
	}
	cfg.Version = CurrentVersion

	// Don't persist the interval if it equals the default: the file stays
	// minimal, and the default is re-applied on load. The caller's Config is
	// not mutated.
	serialized := *cfg
	if serialized.Interval == DefaultInterval {
		serialized.Interval = ""
	}

	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(&serialized); err != nil {
		return fmt.Errorf("config: encode: %w", err)
	}

	tmp, err := os.CreateTemp(dir, "config-*.toml.tmp")
	if err != nil {
		return fmt.Errorf("config: create temp: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("config: chmod: %w", err)
	}
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("config: write: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("config: close: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("config: rename: %w", err)
	}
	cleanup = false
	return nil
}

// Validate reports whether the configuration is complete and well-formed.
func (c *Config) Validate() error {
	if c.Token == "" {
		return errors.New("token is required")
	}
	if !tokenRe.MatchString(c.Token) {
		return errors.New("token must start with xaat-")
	}
	if !datasetRe.MatchString(c.Dataset) {
		return fmt.Errorf("dataset %q must match %s", c.Dataset, datasetRe.String())
	}
	u, err := url.Parse(c.Endpoint)
	if err != nil {
		return fmt.Errorf("endpoint: %w", err)
	}
	if u.Scheme != "https" {
		return errors.New("endpoint must use https://")
	}
	if u.Host == "" {
		return errors.New("endpoint missing host")
	}
	d, err := c.IntervalDuration()
	if err != nil {
		return fmt.Errorf("interval %q: %w", c.Interval, err)
	}
	if d < MinInterval || d > MaxInterval {
		return fmt.Errorf("interval %s must be between %s and %s", d, MinInterval, MaxInterval)
	}
	return nil
}

// IntervalDuration parses the Interval field as a duration. An empty Interval
// resolves to DefaultInterval — the on-disk file omits the field when it
// matches the default.
func (c *Config) IntervalDuration() (time.Duration, error) {
	intv := c.Interval
	if intv == "" {
		intv = DefaultInterval
	}
	return time.ParseDuration(intv)
}

// MaskedToken returns the token formatted for safe display.
func (c *Config) MaskedToken() string {
	return MaskToken(c.Token)
}

// MaskToken formats a token as <first5>••••<last4>, e.g. xaat-••••1234. The
// prefix identifies the token type (xaat-, xapt-, ...) and is useful context;
// the suffix lets the user confirm which token is configured without exposing
// the secret middle. Tokens of nine characters or fewer are returned as-is —
// masking can't add value without obscuring everything.
func MaskToken(tok string) string {
	const prefixLen, suffixLen = 5, 4
	if len(tok) <= prefixLen+suffixLen {
		return tok
	}
	return tok[:prefixLen] + "••••" + tok[len(tok)-suffixLen:]
}

func applyEnv(cfg *Config) {
	if v := os.Getenv("AXIOM_TOKEN"); v != "" {
		cfg.Token = v
	}
	if v := os.Getenv("AXIOM_DATASET"); v != "" {
		cfg.Dataset = v
	}
	if v := os.Getenv("AXIOM_ENDPOINT"); v != "" {
		cfg.Endpoint = v
	}
}
