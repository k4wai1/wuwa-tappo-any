package mobile

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/k4wai1/wuwa-tappo-any/internal/assetcache"
	"github.com/k4wai1/wuwa-tappo-any/internal/config"
)

func setupBridge(t *testing.T) (string, string) {
	t.Helper()
	data := t.TempDir()
	cache := t.TempDir()
	t.Cleanup(func() {
		_ = StopLive()
	})
	if err := Init(data, cache); err != nil {
		t.Fatal(err)
	}
	return data, cache
}

func TestInitAndProceduralFrame(t *testing.T) {
	setupBridge(t)
	st := SyncStatus()
	if st.ScaleFactor != config.DefaultScale {
		t.Fatalf("scale = %.2f, quiero %.2f", st.ScaleFactor, config.DefaultScale)
	}
	if st.HasSession || st.LoggedIn {
		t.Fatalf("no debe haber sesión: %+v", st)
	}
	if st.SpriteSource != "procedural" {
		t.Fatalf("sprite source = %q, quiero procedural", st.SpriteSource)
	}
	if st.SurfaceWidth != 65 || st.SurfaceHeight != 54 {
		t.Fatalf("surface 0.5 = %dx%d, quiero 65x54", st.SurfaceWidth, st.SurfaceHeight)
	}

	frame, err := RenderPet()
	if err != nil {
		t.Fatal(err)
	}
	if frame.Width != 65 || frame.Height != 54 || len(frame.Pix) != 65*54*4 {
		t.Fatalf("frame = %dx%d len=%d", frame.Width, frame.Height, len(frame.Pix))
	}
	if frame.Active {
		t.Fatal("pet no debería estar activo en reposo")
	}
	nonZero := 0
	for i := 3; i < len(frame.Pix); i += 4 {
		if frame.Pix[i] != 0 {
			nonZero++
		}
	}
	if nonZero == 0 {
		t.Fatal("frame vacío")
	}

	if err := SetScaleFactor(2.0); err != nil {
		t.Fatal(err)
	}
	st = SyncStatus()
	if st.SurfaceWidth != 260 || st.SurfaceHeight != 214 {
		t.Fatalf("surface 2.0 = %dx%d, quiero 260x214", st.SurfaceWidth, st.SurfaceHeight)
	}
}

func TestLocalCachedSpriteWithoutNetwork(t *testing.T) {
	data := t.TempDir()
	cache := t.TempDir()
	t.Cleanup(func() { _ = StopLive() })

	root := filepath.Join(cache, "cache", config.AppDirName, "assets")
	if err := os.MkdirAll(filepath.Join(root, "character"), 0o755); err != nil {
		t.Fatal(err)
	}
	catalog := `{"character_skin":{"800":{"url":"character/test.png"}}}`
	if err := os.WriteFile(filepath.Join(root, "appearance_asset.json"), []byte(catalog), 0o644); err != nil {
		t.Fatal(err)
	}
	img := image.NewNRGBA(image.Rect(0, 0, 100, 100))
	for y := 30; y < 70; y++ {
		for x := 30; x < 70; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 120, G: 200, B: 180, A: 255})
		}
	}
	f, err := os.Create(filepath.Join(root, "character", "test.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	if err := Init(data, cache); err != nil {
		t.Fatal(err)
	}
	st := SyncStatus()
	if st.SpriteSource != "cache test.png" {
		t.Fatalf("sprite source = %q, quiero cache test.png", st.SpriteSource)
	}
	if st.SpriteWidth != 48 || st.SpriteHeight != 48 {
		t.Fatalf("sprite = %dx%d, quiero 48x48", st.SpriteWidth, st.SpriteHeight)
	}
	if st.SurfaceWidth != 65 || st.SurfaceHeight != 33 {
		t.Fatalf("surface = %dx%d, quiero 65x33", st.SurfaceWidth, st.SurfaceHeight)
	}
	frame, err := RenderPet()
	if err != nil {
		t.Fatal(err)
	}
	if frame.Width != 65 || frame.Height != 33 {
		t.Fatalf("frame = %dx%d, quiero 65x33", frame.Width, frame.Height)
	}
}

func TestOnTapsRequiresLive(t *testing.T) {
	setupBridge(t)
	if err := OnTaps(1); err == nil {
		t.Fatal("OnTaps sin live debía fallar")
	}
	if err := OnTaps(0); err == nil {
		t.Fatal("OnTaps(0) debía fallar")
	}
}

func TestBuildLoginURLAndStateValidation(t *testing.T) {
	setupBridge(t)
	raw, err := BuildLoginURL("es")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(u.Host, "login-wutheringwaves-wuwatapp") {
		t.Fatalf("host de login inesperado: %q", u.Host)
	}
	q := u.Query()
	if q.Get("state") == "" || q.Get("scheme") != "wuwa-buddy" || q.Get("lang") != "es" {
		t.Fatalf("query de login inesperada: %v", q)
	}
	err = CompleteWebLogin("wuwa-buddy://auth/callback?state=otro&access_token=x&cuid=1")
	if err == nil {
		t.Fatal("state incorrecto debía fallar")
	}
}

func TestSetScaleFactorPersistsAndClamps(t *testing.T) {
	setupBridge(t)
	if err := SetScaleFactor(1.0); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ScaleFactor != 1.0 {
		t.Fatalf("scale persistido = %.2f", cfg.ScaleFactor)
	}
	if err := SetScaleFactor(9.9); err != nil {
		t.Fatal(err)
	}
	cfg, err = config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ScaleFactor != config.MaxScaleFactor {
		t.Fatalf("scale clamp = %.2f, quiero %.2f", cfg.ScaleFactor, config.MaxScaleFactor)
	}
	if err := SetScaleFactor(math.NaN()); err == nil {
		t.Fatal("NaN debía fallar")
	}
}

func TestSetRenderPrefsPersistsAndValidates(t *testing.T) {
	setupBridge(t)
	if got := FrameDelayMs(); got != 33 {
		t.Fatalf("automático = %d ms, quiero 33 (30 FPS)", got)
	}
	if err := SetRenderPrefs(60, true); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxFPS != 60 || !cfg.GPURender {
		t.Fatalf("persistido = fps %d gpu %v", cfg.MaxFPS, cfg.GPURender)
	}
	if got := FrameDelayMs(); got != 16 {
		t.Fatalf("60 FPS = %d ms, quiero 16", got)
	}
	if err := SetRenderPrefs(45, false); err == nil {
		t.Fatal("45 FPS debe rechazarse")
	}
	if err := SetRenderPrefs(30, false); err != nil {
		t.Fatal(err)
	}
	if got := FrameDelayMs(); got != 33 {
		t.Fatalf("30 FPS = %d ms, quiero 33", got)
	}
}

func TestBadgeVisibilityPersists(t *testing.T) {
	setupBridge(t)
	if !BadgeVisible() {
		t.Fatal("el badge debe verse por defecto")
	}
	if err := SetBadgeVisible(false); err != nil {
		t.Fatal(err)
	}
	if BadgeVisible() {
		t.Fatal("tras ocultarlo no debe verse")
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.HideBadge {
		t.Fatalf("hide_badge no persistió: %+v", cfg)
	}
	// El overlay dibuja el badge según este valor real, no según lo esperado.
	frame, err := RenderComposite()
	if err != nil {
		t.Fatal(err)
	}
	if frame.Total < 0 {
		t.Fatalf("total del frame = %d", frame.Total)
	}
	if err := SetBadgeVisible(true); err != nil {
		t.Fatal(err)
	}
	if !BadgeVisible() {
		t.Fatal("tras mostrarlo debe verse")
	}
}

func TestExtractExeMissing(t *testing.T) {
	setupBridge(t)
	_, err := ExtractExe(filepath.Join(t.TempDir(), "no-existe.exe"), true)
	if err == nil {
		t.Fatal("ExtractExe con archivo inexistente debía fallar")
	}
}

func TestLogoutClearsSessionAndKeepsAssets(t *testing.T) {
	setupBridge(t)
	sess := config.Session{InfoToken: "test-token", CUID: "cuid-test"}
	if err := config.SaveSession(sess); err != nil {
		t.Fatal(err)
	}
	st := SyncStatus()
	if !st.HasSession {
		t.Fatalf("debe haber sesión tras guardarla: %+v", st)
	}
	dir, err := b.cfg.AssetsDirPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "keep.txt")
	if err := os.WriteFile(marker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Logout(); err != nil {
		t.Fatal(err)
	}
	st = SyncStatus()
	if st.HasSession || st.LoggedIn {
		t.Fatalf("tras Logout no debe haber sesión: %+v", st)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("los assets deben conservarse: %v", err)
	}
}

func TestLanguagePreferencePersists(t *testing.T) {
	setupBridge(t)
	if got := Language(); got != "system" {
		t.Fatalf("idioma por defecto = %q, quiero system", got)
	}
	if err := SetLanguage("es"); err != nil {
		t.Fatal(err)
	}
	if got := Language(); got != "es" {
		t.Fatalf("idioma = %q, quiero es", got)
	}
	if err := SetLanguage("system"); err != nil {
		t.Fatal(err)
	}
	if got := Language(); got != "system" {
		t.Fatalf("idioma = %q, quiero system", got)
	}
	if err := SetLanguage("fr"); err == nil {
		t.Fatal("fr no debe aceptarse")
	}
}

func TestThumbnailScalesCachedCharacter(t *testing.T) {
	data := t.TempDir()
	cache := t.TempDir()
	dir := filepath.Join(cache, "cache", config.AppDirName, "assets")
	if err := os.MkdirAll(filepath.Join(dir, "character"), 0o755); err != nil {
		t.Fatal(err)
	}
	img := image.NewNRGBA(image.Rect(0, 0, 120, 60))
	for i := range img.Pix {
		img.Pix[i] = 200
	}
	f, err := os.Create(filepath.Join(dir, "character", "thumb.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	f.Close()
	catalog := `{"character_skin":{"42":{"url":"character/thumb.png"}}}`
	if err := os.WriteFile(filepath.Join(dir, "appearance_asset.json"), []byte(catalog), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "catalog-meta.json"), []byte(`{"assets_host":"https://x.invalid"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Init(data, cache); err != nil {
		t.Fatal(err)
	}
	raw, err := Thumbnail(assetcache.KindCharacter, 42, 48)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) == 0 {
		t.Fatal("debe devolver un PNG de vista previa")
	}
	decoded, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Bounds().Dx() != 48 || decoded.Bounds().Dy() != 24 {
		t.Fatalf("thumb = %dx%d, quiero 48x24", decoded.Bounds().Dx(), decoded.Bounds().Dy())
	}
	empty, err := Thumbnail(assetcache.KindCharacter, 999, 48)
	if err != nil || len(empty) != 0 {
		t.Fatalf("ID inexistente: %d bytes, err=%v", len(empty), err)
	}
}

func TestResolveDictNameComposesCharacterAndSeries(t *testing.T) {
	d := &nameDict{
		Character: map[string]string{"1502": "Errante (Femenino)", "1107": "Carlotta"},
		Series:    map[string]string{"1001": "Clásico"},
		Accessory: map[string]string{"1001": "Bailarina Geliófila"},
	}
	cases := []struct{ kind, name, want string }{
		{"character_skin", "role_1502_1001.png", "Errante (Femenino)・Clásico"},
		{"character_skin", "role_1107_1001", "Carlotta・Clásico"},
		{"accessory", "accessory_1001.png", "Bailarina Geliófila"},
		{"character_skin", "9999", ""},
		{"emote", "emote_angry.png", ""},
	}
	for _, c := range cases {
		if got := resolveDictName(d, c.kind, c.name); got != c.want {
			t.Errorf("resolveDictName(%s, %s) = %q, quiero %q", c.kind, c.name, got, c.want)
		}
	}
}

func TestChestLevelNormalizesRarity(t *testing.T) {
	cases := map[string]int{
		"common": 1, "Common": 1, "uncommon": 2, "Uncommon": 2,
		"rare": 3, "Rare": 3, "epic": 4, "Epic": 4, "": 1, "otra": 1,
	}
	for rarity, want := range cases {
		if got := ChestLevel(rarity); got != want {
			t.Errorf("ChestLevel(%q) = %d, quiero %d", rarity, got, want)
		}
	}
}

func TestChestRewardLabelKeyTypesAndDuplicatePriority(t *testing.T) {
	cases := []struct {
		assetType string
		dup       bool
		want      string
	}{
		{"character_skin", false, "new_character"},
		{"character_skin_atlas", false, "new_character"},
		{" Character_Skin ", false, "new_character"},
		{"accessory", false, "new_accessory"},
		{"accessory_atlas", false, "new_accessory"},
		{"emote", false, "new_emote"},
		{"emote_atlas", false, "new_emote"},
		{"mystery_type", false, "new"},
		{"", false, "new"},
	}
	for _, tc := range cases {
		if got := ChestRewardLabelKey(tc.assetType, tc.dup); got != tc.want {
			t.Errorf("ChestRewardLabelKey(%q, %t) = %q, quiero %q", tc.assetType, tc.dup, got, tc.want)
		}
	}
	for _, assetType := range []string{
		"character_skin", "character_skin_atlas", "accessory",
		"accessory_atlas", "emote", "emote_atlas", "mystery_type", "",
	} {
		if got := ChestRewardLabelKey(assetType, true); got != "duplicate" {
			t.Errorf("duplicado %q = %q, quiero duplicate", assetType, got)
		}
	}
}

func TestComposeChestRewardUsesBaseMaskAndPrize(t *testing.T) {
	base := image.NewNRGBA(image.Rect(0, 0, 40, 40))
	for i := range base.Pix {
		base.Pix[i] = 255
	}
	mask := image.NewNRGBA(image.Rect(0, 0, 40, 40))
	for y := 0; y < 40; y++ {
		for x := 0; x < 40; x++ {
			// Máscara circular: solo el centro deja pasar el premio.
			if (x-20)*(x-20)+(y-20)*(y-20) <= 100 {
				mask.SetNRGBA(x, y, color.NRGBA{A: 255})
			}
		}
	}
	prize := image.NewNRGBA(image.Rect(0, 0, 40, 40))
	for y := 0; y < 40; y++ {
		for x := 0; x < 40; x++ {
			prize.SetNRGBA(x, y, color.NRGBA{R: 255, A: 255})
		}
	}
	with := ComposeChestReward(ComposeChestSpec{
		Size: 100, Level: 4, Base: base, Mask: mask, Prize: prize,
	})
	without := ComposeChestReward(ComposeChestSpec{Size: 100, Level: 4})
	if with.Bounds().Dx() != 100 || without.Bounds().Dx() != 100 {
		t.Fatalf("tamaño = %v / %v", with.Bounds(), without.Bounds())
	}
	// El premio (rojo) se ve en el centro recortado por la máscara.
	if c := with.NRGBAAt(50, 50); c.R != 255 {
		t.Fatalf("centro debe mostrar el premio: %+v", c)
	}
	// Sin base, el centro lleva el color dorado del nivel 4.
	if c := without.NRGBAAt(50, 50); c.A != 255 || c.R < 200 || c.B > 120 {
		t.Fatalf("centro sin base debe ser dorado: %+v", c)
	}
	// La esquina queda transparente.
	if c := with.NRGBAAt(0, 0); c.A != 0 {
		t.Fatalf("esquina con base debe ser transparente: %+v", c)
	}
	if c := without.NRGBAAt(0, 0); c.A != 0 {
		t.Fatalf("esquina sin base debe ser transparente: %+v", c)
	}
	// El premio no se sale de la máscara: en una esquina del rectángulo de la
	// base (fuera del círculo) no hay rojo del premio.
	if c := with.NRGBAAt(20, 20); c.R == 255 && c.G == 0 {
		t.Fatalf("el premio debe respetar la máscara: %+v", c)
	}
}

func TestSetScaleFactorPreviewDoesNotPersist(t *testing.T) {
	setupBridge(t)
	if err := SetScaleFactor(0.8); err != nil {
		t.Fatal(err)
	}
	if err := SetScaleFactorPreview(1.4); err != nil {
		t.Fatal(err)
	}
	if got := SyncStatus().ScaleFactor; got != 1.4 {
		t.Fatalf("vista previa en memoria = %.2f, quiero 1.40", got)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ScaleFactor != 0.8 {
		t.Fatalf("la vista previa no debe escribir en disco: persistido %.2f", cfg.ScaleFactor)
	}
	if err := SetScaleFactor(1.4); err != nil {
		t.Fatal(err)
	}
	cfg, err = config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ScaleFactor != 1.4 {
		t.Fatalf("al soltar debe persistir 1.40, hay %.2f", cfg.ScaleFactor)
	}
	if err := SetScaleFactorPreview(math.NaN()); err == nil {
		t.Fatal("NaN debe rechazarse")
	}
}
