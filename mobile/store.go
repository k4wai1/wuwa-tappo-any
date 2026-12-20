package mobile

import (
	"path/filepath"

	"github.com/k4wai1/wuwa-tappo-any/internal/assetcache"
	"github.com/k4wai1/wuwa-tappo-any/internal/config"
)

// assetsCacheRoot replica el Root XDG de assetcache bajo el cacheDir de la app
// (<cache>/cache/wuwa-tappo-any/assets), como en Linux/desktop.
func assetsCacheRoot(cacheDir string) (string, error) {
	if cacheDir == "" {
		return assetcache.DefaultRoot()
	}
	return filepath.Join(cacheDir, "cache", config.AppDirName, "assets"), nil
}
