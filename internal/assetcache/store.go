package assetcache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultMaxAssetBytes   = 8 << 20
	defaultMaxCatalogBytes = 4 << 20
	defaultMaxHostJSON     = 1 << 20
)

// Config configura el almacén de assets. Root y BaseDir son inyectables para
// Linux (XDG) y Android (almacenamiento interno).
type Config struct {
	// Root es el directorio de caché de catálogo y PNG descargados.
	// Vacío = DefaultRoot() (XDG en Linux/escritorio).
	Root string
	// BaseDir es el directorio de assets extraídos del BYO-EXE (solo lectura).
	BaseDir string
	// HTTPClient permite inyectar cliente/transporte en tests.
	HTTPClient *http.Client
	// MaxAssetBytes limita cada PNG descargado (8 MiB por defecto).
	MaxAssetBytes int64
	// MaxCatalogBytes limita appearance_asset.json (4 MiB por defecto).
	MaxCatalogBytes int64
	// MaxCacheBytes, si es > 0, expulsa los archivos descargados más antiguos.
	MaxCacheBytes int64
}

// DefaultRoot devuelve el directorio de caché XDG de la app.
func DefaultRoot() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("assetcache: no se pudo determinar cache dir: %w", err)
	}
	return filepath.Join(base, "wuwa-tappo-any", "assets"), nil
}

type catalogMeta struct {
	AssetsHost   string `json:"assets_host"`
	AssetsJSONTs int64  `json:"assets_json_ts"`
	ETag         string `json:"etag,omitempty"`
	LastModified string `json:"last_modified,omitempty"`
	FetchedAt    int64  `json:"fetched_at"`
}

// Asset es el resultado de resolver un asset: ruta en disco, bytes y origen.
type Asset struct {
	Path    string
	RelPath string
	Source  string // "cache", "base" o "remote"
	Bytes   int64
}

type inflightCall struct {
	done  chan struct{}
	asset Asset
	err   error
}

// Store es la caché de catálogo y assets bajo demanda.
type Store struct {
	cfg Config

	catalogMu sync.Mutex

	mu       sync.Mutex
	catalog  *Catalog
	meta     catalogMeta
	inflight map[string]*inflightCall
}

// New crea un Store, carga si existe la caché previa y aplica límites por defecto.
func New(cfg Config) (*Store, error) {
	return newStore(cfg)
}

// Open devuelve el Store compartido (por Root) ya existente o crea uno nuevo:
// varias vistas o hilos no reabren ni reindexan el BYO-EXE. El BaseDir se toma
// del Store vivo para que aportar o cambiar el .exe no deje un índice viejo.
func Open(cfg Config) (*Store, error) {
	key := storeKey(cfg)
	storeMu.Lock()
	defer storeMu.Unlock()
	if s, ok := openStores[key]; ok {
		if base := strings.TrimSpace(cfg.BaseDir); base != "" && s.cfg.BaseDir != filepath.Clean(base) {
			s.cfg.BaseDir = filepath.Clean(base)
		}
		return s, nil
	}
	s, err := newStore(cfg)
	if err != nil {
		return nil, err
	}
	openStores[key] = s
	return s, nil
}

var (
	storeMu    sync.Mutex
	openStores = map[string]*Store{}
)

// storeKey identifica un Store compartido por su Root efectivo: el BaseDir
// puede variar (el usuario aporta el .exe después) sin crear otro Store.
func storeKey(cfg Config) string {
	root := strings.TrimSpace(cfg.Root)
	if root == "" {
		if def, err := DefaultRoot(); err == nil {
			root = def
		}
	}
	return filepath.Clean(root)
}

func newStore(cfg Config) (*Store, error) {
	if strings.TrimSpace(cfg.Root) == "" {
		root, err := DefaultRoot()
		if err != nil {
			return nil, err
		}
		cfg.Root = root
	}
	cfg.Root = filepath.Clean(cfg.Root)
	if strings.TrimSpace(cfg.BaseDir) != "" {
		cfg.BaseDir = filepath.Clean(cfg.BaseDir)
	}
	if cfg.MaxAssetBytes <= 0 {
		cfg.MaxAssetBytes = defaultMaxAssetBytes
	}
	if cfg.MaxCatalogBytes <= 0 {
		cfg.MaxCatalogBytes = defaultMaxCatalogBytes
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 30 * time.Second}
	}
	s := &Store{
		cfg:      cfg,
		inflight: make(map[string]*inflightCall),
	}
	if meta, cat, ok := loadDiskCatalog(cfg.Root); ok {
		s.meta = meta
		s.catalog = cat
	}
	return s, nil
}

// diskCatalog es el catálogo parseado de un Root, compartido entre Stores.
type diskCatalog struct {
	mu    sync.Mutex
	meta  catalogMeta
	cat   *Catalog
	size  int64
	mtime int64
}

// diskCatalogs comparte el appearance_asset.json ya parseado por Root: crear un
// Store nuevo (cada tick de render) no vuelve a leer ni re-parsear el JSON.
var diskCatalogs sync.Map // root -> *diskCatalog

func sharedCatalog(root string) *diskCatalog {
	if dc, ok := diskCatalogs.Load(root); ok {
		return dc.(*diskCatalog)
	}
	dc, _ := diskCatalogs.LoadOrStore(root, &diskCatalog{})
	return dc.(*diskCatalog)
}

// loadDiskCatalog devuelve metadatos y catálogo de Root, parseando el JSON sólo
// la primera vez por proceso (después se reutiliza el mapa en memoria). Si el
// archivo cambia en disco (tamaño/mtime), se vuelve a parsear.
func loadDiskCatalog(root string) (catalogMeta, *Catalog, bool) {
	dc := sharedCatalog(root)
	dc.mu.Lock()
	defer dc.mu.Unlock()
	fi, statErr := os.Stat(filepath.Join(root, appearanceAssetFile))
	if dc.cat != nil && statErr == nil && fi.Size() == dc.size && fi.ModTime().UnixNano() == dc.mtime {
		return dc.meta, dc.cat, true
	}
	var meta catalogMeta
	if metaRaw, err := os.ReadFile(filepath.Join(root, catalogMetaFile)); err == nil {
		_ = json.Unmarshal(metaRaw, &meta)
	}
	catRaw, err := os.ReadFile(filepath.Join(root, appearanceAssetFile))
	if err != nil {
		return catalogMeta{}, nil, false
	}
	cat, err := parseCatalog(catRaw)
	if err != nil {
		return catalogMeta{}, nil, false
	}
	dc.meta = meta
	dc.cat = cat
	if statErr == nil {
		dc.size = fi.Size()
		dc.mtime = fi.ModTime().UnixNano()
	}
	return meta, cat, true
}

// updateDiskCatalog refleja en la caché compartida el catálogo recién guardado.
func updateDiskCatalog(root string, meta catalogMeta, cat *Catalog) {
	dc := sharedCatalog(root)
	dc.mu.Lock()
	dc.meta = meta
	dc.cat = cat
	if fi, err := os.Stat(filepath.Join(root, appearanceAssetFile)); err == nil {
		dc.size = fi.Size()
		dc.mtime = fi.ModTime().UnixNano()
	}
	dc.mu.Unlock()
}

// Root devuelve el directorio de caché efectivo.
func (s *Store) Root() string { return s.cfg.Root }

// BaseDir es el directorio de assets extraídos del BYO-EXE (puede ser "").
func (s *Store) BaseDir() string { return s.cfg.BaseDir }

func (s *Store) catalogPath() string { return filepath.Join(s.cfg.Root, appearanceAssetFile) }
func (s *Store) metaPath() string    { return filepath.Join(s.cfg.Root, catalogMetaFile) }

// SyncCatalog consulta activity-config y sincroniza appearance_asset.json.
func (s *Store) SyncCatalog(ctx context.Context, src ActivitySource) (CatalogStatus, error) {
	if src == nil {
		return CatalogStatus{}, errors.New("assetcache: ActivitySource nil")
	}
	raw, err := src.ActivityConfig(ctx)
	if err != nil {
		return CatalogStatus{}, fmt.Errorf("assetcache: activity-config: %w", err)
	}
	act, err := ParseActivityConfig(raw)
	if err != nil {
		return CatalogStatus{}, err
	}
	return s.EnsureCatalog(ctx, act.AssetsHost, act.AssetsJSONTs)
}

// EnsureCatalog reutiliza la caché si host y assets_json_ts coinciden; si no,
// resuelve appearance_asset_host.json y descarga appearance_asset.json (con
// validadores HTTP si los hay). Nunca descarga las imágenes del catálogo.
func (s *Store) EnsureCatalog(ctx context.Context, assetsHost string, assetsJSONTs int64) (CatalogStatus, error) {
	host, err := normalizeHost(assetsHost)
	if err != nil {
		return CatalogStatus{}, err
	}
	if strings.TrimSpace(assetsHost) == "" {
		host, err = normalizeHost(DefaultAssetsHost)
		if err != nil {
			return CatalogStatus{}, err
		}
	}

	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()

	s.mu.Lock()
	cat := s.catalog
	meta := s.meta
	s.mu.Unlock()

	if cat != nil && meta.AssetsHost == host && assetsJSONTs > 0 && meta.AssetsJSONTs == assetsJSONTs {
		return s.status(cat, meta, CatalogStatus{FromCache: true}), nil
	}
	// Otro Store del mismo Root pudo haber descargado el catálogo ya: úsalo
	// en vez de volver a pedirlo a la red.
	if dMeta, dCat, ok := loadDiskCatalog(s.cfg.Root); ok &&
		dCat != nil && dMeta.AssetsHost == host && assetsJSONTs > 0 && dMeta.AssetsJSONTs == assetsJSONTs {
		s.mu.Lock()
		s.catalog = dCat
		s.meta = dMeta
		s.mu.Unlock()
		return s.status(dCat, dMeta, CatalogStatus{FromCache: true}), nil
	}

	indexURL := host + appearanceHostPath + "?v=" + strconv.FormatInt(time.Now().UnixMilli(), 10)
	indexResp, err := s.getLimited(ctx, indexURL, defaultMaxHostJSON, nil)
	if err != nil {
		return CatalogStatus{}, fmt.Errorf("assetcache: appearance_asset_host.json: %w", err)
	}
	if indexResp.StatusCode != http.StatusOK {
		return CatalogStatus{}, fmt.Errorf("assetcache: appearance_asset_host.json HTTP %d", indexResp.StatusCode)
	}
	var idx struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(indexResp.Body, &idx); err != nil {
		return CatalogStatus{}, fmt.Errorf("assetcache: appearance_asset_host.json inválido: %w", err)
	}
	targetURL, _, err := splitAssetRef(host, strings.TrimSpace(idx.URL))
	if err != nil {
		return CatalogStatus{}, fmt.Errorf("assetcache: URL de catálogo inválida: %w", err)
	}
	if idx.URL == "" {
		return CatalogStatus{}, errors.New("assetcache: appearance_asset_host.json sin url")
	}

	headers := map[string]string{}
	if cat != nil && meta.AssetsHost == host {
		if meta.ETag != "" {
			headers["If-None-Match"] = meta.ETag
		}
		if meta.LastModified != "" {
			headers["If-Modified-Since"] = meta.LastModified
		}
	}
	resp, err := s.getLimited(ctx, targetURL, s.cfg.MaxCatalogBytes, headers)
	if err != nil {
		return CatalogStatus{}, fmt.Errorf("assetcache: appearance_asset.json: %w", err)
	}
	now := time.Now().UnixMilli()
	switch resp.StatusCode {
	case http.StatusNotModified:
		if cat == nil || meta.AssetsHost != host {
			return CatalogStatus{}, errors.New("assetcache: HTTP 304 sin catálogo en caché")
		}
		meta.AssetsJSONTs = assetsJSONTs
		meta.FetchedAt = now
		if et := resp.Header.Get("ETag"); et != "" {
			meta.ETag = et
		}
		if lm := resp.Header.Get("Last-Modified"); lm != "" {
			meta.LastModified = lm
		}
		if err := s.saveMeta(meta); err != nil {
			return CatalogStatus{}, err
		}
		s.mu.Lock()
		s.meta = meta
		s.mu.Unlock()
		updateDiskCatalog(s.cfg.Root, meta, cat)
		return s.status(cat, meta, CatalogStatus{FromCache: true, NotModified: true}), nil
	case http.StatusOK:
	default:
		return CatalogStatus{}, fmt.Errorf("assetcache: appearance_asset.json HTTP %d", resp.StatusCode)
	}

	newCat, err := parseCatalog(resp.Body)
	if err != nil {
		return CatalogStatus{}, err
	}
	if err := writeFileAtomic(s.catalogPath(), resp.Body, 0o644); err != nil {
		return CatalogStatus{}, fmt.Errorf("assetcache: guardando catálogo: %w", err)
	}
	newMeta := catalogMeta{
		AssetsHost:   host,
		AssetsJSONTs: assetsJSONTs,
		ETag:         resp.Header.Get("ETag"),
		LastModified: resp.Header.Get("Last-Modified"),
		FetchedAt:    now,
	}
	if err := s.saveMeta(newMeta); err != nil {
		return CatalogStatus{}, err
	}
	s.mu.Lock()
	s.catalog = newCat
	s.meta = newMeta
	s.mu.Unlock()
	updateDiskCatalog(s.cfg.Root, newMeta, newCat)
	return s.status(newCat, newMeta, CatalogStatus{Downloaded: true, CatalogBytes: int64(len(resp.Body))}), nil
}

func (s *Store) saveMeta(meta catalogMeta) error {
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := writeFileAtomic(s.metaPath(), data, 0o644); err != nil {
		return fmt.Errorf("assetcache: guardando metadatos: %w", err)
	}
	return nil
}

func (s *Store) status(cat *Catalog, meta catalogMeta, st CatalogStatus) CatalogStatus {
	st.AssetsHost = meta.AssetsHost
	st.AssetsJSONTs = meta.AssetsJSONTs
	st.Counts = cat.counts()
	if fi, err := os.Stat(s.catalogPath()); err == nil {
		st.CatalogBytes = fi.Size()
	}
	return st
}

// assetPaths valida una referencia del catálogo y devuelve la URL de descarga
// (si hay host), la ruta relativa segura y su ubicación en la caché local.
func (s *Store) assetPaths(rawURL string) (requestURL, rel, cachePath string, err error) {
	s.mu.Lock()
	host := s.meta.AssetsHost
	s.mu.Unlock()
	host, err = normalizeHost(host)
	if err != nil || host == "" {
		host, _ = normalizeHost(DefaultAssetsHost)
	}
	requestURL, rel, err = splitAssetRef(host, rawURL)
	if err != nil {
		return "", "", "", err
	}
	if err := ensureAssetExt(rel); err != nil {
		return "", "", "", fmt.Errorf("assetcache: ruta de asset inválida: %w", err)
	}
	cachePath, err = secureJoin(s.cfg.Root, rel)
	if err != nil {
		return "", "", "", err
	}
	return requestURL, rel, cachePath, nil
}

// resolveLocal busca un asset ya presente en la caché descargada o en BaseDir
// (BYO-EXE), sin realizar peticiones de red.
func (s *Store) resolveLocal(rel, cachePath string) (Asset, bool) {
	if fi, err := os.Stat(cachePath); err == nil && fi.Mode().IsRegular() && fi.Size() > 0 {
		if s.cfg.MaxCacheBytes > 0 {
			now := time.Now()
			_ = os.Chtimes(cachePath, now, now)
		}
		return Asset{Path: cachePath, RelPath: rel, Source: "cache", Bytes: fi.Size()}, true
	}
	if s.cfg.BaseDir != "" {
		if p, ok := lookupBase(s.cfg.BaseDir, rel); ok {
			fi, err := os.Stat(p)
			if err == nil && fi.Mode().IsRegular() {
				return Asset{Path: p, RelPath: rel, Source: "base", Bytes: fi.Size()}, true
			}
		}
	}
	return Asset{}, false
}

// ResolveLocal resuelve un asset únicamente desde la caché local o BaseDir;
// nunca toca la red. Devuelve error si el PNG aún no está en disco.
func (s *Store) ResolveLocal(rawURL string) (Asset, error) {
	_, rel, cachePath, err := s.assetPaths(rawURL)
	if err != nil {
		return Asset{}, err
	}
	if a, ok := s.resolveLocal(rel, cachePath); ok {
		return a, nil
	}
	return Asset{}, fmt.Errorf("assetcache: %s no está en caché local ni en BYO-EXE", rel)
}

// Resolve busca un asset por URL relativa/absoluta del catálogo en este orden:
// caché descargada -> BaseDir del BYO-EXE -> descarga puntual al assets_host.
func (s *Store) Resolve(ctx context.Context, rawURL string) (Asset, error) {
	if err := ctx.Err(); err != nil {
		return Asset{}, err
	}
	requestURL, rel, cachePath, err := s.assetPaths(rawURL)
	if err != nil {
		return Asset{}, err
	}
	if a, ok := s.resolveLocal(rel, cachePath); ok {
		return a, nil
	}
	if requestURL == "" {
		return Asset{}, errors.New("assetcache: assets_host desconocido para descarga")
	}

	s.mu.Lock()
	if call, ok := s.inflight[rel]; ok {
		s.mu.Unlock()
		select {
		case <-call.done:
			return call.asset, call.err
		case <-ctx.Done():
			return Asset{}, ctx.Err()
		}
	}
	call := &inflightCall{done: make(chan struct{})}
	s.inflight[rel] = call
	s.mu.Unlock()

	asset, err := s.downloadToCache(ctx, requestURL, rel, cachePath)
	s.mu.Lock()
	delete(s.inflight, rel)
	s.mu.Unlock()
	call.asset = asset
	call.err = err
	close(call.done)
	return asset, err
}

func (s *Store) downloadToCache(ctx context.Context, requestURL, rel, cachePath string) (Asset, error) {
	resp, err := s.getLimited(ctx, requestURL, s.cfg.MaxAssetBytes, map[string]string{
		"Accept": "image/png,image/*;q=0.9,*/*;q=0.1",
	})
	if err != nil {
		return Asset{}, fmt.Errorf("assetcache: descargando %s: %w", rel, err)
	}
	if resp.StatusCode != http.StatusOK {
		return Asset{}, fmt.Errorf("assetcache: descargando %s: HTTP %d", rel, resp.StatusCode)
	}
	if len(resp.Body) == 0 {
		return Asset{}, fmt.Errorf("assetcache: %s vacío", rel)
	}
	if strings.EqualFold(filepath.Ext(rel), ".png") && !hasPNGSignature(resp.Body) {
		return Asset{}, fmt.Errorf("assetcache: %s no tiene firma PNG válida", rel)
	}
	if err := writeFileAtomic(cachePath, resp.Body, 0o644); err != nil {
		return Asset{}, fmt.Errorf("assetcache: escribiendo %s: %w", rel, err)
	}
	if s.cfg.MaxCacheBytes > 0 {
		_ = s.pruneCache(rel)
	}
	return Asset{Path: cachePath, RelPath: rel, Source: "remote", Bytes: int64(len(resp.Body))}, nil
}

func hasPNGSignature(b []byte) bool {
	return len(b) >= 8 && string(b[:8]) == "\x89PNG\r\n\x1a\n"
}

func (s *Store) pruneCache(keepRel string) error {
	type item struct {
		path string
		size int64
		mod  time.Time
	}
	var items []item
	var total int64
	err := filepath.WalkDir(s.cfg.Root, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(s.cfg.Root, p)
		if err != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if relSlash == appearanceAssetFile || relSlash == catalogMetaFile || strings.HasPrefix(filepath.Base(p), ".tmp-") {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		total += fi.Size()
		items = append(items, item{path: p, size: fi.Size(), mod: fi.ModTime()})
		return nil
	})
	if err != nil || total <= s.cfg.MaxCacheBytes {
		return err
	}
	sort.Slice(items, func(i, j int) bool { return items[i].mod.Before(items[j].mod) })
	for _, it := range items {
		if total <= s.cfg.MaxCacheBytes {
			break
		}
		if filepath.ToSlash(it.path) == filepath.ToSlash(filepath.Join(s.cfg.Root, filepath.FromSlash(keepRel))) {
			continue
		}
		if os.Remove(it.path) == nil {
			total -= it.size
		}
	}
	return nil
}

// limitedResp es una respuesta HTTP ya leída con límite de bytes.
type limitedResp struct {
	StatusCode int
	Header     http.Header
	Body       []byte
}

// getLimited realiza GET sin credenciales y con límite estricto de bytes.
func (s *Store) getLimited(ctx context.Context, rawURL string, limit int64, headers map[string]string) (*limitedResp, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "wuwa-tappo-any/1.0.6")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := s.cfg.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	out := &limitedResp{StatusCode: resp.StatusCode, Header: resp.Header.Clone()}
	if resp.StatusCode == http.StatusNotModified {
		return out, nil
	}
	if resp.ContentLength > limit {
		return nil, fmt.Errorf("respuesta excede %d bytes", limit)
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if readErr != nil {
		return nil, readErr
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("respuesta excede %d bytes", limit)
	}
	out.Body = body
	return out, nil
}

func normalizeHost(raw string) (string, error) {
	host := strings.TrimRight(strings.TrimSpace(raw), "/")
	if host == "" {
		return "", nil
	}
	u, err := url.Parse(host)
	if err != nil {
		return "", fmt.Errorf("assetcache: host inválido: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("assetcache: host inválido %q", raw)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("assetcache: host con componentes inesperados %q", raw)
	}
	return u.String(), nil
}

// splitAssetRef valida una URL/ruta del catálogo y devuelve la URL de descarga
// (si hay host) y la ruta relativa segura para el sistema de archivos.
func splitAssetRef(host, raw string) (string, string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", errors.New("referencia de asset vacía")
	}
	if strings.ContainsAny(raw, "\\\x00") || strings.ContainsAny(raw, "\r\n") {
		return "", "", errors.New("referencia de asset con caracteres prohibidos")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", "", fmt.Errorf("URL inválida: %w", err)
	}
	var base *url.URL
	if host != "" {
		base, err = url.Parse(strings.TrimRight(host, "/"))
		if err != nil {
			return "", "", err
		}
	}
	if u.IsAbs() {
		if u.Scheme != "http" && u.Scheme != "https" {
			return "", "", fmt.Errorf("esquema no permitido: %q", u.Scheme)
		}
		if u.Host == "" || u.User != nil {
			return "", "", errors.New("URL absoluta inválida")
		}
		if base != nil && !strings.EqualFold(u.Host, base.Host) {
			return "", "", fmt.Errorf("host %q distinto de assets_host %q", u.Host, base.Host)
		}
		if base != nil && base.Scheme == "https" && u.Scheme != "https" {
			return "", "", errors.New("URL de asset debe usar https")
		}
	} else {
		if u.Host != "" || u.Scheme != "" {
			return "", "", errors.New("URL relativa inválida")
		}
	}
	relRaw := strings.TrimPrefix(u.Path, "/")
	if relRaw == "" {
		return "", "", errors.New("ruta de asset vacía")
	}
	rel, err := cleanAssetRel(relRaw)
	if err != nil {
		return "", "", err
	}
	reqURL := ""
	if u.IsAbs() {
		cp := *u
		cp.Fragment = ""
		reqURL = cp.String()
	} else if base != nil {
		cp := *u
		cp.Scheme = ""
		cp.Host = ""
		cp.Fragment = ""
		cp.Path = "/" + rel
		if u.RawQuery != "" {
			cp.RawQuery = u.RawQuery
		}
		reqURL = base.String() + cp.String()
	}
	return reqURL, rel, nil
}

func cleanAssetRel(rel string) (string, error) {
	if rel == "" || strings.HasPrefix(rel, "/") {
		return "", errors.New("ruta relativa inválida")
	}
	segs := strings.Split(rel, "/")
	for _, seg := range segs {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("ruta con segmento prohibido: %q", rel)
		}
		for i := 0; i < len(seg); i++ {
			b := seg[i]
			if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') ||
				(b >= '0' && b <= '9') || b == '_' || b == '.' || b == '-' {
				continue
			}
			return "", fmt.Errorf("ruta con carácter prohibido: %q", rel)
		}
	}
	return strings.Join(segs, "/"), nil
}

// ensureAssetExt limita las rutas que pueden escribirse en la caché de assets
// a extensiones de imagen conocidas.
func ensureAssetExt(rel string) error {
	ext := strings.ToLower(filepath.Ext(rel))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".avif", ".svg":
		return nil
	default:
		return fmt.Errorf("extensión de asset no permitida: %q", ext)
	}
}

func secureJoin(root, rel string) (string, error) {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	target := filepath.Join(rootAbs, filepath.FromSlash(rel))
	if target != rootAbs && !strings.HasPrefix(target, rootAbs+string(filepath.Separator)) {
		return "", fmt.Errorf("assetcache: ruta fuera de Root: %q", rel)
	}
	return target, nil
}

func lookupBase(baseDir, rel string) (string, bool) {
	direct, err := secureJoin(baseDir, rel)
	if err == nil {
		if fi, err := os.Stat(direct); err == nil && fi.Mode().IsRegular() {
			return direct, true
		}
	}
	// Compatibilidad con assets empaquetados con hash de Vite:
	// assets/role_1501_1001_body_1-hAgyAGyx.png para
	// character/role_1501_1001_body_1.png.
	name := filepath.Base(rel)
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for _, dir := range []string{filepath.Join(baseDir, "assets"), baseDir} {
		candidates := baseCandidates(dir, stem, ext)
		if len(candidates) == 0 {
			continue
		}
		for _, p := range candidates {
			if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
				return p, true
			}
		}
	}
	return "", false
}

// baseIndexCache memoriza los nombres por directorio del BYO-EXE para no hacer
// ReadDir en cada resolución de asset (son miles por composición).
var baseIndexCache sync.Map // dir -> map[stemExt][]string

// InvalidateBaseIndex descarta el índice de archivos del BYO-EXE; se llama tras
// extraer assets nuevos para que las rutas recién escritas se vean.
func InvalidateBaseIndex() {
	baseIndexCache.Range(func(k, _ any) bool {
		baseIndexCache.Delete(k)
		return true
	})
}

// baseCandidates devuelve los archivos <stem>-<hash><ext> del directorio, usando
// un índice en memoria construido una sola vez por proceso.
func baseCandidates(dir, stem, ext string) []string {
	key := dir
	if v, ok := baseIndexCache.Load(key); ok {
		return v.(map[string][]string)[strings.ToLower(stem+ext)]
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	index := make(map[string][]string, len(entries))
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		n := ent.Name()
		e := filepath.Ext(n)
		if e == "" {
			continue
		}
		s := strings.TrimSuffix(n, e)
		if i := strings.LastIndex(s, "-"); i > 0 {
			s = s[:i]
		}
		k := strings.ToLower(s + e)
		index[k] = append(index[k], filepath.Join(dir, n))
	}
	baseIndexCache.Store(key, index)
	return index[strings.ToLower(stem+ext)]
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(name)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}
