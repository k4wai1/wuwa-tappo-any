package assetcache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// LatestGlobal es el subconjunto de latest-global.json que interesa para
// avisar de una versión nueva. Nunca descarga ni ejecuta instaladores.
type LatestGlobal struct {
	Version string `json:"version"`
	PubDate string `json:"pub_date"`
}

// UpdateInfo es el resultado de consultar latest-global.json en modo lectura.
type UpdateInfo struct {
	Current   string
	Latest    string
	PubDate   string
	HasUpdate bool
}

// CheckLatestGlobal consulta latest-global_host.json y latest-global.json y
// compara la versión publicada con currentVersion. Solo informa: no descarga
// ni ejecuta el instalador y no persiste URLs firmadas.
func (s *Store) CheckLatestGlobal(ctx context.Context, assetsHost, currentVersion string) (UpdateInfo, error) {
	host := strings.TrimSpace(assetsHost)
	if host == "" {
		var err error
		host, err = normalizeHost(DefaultAssetsHost)
		if err != nil {
			return UpdateInfo{}, err
		}
	} else {
		var err error
		host, err = normalizeHost(host)
		if err != nil {
			return UpdateInfo{}, err
		}
	}

	indexURL := host + latestGlobalHostPath
	indexResp, err := s.getLimited(ctx, indexURL, defaultMaxHostJSON, nil)
	if err != nil {
		return UpdateInfo{}, fmt.Errorf("assetcache: latest-global_host.json: %w", err)
	}
	if indexResp.StatusCode != http.StatusOK {
		return UpdateInfo{}, fmt.Errorf("assetcache: latest-global_host.json HTTP %d", indexResp.StatusCode)
	}
	var idx struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(indexResp.Body, &idx); err != nil {
		return UpdateInfo{}, fmt.Errorf("assetcache: latest-global_host.json inválido: %w", err)
	}
	targetURL, _, err := splitAssetRef(host, strings.TrimSpace(idx.URL))
	if err != nil || targetURL == "" {
		return UpdateInfo{}, errors.New("assetcache: latest-global_host.json sin url válida")
	}

	resp, err := s.getLimited(ctx, targetURL, defaultMaxHostJSON, map[string]string{
		"Accept": "application/json",
	})
	if err != nil {
		return UpdateInfo{}, fmt.Errorf("assetcache: latest-global.json: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return UpdateInfo{}, fmt.Errorf("assetcache: latest-global.json HTTP %d", resp.StatusCode)
	}
	var latest LatestGlobal
	if err := json.Unmarshal(resp.Body, &latest); err != nil {
		return UpdateInfo{}, fmt.Errorf("assetcache: latest-global.json inválido: %w", err)
	}
	latest.Version = strings.TrimSpace(latest.Version)
	if latest.Version == "" {
		return UpdateInfo{}, errors.New("assetcache: latest-global.json sin version")
	}
	current := strings.TrimSpace(currentVersion)
	return UpdateInfo{
		Current:   current,
		Latest:    latest.Version,
		PubDate:   latest.PubDate,
		HasUpdate: CompareVersions(latest.Version, current) > 0,
	}, nil
}

// CompareVersions compara versiones numéricas con puntos ("1.0.10" > "1.0.6").
// Componentes no numéricos se comparan como 0 tras recortar sufijos.
func CompareVersions(a, b string) int {
	as := versionParts(a)
	bs := versionParts(b)
	n := len(as)
	if len(bs) > n {
		n = len(bs)
	}
	for i := 0; i < n; i++ {
		var av, bv int
		if i < len(as) {
			av = as[i]
		}
		if i < len(bs) {
			bv = bs[i]
		}
		if av < bv {
			return -1
		}
		if av > bv {
			return 1
		}
	}
	return 0
}

func versionParts(v string) []int {
	v = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(v), "v"))
	if idx := strings.IndexAny(v, "-+ "); idx >= 0 {
		v = v[:idx]
	}
	if v == "" {
		return nil
	}
	fields := strings.Split(v, ".")
	out := make([]int, 0, len(fields))
	for _, f := range fields {
		n, err := strconv.Atoi(f)
		if err != nil || n < 0 {
			n = 0
		}
		out = append(out, n)
	}
	return out
}
