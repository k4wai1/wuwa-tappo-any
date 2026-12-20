package fontsubset

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// FileName es el nombre del TTF generado dentro del directorio de fuentes.
const FileName = "app-font.ttf"

// DefaultWoff2Candidates son los .woff2 preferidos (ES/EN usan
// GenSenRounded-M/B; se acepta Prompt como alternativa si no está). Sin
// prefijos genéricos como "GenSenRounded" a propósito: también casarían con
// GenSenRoundedJP, que es CFF y no se puede subconjuntar como TrueType.
var DefaultWoff2Candidates = []string{
	"GenSenRounded-M-",
	"GenSenRounded-B-",
	"Prompt-Medium-",
	"Prompt-Bold-",
}

// FindWoff2 busca el primer .woff2 del directorio de assets que coincida con
// los prefijos dados (en orden). Devuelve "" si no hay ninguno.
func FindWoff2(assetsDir string, prefixes []string) (string, error) {
	if len(prefixes) == 0 {
		prefixes = DefaultWoff2Candidates
	}
	var files []string
	err := filepath.WalkDir(assetsDir, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		if strings.EqualFold(filepath.Ext(p), ".woff2") {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	sort.Strings(files)
	for _, prefix := range prefixes {
		for _, f := range files {
			if strings.HasPrefix(filepath.Base(f), prefix) {
				return f, nil
			}
		}
	}
	return "", nil
}

// BuildFile convierte el WOFF2 indicado en outDir/app-font.ttf.
func BuildFile(woff2Path, outDir string) (path string, size int64, res Result, err error) {
	data, err := os.ReadFile(woff2Path)
	if err != nil {
		return "", 0, Result{}, err
	}
	res, err = Subset(data, Options{})
	if err != nil {
		return "", 0, Result{}, fmt.Errorf("fontsubset: %s: %w", filepath.Base(woff2Path), err)
	}
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return "", 0, Result{}, err
	}
	path = filepath.Join(outDir, FileName)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, res.TTF, 0o600); err != nil {
		return "", 0, Result{}, err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return "", 0, Result{}, err
	}
	return path, int64(len(res.TTF)), res, nil
}
