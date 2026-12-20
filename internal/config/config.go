// Package config carga y guarda la configuración y el token de sesión.
// En Linux usa rutas XDG (os.UserConfigDir) y nunca registra secretos.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const (
	AppDirName        = "wuwa-tappo-any"
	MinScaleFactor    = 0.25
	MaxScaleFactor    = 2.0
	DefaultScale      = 0.5
	DefaultBatchSize  = 50
	DefaultFlushEvery = 5
)

// ErrInvalidConfig indica que algún campo de la configuración está fuera de rango.
var ErrInvalidConfig = errors.New("configuración inválida")

// Config contiene los ajustes persistentes de la aplicación.
type Config struct {
	// ScaleFactor multiplica toda la UI de escritorio (0.25–2.0).
	ScaleFactor float64 `json:"scale_factor"`
	// BatchSize es el número máximo de taps agrupados antes de intentar un sync.
	BatchSize int `json:"batch_size"`
	// FlushIntervalSeconds es el intervalo máximo entre intentos de sync.
	FlushIntervalSeconds int `json:"flush_interval_seconds"`
	// APIBaseURL es la URL base configurable del backend. Vacía = host oficial.
	APIBaseURL string `json:"api_base_url,omitempty"`
	// DataDir es el directorio de datos local (estado, sesión auxiliar).
	// Vacío = ruta XDG por defecto (XDG_DATA_HOME/wuwa-tappo-any).
	DataDir string `json:"data_dir,omitempty"`
	// AssetsDir es el directorio donde el extractor BYO-EXE guarda los assets
	// decodificados. Vacío = <DataDir>/assets.
	AssetsDir string `json:"assets_dir,omitempty"`
	// Anchor de la capa Wayland: bottom-right (defecto), bottom-left,
	// top-right o top-left.
	Anchor string `json:"anchor,omitempty"`
	// Márgenes lógicos persistidos tras arrastrar el pet; se multiplican por
	// ScaleFactor al aplicar.
	MarginTop    int `json:"margin_top,omitempty"`
	MarginRight  int `json:"margin_right,omitempty"`
	MarginBottom int `json:"margin_bottom,omitempty"`
	MarginLeft   int `json:"margin_left,omitempty"`
	// Positioned indica que los márgenes fueron fijados por el usuario.
	Positioned bool `json:"positioned,omitempty"`
	// HideBadge oculta el badge numérico (clic derecho).
	HideBadge bool `json:"hide_badge,omitempty"`
	// Language es el idioma de la UI: "system" (defecto), "es" o "en".
	Language string `json:"language,omitempty"`
	// MaxFPS limita la tasa de refresco del overlay: 0 = automático (30),
	// 30 o 60. No cambia la animación (se integra con el tiempo real).
	MaxFPS int `json:"max_fps,omitempty"`
	// GPURender activa el render acelerado por GPU en Android (experimental);
	// si el dispositivo no lo soporta, cae a software.
	GPURender bool `json:"gpu_render,omitempty"`
}

// ValidAnchor comprueba un nombre de anclaje soportado.
func ValidAnchor(anchor string) bool {
	switch anchor {
	case "", "bottom-right", "bottom-left", "top-right", "top-left":
		return true
	default:
		return false
	}
}

// EffectiveAnchor devuelve el anclaje efectivo (por defecto bottom-right).
func (c Config) EffectiveAnchor() string {
	if c.Anchor == "" {
		return "bottom-right"
	}
	return c.Anchor
}

// Session almacena la sesión de Kuro Games. Se guarda con permisos 0600.
// InfoToken corresponde a la cookie kuro_infoToken y viaja como
// Authorization: Bearer; ExpireAtMs es la expiración normalizada en milisegundos.
type Session struct {
	InfoToken     string `json:"info_token"`
	ExpireAtMs    int64  `json:"expire_at_ms,omitempty"`
	CUID          string `json:"cuid,omitempty"`
	LastLoginTime int64  `json:"last_login_time,omitempty"`
}

// Default devuelve la configuración por defecto.
func Default() Config {
	return Config{
		ScaleFactor:          DefaultScale,
		BatchSize:            DefaultBatchSize,
		FlushIntervalSeconds: DefaultFlushEvery,
	}
}

// Normalize aplica los valores por defecto a campos vacíos y valida el resultado.
func (c *Config) Normalize() error {
	if c.BatchSize == 0 {
		c.BatchSize = DefaultBatchSize
	}
	if c.FlushIntervalSeconds == 0 {
		c.FlushIntervalSeconds = DefaultFlushEvery
	}
	return c.Validate()
}

// Validate comprueba rangos y valores permitidos.
func (c Config) Validate() error {
	if c.ScaleFactor < MinScaleFactor || c.ScaleFactor > MaxScaleFactor {
		return fmt.Errorf("%w: scale_factor %.2f fuera de rango [%.2f, %.2f]",
			ErrInvalidConfig, c.ScaleFactor, MinScaleFactor, MaxScaleFactor)
	}
	if c.BatchSize < 1 {
		return fmt.Errorf("%w: batch_size debe ser >= 1", ErrInvalidConfig)
	}
	if c.FlushIntervalSeconds < 1 {
		return fmt.Errorf("%w: flush_interval_seconds debe ser >= 1", ErrInvalidConfig)
	}
	if !ValidAnchor(c.Anchor) {
		return fmt.Errorf("%w: anchor %q no soportado", ErrInvalidConfig, c.Anchor)
	}
	switch c.Language {
	case "", "system", "es", "en":
	default:
		return fmt.Errorf("%w: language %q no soportado", ErrInvalidConfig, c.Language)
	}
	switch c.MaxFPS {
	case 0, 30, 60:
	default:
		return fmt.Errorf("%w: max_fps %d no soportado (0, 30 o 60)", ErrInvalidConfig, c.MaxFPS)
	}
	for _, m := range []int{c.MarginTop, c.MarginRight, c.MarginBottom, c.MarginLeft} {
		if m < 0 || m > 1<<20 {
			return fmt.Errorf("%w: margen fuera de rango (%d)", ErrInvalidConfig, m)
		}
	}
	return nil
}

// DefaultDataDir devuelve el directorio de datos local de la app.
// En Linux respeta XDG_DATA_HOME (~/.local/share si no está definido).
func DefaultDataDir() (string, error) {
	if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
		return filepath.Join(xdg, AppDirName), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("no se pudo determinar el directorio de datos: %w", err)
	}
	return filepath.Join(home, ".local", "share", AppDirName), nil
}

// DefaultAssetsDir devuelve <DefaultDataDir>/assets.
func DefaultAssetsDir() (string, error) {
	data, err := DefaultDataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(data, "assets"), nil
}

// DataDir devuelve el directorio de datos efectivo (override o XDG).
func (c Config) DataDirPath() (string, error) {
	if c.DataDir != "" {
		return filepath.Clean(c.DataDir), nil
	}
	return DefaultDataDir()
}

// AssetsDirPath devuelve el directorio de assets efectivo.
func (c Config) AssetsDirPath() (string, error) {
	if c.AssetsDir != "" {
		return filepath.Clean(c.AssetsDir), nil
	}
	data, err := c.DataDirPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(data, "assets"), nil
}

// StatePath devuelve la ruta del archivo de estado del contador.
func (c Config) StatePath() (string, error) {
	dir, err := c.DataDirPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "counter.json"), nil
}

// Dir devuelve el directorio de configuración de la app (ruta XDG en Linux).
func Dir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("no se pudo determinar el directorio de configuración: %w", err)
	}
	return filepath.Join(base, AppDirName), nil
}

// Path devuelve la ruta del archivo config.json.
func Path() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

// TokenPath devuelve la ruta del archivo token.json.
func TokenPath() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "token.json"), nil
}

// Load lee config.json. Si no existe devuelve la configuración por defecto.
func Load() (Config, error) {
	path, err := Path()
	if err != nil {
		return Config{}, err
	}
	return LoadFrom(path)
}

// LoadFrom lee la configuración del archivo indicado. Si no existe usa Default().
func LoadFrom(path string) (Config, error) {
	cfg := Default()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return Config{}, fmt.Errorf("leyendo configuración: %w", err)
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("configuración corrupta en %s: %w", path, err)
	}
	if err := cfg.Normalize(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Save guarda la configuración en la ruta XDG.
func Save(cfg Config) error {
	path, err := Path()
	if err != nil {
		return err
	}
	return SaveTo(path, cfg)
}

// SaveTo valida y guarda la configuración de forma atómica en path.
func SaveTo(path string, cfg Config) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("creando directorio de configuración: %w", err)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("escribiendo configuración: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("guardando configuración: %w", err)
	}
	return nil
}

// LoadSession lee token.json. Devuelve os.ErrNotExist si no hay sesión guardada.
func LoadSession() (Session, error) {
	path, err := TokenPath()
	if err != nil {
		return Session{}, err
	}
	return LoadSessionFrom(path)
}

// LoadSessionFrom lee una sesión de la ruta indicada.
func LoadSessionFrom(path string) (Session, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Session{}, err
	}
	var s Session
	if err := json.Unmarshal(data, &s); err != nil {
		return Session{}, fmt.Errorf("token corrupto: %w", err)
	}
	return s, nil
}

// SaveSession guarda la sesión con permisos 0600.
func SaveSession(s Session) error {
	path, err := TokenPath()
	if err != nil {
		return err
	}
	return SaveSessionTo(path, s)
}

// SaveSessionTo guarda la sesión de forma atómica con permisos 0600.
func SaveSessionTo(path string, s Session) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("creando directorio de configuración: %w", err)
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("escribiendo token: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("guardando token: %w", err)
	}
	return nil
}

// ClearSession elimina el token guardado, si existe.
func ClearSession() error {
	path, err := TokenPath()
	if err != nil {
		return err
	}
	err = os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
