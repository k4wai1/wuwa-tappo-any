package mobile

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"
	"time"

	"github.com/k4wai1/wuwa-tappo-any/internal/api"
	"github.com/k4wai1/wuwa-tappo-any/internal/pet"
)

func fillNRGBA(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func TestCompositeFrameChangesOnTapAndReturnsIdle(t *testing.T) {
	setupBridge(t)
	first, err := RenderComposite()
	if err != nil {
		t.Fatal(err)
	}
	if first.Width <= 0 || first.Height <= 0 || len(first.Pix) != int(first.Width*first.Height*4) {
		t.Fatalf("frame = %dx%d pix=%d", first.Width, first.Height, len(first.Pix))
	}
	if first.BodyAction != 1 || first.HeadAction != 1 || first.FrameKey == "" {
		t.Fatalf("frame idle = %+v", first)
	}
	if _, err := png.Decode(bytes.NewReader(first.Png)); err != nil {
		t.Fatalf("PNG compuesto inválido: %v", err)
	}

	mu.Lock()
	b.pet.TriggerTap(1)
	b.lastFrame = time.Now()
	mu.Unlock()
	tapped, err := RenderComposite()
	if err != nil {
		t.Fatal(err)
	}
	if tapped.BodyAction != 2 || tapped.FrameKey == first.FrameKey {
		t.Fatalf("tap no cambió frame/acción: %+v vs %+v", tapped, first)
	}
	if tapped.Revision <= first.Revision {
		t.Fatalf("revisión no avanzó: %d -> %d", first.Revision, tapped.Revision)
	}

	mu.Lock()
	b.lastFrame = time.Now().Add(-250 * time.Millisecond)
	mu.Unlock()
	idle, err := RenderComposite()
	if err != nil {
		t.Fatal(err)
	}
	if idle.BodyAction != 1 || idle.HeadAction != 1 || idle.FrameKey != first.FrameKey {
		t.Fatalf("no volvió a idle: %+v (quiero key %s)", idle, first.FrameKey)
	}
	if idle.Revision <= tapped.Revision {
		t.Fatalf("revisión de retorno no avanzó: %d", idle.Revision)
	}
}

func TestResolutionModeNativeHalf(t *testing.T) {
	setupBridge(t)
	native, err := RenderComposite()
	if err != nil {
		t.Fatal(err)
	}
	if GetResolutionMode() != "native" || native.ResolutionMode != "native" {
		t.Fatalf("modo inicial = %q/%q", GetResolutionMode(), native.ResolutionMode)
	}
	if err := SetResolutionMode("half"); err != nil {
		t.Fatal(err)
	}
	half, err := RenderComposite()
	if err != nil {
		t.Fatal(err)
	}
	wantW := int32(math.Round(float64(native.BaseWidth) * 0.5))
	wantH := int32(math.Round(float64(native.BaseHeight) * 0.5))
	if half.Width != wantW || half.Height != wantH || half.ResolutionMode != "half" {
		t.Fatalf("half = %dx%d modo=%s, quiero %dx%d", half.Width, half.Height, half.ResolutionMode, wantW, wantH)
	}
	if err := SetResolutionMode("quarter"); err == nil {
		t.Fatal("modo inválido debía fallar")
	}
	if err := SetResolutionMode("native"); err != nil {
		t.Fatal(err)
	}
	if got, err := RenderComposite(); err != nil || got.Width != native.BaseWidth {
		t.Fatalf("native restaurado = %+v, %v", got, err)
	}
}

func TestComposeZIndexMixedResolutionsMobile(t *testing.T) {
	body := fillNRGBA(120, 90, color.NRGBA{R: 255, A: 255})
	head := fillNRGBA(12, 12, color.NRGBA{G: 255, A: 255})
	acc := fillNRGBA(30, 30, color.NRGBA{B: 255, A: 255})
	img, err := pet.Compose(pet.ComposeSpec{
		BaseW: 120, BaseH: 90, Mode: pet.ResolutionNative,
		Layers: []pet.ComposeLayer{
			{Name: "accessory", Image: acc, Z: 3, OffsetX: 10},
			{Name: "head", Image: head, Z: 2},
			{Name: "body", Image: body, Z: 2},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() != 120 || img.Bounds().Dy() != 90 {
		t.Fatalf("tamaño = %v", img.Bounds())
	}
	if c := img.NRGBAAt(60, 45); c.B != 255 || c.R != 0 {
		t.Fatalf("accesorio debe estar encima: %+v", c)
	}
	if c := img.NRGBAAt(2, 45); c.G != 255 || c.R != 0 {
		t.Fatalf("cabeza debe estar sobre cuerpo fuera del accesorio: %+v", c)
	}
}

func TestJSONSerializations(t *testing.T) {
	items := []api.BagItem{
		{AssetID: 1, AssetName: "Locked", AssetType: "character_skin", Rarity: "epic", RoleID: "0", Quantity: 0},
		{AssetID: 2, AssetName: "Owned", AssetType: "character_skin", Rarity: "rare", RoleID: "3", Quantity: 2, IsCollect: 1},
	}
	views := filterItems(items, "character_skin", 2)
	if len(views) != 2 || views[0].Owned || !views[0].Locked || !views[0].Universal || !views[1].Owned || !views[1].Selected {
		t.Fatalf("views = %+v", views)
	}
	raw, err := json.Marshal(listItemsResponse{Items: views, SelectedCharacterID: "2"})
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Items) != 2 {
		t.Fatalf("items JSON = %v", decoded.Items)
	}
	first := decoded.Items[0]
	if first["owned"] != false || first["locked"] != true || first["universal"] != true || first["rarity"] != "epic" {
		t.Fatalf("item JSON = %v", first)
	}
	if _, ok := first["quantity"]; !ok {
		t.Fatalf("falta quantity: %v", first)
	}

	chests, err := json.Marshal(chestListResponse{
		Chests:           api.ChestStates(api.User{LeftTreasureChest: 1000, RightTreasureChest: 500}, 100, 1200),
		ServerTimeMs:     100,
		VisualCooldownMs: api.ChestVisualCooldownMs,
	})
	if err != nil {
		t.Fatal(err)
	}
	var cm map[string]any
	if err := json.Unmarshal(chests, &cm); err != nil {
		t.Fatal(err)
	}
	ch, _ := cm["chests"].([]any)
	if len(ch) != 2 {
		t.Fatalf("chests JSON = %v", cm)
	}
	c0, _ := ch[0].(map[string]any)
	if c0["place"] != "left" || c0["ready"] != false || c0["remaining_ms"] != float64(900) {
		t.Fatalf("chest 0 JSON = %v", c0)
	}

	syncRaw, err := SyncStatusJSON()
	if err != nil {
		t.Fatal(err)
	}
	var sm map[string]any
	if err := json.Unmarshal([]byte(syncRaw), &sm); err != nil {
		t.Fatal(err)
	}
	if _, ok := sm["ResolutionMode"]; !ok {
		t.Fatalf("sync JSON sin ResolutionMode: %v", sm)
	}
	if _, ok := sm["CooldownRemainingMs"]; !ok {
		t.Fatalf("sync JSON sin CooldownRemainingMs: %v", sm)
	}
}

func TestListRequiresSessionWithoutNetwork(t *testing.T) {
	setupBridge(t)
	if _, err := ListCharacters(); err == nil {
		t.Fatal("ListCharacters sin sesión debía fallar")
	}
	if _, err := ListAccessories(); err == nil {
		t.Fatal("ListAccessories sin sesión debía fallar")
	}
	if _, err := ListChests(); err == nil {
		t.Fatal("ListChests sin sesión debía fallar")
	}
	if _, err := OpenChest("left"); err == nil {
		t.Fatal("OpenChest sin sesión debía fallar")
	}
}

func TestRenderCompositeIfNewOmitsBitmapOnSameRevision(t *testing.T) {
	setupBridge(t)
	mu.Lock()
	b.lastFrame = time.Now().Add(-5 * time.Second)
	mu.Unlock()
	first, err := RenderCompositeIfNew(-1)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Png) == 0 || len(first.Pix) == 0 {
		t.Fatal("primera llamada debe traer bitmap")
	}
	if first.HeadAction != 2 || !first.Animating || first.NextBlinkMs <= 0 {
		t.Fatalf("a 5s debe reportar parpadeo animado: %+v", first)
	}
	same, err := RenderCompositeIfNew(first.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if same.Revision != first.Revision || len(same.Png) != 0 || len(same.Pix) != 0 {
		t.Fatalf("misma revisión no debe copiar bitmap: rev=%d/%d png=%d pix=%d", first.Revision, same.Revision, len(same.Png), len(same.Pix))
	}
	mu.Lock()
	b.pet.TriggerTap(1)
	b.lastFrame = time.Now()
	mu.Unlock()
	changed, err := RenderCompositeIfNew(same.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if changed.Revision <= same.Revision || len(changed.Png) == 0 || len(changed.Pix) == 0 {
		t.Fatalf("tap debe subir revisión y traer bitmap: rev=%d/%d png=%d", same.Revision, changed.Revision, len(changed.Png))
	}
	if _, err := RenderCompositePNG(); err != nil {
		t.Fatal(err)
	}
}

func TestIdleBlinkCycleAcross5sAnd250ms(t *testing.T) {
	setupBridge(t)
	mu.Lock()
	b.lastFrame = time.Now().Add(-5 * time.Second)
	mu.Unlock()
	blink, err := RenderCompositeIfNew(-1)
	if err != nil {
		t.Fatal(err)
	}
	if blink.HeadAction != 2 || blink.BodyAction != 1 {
		t.Fatalf("5s idle = head%d body%d, quiero head2 body1", blink.HeadAction, blink.BodyAction)
	}
	mu.Lock()
	b.lastFrame = time.Now().Add(-250 * time.Millisecond)
	mu.Unlock()
	after, err := RenderCompositeIfNew(blink.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if after.HeadAction != 1 || after.Animating {
		t.Fatalf("tras 250ms debe volver head1 idle: %+v", after)
	}
	if after.NextBlinkMs <= 0 || after.NextBlinkMs > 5000 {
		t.Fatalf("NextBlinkMs tras parpadeo = %d", after.NextBlinkMs)
	}
}
