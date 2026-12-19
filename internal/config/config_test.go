package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultValidate(t *testing.T) {
	cfg := Default()
	if cfg.ScaleFactor != 0.5 {
		t.Fatalf("ScaleFactor por defecto = %v, quiero 0.5", cfg.ScaleFactor)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Default() no valida: %v", err)
	}
}

func TestValidateRanges(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*Config)
		wantErr bool
	}{
		{"escala mínima", func(c *Config) { c.ScaleFactor = 0.25 }, false},
		{"escala máxima", func(c *Config) { c.ScaleFactor = 2.0 }, false},
		{"escala baja", func(c *Config) { c.ScaleFactor = 0.24 }, true},
		{"escala alta", func(c *Config) { c.ScaleFactor = 2.01 }, true},
		{"batch cero", func(c *Config) { c.BatchSize = 0 }, true},
		{"intervalo cero", func(c *Config) { c.FlushIntervalSeconds = 0 }, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := Default()
			tt.mutate(&cfg)
			err := cfg.Validate()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Validate() err = %v, wantErr = %v", err, tt.wantErr)
			}
			if err != nil && !errors.Is(err, ErrInvalidConfig) {
				t.Fatalf("error no envuelve ErrInvalidConfig: %v", err)
			}
		})
	}
}

func TestNormalizeFillsZeroValues(t *testing.T) {
	cfg := Config{ScaleFactor: 0.5}
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("Normalize() error: %v", err)
	}
	if cfg.BatchSize != DefaultBatchSize || cfg.FlushIntervalSeconds != DefaultFlushEvery {
		t.Fatalf("valores por defecto no aplicados: %+v", cfg)
	}
}

func TestLoadFromMissingReturnsDefaults(t *testing.T) {
	cfg, err := LoadFrom(filepath.Join(t.TempDir(), "no-existe.json"))
	if err != nil {
		t.Fatalf("LoadFrom() error: %v", err)
	}
	if cfg != Default() {
		t.Fatalf("LoadFrom() = %+v, quiero %+v", cfg, Default())
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "config.json")
	want := Config{ScaleFactor: 0.75, BatchSize: 10, FlushIntervalSeconds: 3, APIBaseURL: "https://api.example.test"}
	if err := SaveTo(path, want); err != nil {
		t.Fatalf("SaveTo() error: %v", err)
	}
	got, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("LoadFrom() error: %v", err)
	}
	if got != want {
		t.Fatalf("LoadFrom() = %+v, quiero %+v", got, want)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() error: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("permisos = %o, quiero 600", perm)
	}
}

func TestLoadFromCorrupt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte("{no es json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFrom(path); err == nil {
		t.Fatal("LoadFrom() debió fallar con JSON corrupto")
	}
}

func TestLoadFromOutOfRange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"scale_factor": 9}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFrom(path); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("LoadFrom() err = %v, quiero ErrInvalidConfig", err)
	}
}

func TestPathsDefaultAndOverrides(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))
	cfg := Default()
	data, err := cfg.DataDirPath()
	if err != nil {
		t.Fatal(err)
	}
	if data != filepath.Join(os.Getenv("XDG_DATA_HOME"), AppDirName) {
		t.Fatalf("DataDir = %q", data)
	}
	assets, err := cfg.AssetsDirPath()
	if err != nil {
		t.Fatal(err)
	}
	if assets != filepath.Join(data, "assets") {
		t.Fatalf("AssetsDir = %q", assets)
	}
	state, err := cfg.StatePath()
	if err != nil {
		t.Fatal(err)
	}
	if state != filepath.Join(data, "counter.json") {
		t.Fatalf("StatePath = %q", state)
	}

	custom := Config{ScaleFactor: 0.5, BatchSize: 1, FlushIntervalSeconds: 1, DataDir: "/tmp/data-x", AssetsDir: "/tmp/assets-x"}
	if got, _ := custom.DataDirPath(); got != "/tmp/data-x" {
		t.Fatalf("override DataDir = %q", got)
	}
	if got, _ := custom.AssetsDirPath(); got != "/tmp/assets-x" {
		t.Fatalf("override AssetsDir = %q", got)
	}
}

func TestSessionRoundTripAndPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "token.json")
	want := Session{InfoToken: "tok", ExpireAtMs: 1900000000000, CUID: "c1", LastLoginTime: 1900000000000}
	if err := SaveSessionTo(path, want); err != nil {
		t.Fatalf("SaveSessionTo error: %v", err)
	}
	got, err := LoadSessionFrom(path)
	if err != nil {
		t.Fatalf("LoadSessionFrom error: %v", err)
	}
	if got != want {
		t.Fatalf("sesión = %+v, quiero %+v", got, want)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("permisos = %o, quiero 600", perm)
	}
	if _, err := LoadSessionFrom(filepath.Join(t.TempDir(), "missing.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing err = %v", err)
	}
}
