package config

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const (
	wantTokenPrefixErr = "xaat-"
	wantDatasetErr     = "dataset"
	wantIntervalErr    = "interval"
)

func TestLoadFrom_MissingFile(t *testing.T) {
	dir := t.TempDir()
	_, err := LoadFrom(filepath.Join(dir, "does-not-exist.toml"))
	if !errors.Is(err, ErrNoConfig) {
		t.Fatalf("got %v, want ErrNoConfig", err)
	}
}

func TestSaveLoad_RoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "config.toml")

	original := &Config{
		Version:  CurrentVersion,
		Dataset:  placeholderDataset,
		Endpoint: DefaultEndpoint,
		Token:    "xaat-secrettoken1234",
		Interval: DefaultInterval,
	}
	if err := SaveTo(original, path); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}

	if runtime.GOOS != "windows" {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat file: %v", err)
		}
		if mode := fi.Mode().Perm(); mode != 0o600 {
			t.Errorf("file mode = %#o, want 0600", mode)
		}
		di, err := os.Stat(filepath.Dir(path))
		if err != nil {
			t.Fatalf("stat dir: %v", err)
		}
		if mode := di.Mode().Perm(); mode != 0o700 {
			t.Errorf("dir mode = %#o, want 0700", mode)
		}
	}

	loaded, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if *loaded != *original {
		t.Errorf("round-trip mismatch:\n got  %+v\n want %+v", loaded, original)
	}
}

func TestSaveTo_AtomicWrite_LeavesNoTempFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := SaveTo(validConfig(), path); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Errorf("temp file %q left behind", e.Name())
		}
	}
}

func TestLoadFrom_EnvOverridesPrecedence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := SaveTo(validConfig(), path); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}

	t.Setenv("AXIOM_TOKEN", "xaat-envtoken1234")
	t.Setenv("AXIOM_DATASET", "env-dataset")
	t.Setenv("AXIOM_ENDPOINT", "https://env.example.com")

	loaded, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if loaded.Token != "xaat-envtoken1234" {
		t.Errorf("Token = %q, want env override", loaded.Token)
	}
	if loaded.Dataset != "env-dataset" {
		t.Errorf("Dataset = %q, want env override", loaded.Dataset)
	}
	if loaded.Endpoint != "https://env.example.com" {
		t.Errorf("Endpoint = %q, want env override", loaded.Endpoint)
	}
	if loaded.Interval != DefaultInterval {
		t.Errorf("Interval = %q, want value from file (no env override defined)", loaded.Interval)
	}
}

func TestLoadFrom_EmptyEnvVarDoesNotOverride(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := SaveTo(validConfig(), path); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}
	t.Setenv("AXIOM_TOKEN", "")
	loaded, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if loaded.Token != validConfig().Token {
		t.Errorf("empty env var overrode file value: got %q", loaded.Token)
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*Config)
		wantSub string // substring expected in error; empty means no error
	}{
		{"valid", func(*Config) {}, ""},
		{"empty token", func(c *Config) { c.Token = "" }, "token"},
		{"token wrong prefix", func(c *Config) { c.Token = "xapt-something" }, wantTokenPrefixErr},
		{"token bare", func(c *Config) { c.Token = "somesecret1234" }, wantTokenPrefixErr},
		{"token just prefix", func(c *Config) { c.Token = wantTokenPrefixErr }, wantTokenPrefixErr},
		{"token valid", func(c *Config) { c.Token = "xaat-a" }, ""},
		{"empty dataset", func(c *Config) { c.Dataset = "" }, wantDatasetErr},
		{"dataset with space", func(c *Config) { c.Dataset = "bad name" }, wantDatasetErr},
		{"dataset with dot", func(c *Config) { c.Dataset = "bad.name" }, wantDatasetErr},
		{"endpoint http", func(c *Config) { c.Endpoint = "http://example.com" }, "https"},
		{"endpoint no host", func(c *Config) { c.Endpoint = "https://" }, "host"},
		{"endpoint garbage", func(c *Config) { c.Endpoint = "://!!!" }, "endpoint"},
		{"interval unparseable", func(c *Config) { c.Interval = "ten" }, wantIntervalErr},
		{"interval too small", func(c *Config) { c.Interval = "500ms" }, wantIntervalErr},
		{"interval too large", func(c *Config) { c.Interval = "5m" }, wantIntervalErr},
		{"interval at min", func(c *Config) { c.Interval = "1s" }, ""},
		{"interval at max", func(c *Config) { c.Interval = "60s" }, ""},
		{"interval unset uses default", func(c *Config) { c.Interval = "" }, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := validConfig()
			tc.mutate(c)
			err := c.Validate()
			if tc.wantSub == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantSub)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Errorf("error %q does not contain %q", err, tc.wantSub)
			}
		})
	}
}

func TestMaskToken(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"empty", "", ""},
		{"short returned as-is", "abc", "abc"},
		{"exactly nine returned as-is", "xaat-1234", "xaat-1234"},
		{"long token masked", "xaat-supersecrettoken1234", "xaat-••••1234"},
		{"different prefix preserved", "xapt-anothersecret9999", "xapt-••••9999"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := MaskToken(tc.in)
			if got != tc.want {
				t.Errorf("MaskToken(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// TestMaskToken_DoesNotLeakMiddle verifies that for a sufficiently long token
// no substring of length >= 5 from the secret middle survives masking.
func TestMaskToken_DoesNotLeakMiddle(t *testing.T) {
	tok := "xaat-supersecrettoken1234"
	masked := MaskToken(tok)
	middle := tok[5 : len(tok)-4]
	for n := 5; n <= len(middle); n++ {
		for i := 0; i+n <= len(middle); i++ {
			frag := middle[i : i+n]
			if strings.Contains(masked, frag) {
				t.Fatalf("masked %q leaks middle fragment %q", masked, frag)
			}
		}
	}
}

func TestSaveTo_OmitsDefaultInterval(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	cfg := validConfig() // Interval = "10s" = DefaultInterval
	if err := SaveTo(cfg, path); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if strings.Contains(string(data), "interval") {
		t.Errorf("file should omit default interval but contains it:\n%s", data)
	}
	// Caller's Config must remain untouched.
	if cfg.Interval != DefaultInterval {
		t.Errorf("SaveTo mutated caller's Interval: got %q", cfg.Interval)
	}
}

func TestSaveTo_WritesExplicitInterval(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	cfg := validConfig()
	cfg.Interval = "5s"
	if err := SaveTo(cfg, path); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !strings.Contains(string(data), `interval = "5s"`) {
		t.Errorf("expected explicit interval in file:\n%s", data)
	}
}

func TestLoadFrom_AppliesDefaultIntervalForMissingField(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	// Save a config whose Interval matches the default — the file will omit
	// the field entirely. Load must re-apply the default.
	if err := SaveTo(validConfig(), path); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}
	loaded, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if loaded.Interval != DefaultInterval {
		t.Errorf("loaded Interval = %q, want default %q", loaded.Interval, DefaultInterval)
	}
}

func validConfig() *Config {
	return &Config{
		Version:  CurrentVersion,
		Dataset:  placeholderDataset,
		Endpoint: DefaultEndpoint,
		Token:    "xaat-secrettoken1234",
		Interval: DefaultInterval,
	}
}
