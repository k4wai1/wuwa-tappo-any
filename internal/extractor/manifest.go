package extractor

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"path"
	"sort"
	"strings"
)

const manifestFileName = "manifest.json"

// ManifestAsset describe un asset extraído usando solo metadatos.
type ManifestAsset struct {
	Path   string `json:"path"`
	Type   string `json:"type"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
}

// Manifest es el índice local que Android/Linux usan para conocer tamaños
// nativos de imágenes sin volver a inspeccionar cada archivo.
type Manifest struct {
	Schema       int             `json:"schema"`
	Generator    string          `json:"generator"`
	Version      string          `json:"version"`
	SkippedFonts int             `json:"skipped_fonts,omitempty"`
	SkippedBytes int64           `json:"skipped_bytes,omitempty"`
	Assets       []ManifestAsset `json:"assets"`
}

type manifestSink struct {
	dir          DirSink
	assets       []ManifestAsset
	bytes        int64
	manifestSize int
	skippedFonts int
	skippedBytes int64
}

func cleanAssetRelPath(relPath string) string {
	s := strings.TrimPrefix(strings.ReplaceAll(relPath, "\\", "/"), "/")
	return path.Clean(s)
}

func assetTypeFor(cleanPath string) string {
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(cleanPath), "."))
	switch ext {
	case "jpg":
		return "jpeg"
	case "":
		return "bin"
	default:
		return ext
	}
}

func inspectAsset(cleanPath string, data []byte) (string, int, int) {
	typ := assetTypeFor(cleanPath)
	var w, h int
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
		w, h = cfg.Width, cfg.Height
	}
	return typ, w, h
}

func (m *manifestSink) PutAsset(ctx context.Context, relPath string, data []byte) error {
	if err := m.dir.PutAsset(ctx, relPath, data); err != nil {
		return err
	}
	clean := cleanAssetRelPath(relPath)
	sum := sha256.Sum256(data)
	typ, w, h := inspectAsset(clean, data)
	m.assets = append(m.assets, ManifestAsset{
		Path:   clean,
		Type:   typ,
		SHA256: hex.EncodeToString(sum[:]),
		Size:   int64(len(data)),
		Width:  w,
		Height: h,
	})
	m.bytes += int64(len(data))
	return nil
}

func (m *manifestSink) write(ctx context.Context, version string) error {
	assets := append([]ManifestAsset(nil), m.assets...)
	sort.Slice(assets, func(i, j int) bool { return assets[i].Path < assets[j].Path })
	man := Manifest{
		Schema:       1,
		Generator:    "wuwa-tappo-any/extractor",
		Version:      version,
		SkippedFonts: m.skippedFonts,
		SkippedBytes: m.skippedBytes,
		Assets:       assets,
	}
	data, err := json.MarshalIndent(man, "", "  ")
	if err != nil {
		return fmt.Errorf("extractor: serializando manifest: %w", err)
	}
	data = append(data, '\n')
	if err := m.dir.PutAsset(ctx, manifestFileName, data); err != nil {
		return fmt.Errorf("extractor: escribiendo manifest: %w", err)
	}
	m.manifestSize = len(data)
	return nil
}
