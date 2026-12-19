package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	_ "image/png"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/k4wai1/wuwa-tappo-any/internal/api"
	"github.com/k4wai1/wuwa-tappo-any/internal/assetcache"
	"github.com/k4wai1/wuwa-tappo-any/internal/config"
	"github.com/k4wai1/wuwa-tappo-any/internal/extractor"
	"github.com/k4wai1/wuwa-tappo-any/internal/session"
)

// cmdAssetsCheck (alias cache-sync) sincroniza appearance_asset.json y
// descarga solo los PNG del estado actual del usuario (personaje, accesorio y
// emotes equipados). Es la prueba mínima del cliente de assets de solo lectura.
func cmdAssetsCheck(args []string) error {
	fs := flag.NewFlagSet("assets-check", flag.ContinueOnError)
	cacheDir := fs.String("cache-dir", "", "directorio de caché de assets (por defecto XDG)")
	baseDir := fs.String("assets-dir", "", "directorio base extraído del BYO-EXE (solo lectura)")
	checkUpdate := fs.Bool("check-update", false, "consultar latest-global.json (sin descargar instalador)")
	timeout := fs.Duration("timeout", 90*time.Second, "timeout total de la operación")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("assets-check: no acepta argumentos posicionales")
	}
	if *timeout <= 0 {
		return errors.New("assets-check: -timeout debe ser > 0")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	sess, ok, err := session.LoadOptional()
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("assets-check: no hay sesión guardada; ejecuta login primero")
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	client := api.NewClient(baseURL(cfg), sess.InfoToken)
	now := time.Now()
	renewed, newExpire, err := client.RenewTokenIfNeeded(ctx, sess.ExpireAtMs, now)
	if err != nil {
		return fmt.Errorf("renew-token: %w", err)
	}
	if renewed {
		sess.ExpireAtMs = newExpire
		sess.LastLoginTime = newExpire
		if err := config.SaveSession(sess); err != nil {
			return err
		}
	}
	user, err := client.Me(ctx)
	if err != nil {
		return fmt.Errorf("user/me: %w", err)
	}

	base := *baseDir
	if base == "" {
		base, err = cfg.AssetsDirPath()
		if err != nil {
			return err
		}
	}
	store, err := assetcache.New(assetcache.Config{Root: *cacheDir, BaseDir: base})
	if err != nil {
		return err
	}
	status, err := store.SyncCatalog(ctx, client)
	if err != nil {
		return err
	}
	catMode := "caché"
	if status.Downloaded {
		catMode = "descargado"
	} else if status.NotModified {
		catMode = "caché (HTTP 304)"
	}
	fmt.Printf("catálogo: host=%s assets_json_ts=%d %s bytes=%d\n",
		status.AssetsHost, status.AssetsJSONTs, catMode, status.CatalogBytes)
	fmt.Printf("mapas: character_skin=%d accessory=%d emote=%d character_skin_atlas=%d accessory_atlas=%d emote_atlas=%d\n",
		status.Counts[assetcache.KindCharacter], status.Counts[assetcache.KindAccessory], status.Counts[assetcache.KindEmote],
		status.Counts[assetcache.KindCharacterAtlas], status.Counts[assetcache.KindAccessoryAtlas], status.Counts[assetcache.KindEmoteAtlas])

	type target struct {
		kind string
		id   string
	}
	var targets []target
	for _, id := range extractAssetIDs(user.Character) {
		targets = append(targets, target{assetcache.KindCharacter, id})
	}
	for _, id := range extractAssetIDs(user.Accessory) {
		targets = append(targets, target{assetcache.KindAccessory, id})
	}
	for _, id := range extractAssetIDs(user.Emote) {
		targets = append(targets, target{assetcache.KindEmote, id})
	}

	var (
		assetsSeen  int
		checked     int
		remoteCount int
		remoteBytes int64
		totalBytes  int64
		cacheCount  int
		baseCount   int
	)
	seenURLs := make(map[string]bool)
	for _, t := range targets {
		entry, ok := store.Lookup(t.kind, t.id)
		if !ok {
			fmt.Printf("aviso: %s[%s] no está en appearance_asset.json\n", t.kind, t.id)
			continue
		}
		urls := assetcache.EntryURLs(entry)
		fmt.Printf("%s[%s]: %d PNG\n", t.kind, t.id, len(urls))
		for _, rawURL := range urls {
			if seenURLs[rawURL] {
				continue
			}
			seenURLs[rawURL] = true
			asset, err := store.Resolve(ctx, rawURL)
			if err != nil {
				return fmt.Errorf("assets-check: %s[%s]: %w", t.kind, t.id, err)
			}
			assetsSeen++
			w, h, err := verifyImageDimensions(asset.Path)
			if err != nil {
				return fmt.Errorf("assets-check: %s: %w", asset.RelPath, err)
			}
			checked++
			totalBytes += asset.Bytes
			switch asset.Source {
			case "remote":
				remoteCount++
				remoteBytes += asset.Bytes
			case "cache":
				cacheCount++
			case "base":
				baseCount++
			}
			fmt.Printf("  %-10s %8d B  %dx%d  %s\n", asset.Source, asset.Bytes, w, h, asset.RelPath)
		}
	}

	fmt.Printf("resumen: remotos descargados=%d (%d B), caché=%d, base BYO-EXE=%d, assets=%d (%d B), dimensiones OK=%d/%d\n",
		remoteCount, remoteBytes, cacheCount, baseCount, assetsSeen, totalBytes, checked, assetsSeen)

	if *checkUpdate {
		info, err := store.CheckLatestGlobal(ctx, status.AssetsHost, extractor.RecommendedVersion)
		if err != nil {
			return err
		}
		switch {
		case info.HasUpdate:
			fmt.Printf("actualización disponible: %s -> %s (%s); no se descarga el instalador\n",
				info.Current, info.Latest, info.PubDate)
		default:
			fmt.Printf("versión al día: %s (publicada %s)\n", info.Current, info.Latest)
		}
	}
	return nil
}

// extractAssetIDs extrae IDs de los RawMessage de user/me de forma tolerante:
// número, string, objeto con id/character_id/accessory_id/emote_id o lista.
func extractAssetIDs(raw json.RawMessage) []string {
	var v any
	if len(strings.TrimSpace(string(raw))) == 0 || json.Unmarshal(raw, &v) != nil {
		return nil
	}
	var out []string
	seen := make(map[string]bool)
	var walk func(any)
	walk = func(x any) {
		switch t := x.(type) {
		case float64:
			if t > 0 {
				id := strconv.FormatInt(int64(t), 10)
				if !seen[id] {
					seen[id] = true
					out = append(out, id)
				}
			}
		case string:
			id := strings.TrimSpace(t)
			if id != "" && !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		case map[string]any:
			for _, k := range []string{"id", "character_id", "accessory_id", "emote_id"} {
				if val, ok := t[k]; ok {
					walk(val)
					return
				}
			}
		case []any:
			for _, item := range t {
				walk(item)
			}
		}
	}
	walk(v)
	return out
}

// verifyImageDimensions decodifica solo la cabecera de la imagen y exige PNG
// válido con dimensiones positivas.
func verifyImageDimensions(path string) (int, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	cfg, format, err := image.DecodeConfig(f)
	if err != nil {
		return 0, 0, fmt.Errorf("imagen inválida: %w", err)
	}
	if format != "png" {
		return 0, 0, fmt.Errorf("formato %q, se esperaba png", format)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return 0, 0, fmt.Errorf("dimensiones inválidas %dx%d", cfg.Width, cfg.Height)
	}
	return cfg.Width, cfg.Height, nil
}
