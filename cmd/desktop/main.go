//go:build linux

// cmd/desktop es el overlay nativo Wayland de Wuwa Tappo para Linux
// (mangowc/Sway/X11 vía Wayland): Go puro, CGO_ENABLED=0, sin GTK/SDL.
// Renderiza el pet y el badge en una capa zwlr_layer_shell_v1 con wl_shm,
// detecta actividad por evdev y sincroniza el total absoluto por Socket.IO.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/draw"
	_ "image/png"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/k4wai1/wuwa-tappo-any/internal/assetcache"
	"github.com/k4wai1/wuwa-tappo-any/internal/config"
	"github.com/k4wai1/wuwa-tappo-any/internal/core"
	"github.com/k4wai1/wuwa-tappo-any/internal/input"
	"github.com/k4wai1/wuwa-tappo-any/internal/pet"
	"github.com/k4wai1/wuwa-tappo-any/internal/session"
	"github.com/k4wai1/wuwa-tappo-any/internal/wayland"
)

const (
	btnLeft   = 0x110 // BTN_LEFT
	btnRight  = 0x111 // BTN_RIGHT
	scaleStep = 0.05
	axisUnit  = 8.0
	uiTickMs  = 150 * time.Millisecond
	saveDelay = 350 * time.Millisecond
	dupWindow = 120 * time.Millisecond
)

// drySyncer simula ACKs locales en -dry-run sin tocar la red ni la sesión.
type drySyncer struct {
	mu  sync.Mutex
	got []int64
}

func (d *drySyncer) Report(_ context.Context, num int64) (int, error) {
	d.mu.Lock()
	d.got = append(d.got, num)
	d.mu.Unlock()
	return core.SuccessCode, nil
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "wuwa-tappo-desktop:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("wuwa-tappo-desktop", flag.ContinueOnError)
	dryRun := fs.Bool("dry-run", true, "no conectar ni sincronizar con el servidor (por defecto)")
	live := fs.Bool("live", false, "usar sesión guardada, Socket.IO real y assets del CDN")
	scale := fs.Float64("scale", 0, "ScaleFactor de toda la UI (0.25–2.0); 0 usa config")
	layerName := fs.String("layer", "top", "capa Wayland: top u overlay (también bottom/background)")
	anchorName := fs.String("anchor", "", "anclaje: bottom-right, bottom-left, top-right o top-left")
	noEvdev := fs.Bool("no-evdev", false, "desactivar la detección de actividad por /dev/input")
	noInput := fs.Bool("no-input", false, "sin overlay: solo bucle de sync y prueba de vida")
	debugMem := fs.Bool("debug-mem", false, "imprimir RSS puntual desde /proc/self/status")
	cacheDir := fs.String("cache-dir", "", "directorio de caché de assets (por defecto XDG)")
	assetsDir := fs.String("assets-dir", "", "directorio base extraído del BYO-EXE")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("no acepta argumentos posicionales")
	}
	if *live && *dryRun && flagPassed(fs, "dry-run") {
		return errors.New("-dry-run y -live son excluyentes")
	}
	if *live {
		*dryRun = false
	}
	if flagPassed(fs, "dry-run") && *dryRun {
		*live = false
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if *scale != 0 {
		if *scale < config.MinScaleFactor || *scale > config.MaxScaleFactor {
			return fmt.Errorf("-scale %.2f fuera de rango [%.2f, %.2f]", *scale, config.MinScaleFactor, config.MaxScaleFactor)
		}
		cfg.ScaleFactor = *scale
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	layer, err := wayland.ParseLayer(*layerName)
	if err != nil {
		return err
	}
	anchorText := cfg.EffectiveAnchor()
	if *anchorName != "" {
		if !config.ValidAnchor(*anchorName) {
			return fmt.Errorf("anchor %q no soportado", *anchorName)
		}
		anchorText = *anchorName
	}
	anchor, err := wayland.ParseAnchor(anchorText)
	if err != nil {
		return err
	}
	if *assetsDir != "" {
		cfg.AssetsDir = *assetsDir
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Sesión y sincronización.
	var (
		liveSess    *session.Live
		syncer      core.Syncer
		serverTotal int64
	)
	if *live {
		setupCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		liveSess, err = session.PrepareLive(setupCtx, cfg)
		cancel()
		if err != nil {
			return err
		}
		defer liveSess.Socket.Close()
		syncer = liveSess.Socket
		serverTotal = liveSess.ServerTotal
	} else {
		syncer = &drySyncer{}
	}

	eng := core.NewEngine(syncer, core.DefaultOptions())
	if err := eng.SetServerTotal(serverTotal); err != nil {
		return err
	}
	if err := eng.Start(); err != nil {
		return err
	}
	engineCtx, engineCancel := context.WithCancel(context.Background())
	engineDone := make(chan error, 1)
	go func() { engineDone <- eng.Run(engineCtx) }()
	defer func() {
		engineCancel()
		select {
		case <-engineDone:
		case <-time.After(7 * time.Second):
		}
	}()

	// Sprite del pet: primero PNG real ya cacheado en disco (sin red); si no
	// hay assets locales, en -live se descarga bajo demanda y si no se usa el
	// procedural.
	sprite := proceduralSprite()
	spriteSource := "procedural"
	if img, src, lerr := loadLocalSprite(cfg, *cacheDir); lerr == nil {
		sprite, spriteSource = img, src
	} else if liveSess != nil {
		loadCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		if img, src, rerr := loadSprite(loadCtx, cfg, liveSess, *cacheDir); rerr != nil {
			fmt.Fprintln(os.Stderr, "aviso: no se pudo cargar el sprite remoto, usando procedural:", rerr)
		} else {
			sprite, spriteSource = img, src
		}
		cancel()
	} else {
		fmt.Fprintln(os.Stderr, "aviso: sin sprite local en caché/BYO-EXE, usando procedural:", lerr)
	}

	// Actividad evdev (solo flancos de presión; nunca teclas/códigos).
	evdevCh := make(chan int, 32)
	evdevErr := make(chan error, 1)
	inputCtx, inputCancel := context.WithCancel(ctx)
	defer inputCancel()
	if !*noEvdev {
		watcher := &input.Watcher{
			OnTaps: func(n int) {
				select {
				case evdevCh <- n:
				default:
				}
			},
		}
		go func() {
			if werr := watcher.Run(inputCtx); werr != nil && !errors.Is(werr, context.Canceled) {
				select {
				case evdevErr <- werr:
				default:
				}
			}
		}()
	}

	a := &app{
		cfg:         cfg,
		sf:          cfg.ScaleFactor,
		layer:       layer,
		anchor:      anchor,
		sprite:      sprite,
		baseW:       sprite.Bounds().Dx(),
		baseH:       sprite.Bounds().Dy(),
		pet:         pet.New(pet.Config{ScaleFactor: cfg.ScaleFactor, Frames: 4}),
		eng:         eng,
		hideBadge:   cfg.HideBadge,
		lastFrame:   time.Now(),
		spriteLabel: spriteSource + " " + strconv.Itoa(sprite.Bounds().Dx()) + "x" + strconv.Itoa(sprite.Bounds().Dy()),
	}
	a.initMargins()
	if *debugMem {
		printMem("inicio")
		fmt.Fprintf(os.Stderr, "desktop: modo=%s scale=%.2f layer=%s anchor=%s sprite=%s\n",
			modeName(*live), a.sf, *layerName, anchorText, a.spriteLabel)
	}

	if *noInput {
		// Sin overlay: mantiene el motor de sync y la actividad evdev hasta señal.
		<-ctx.Done()
		a.saveIfDirty()
		if *debugMem {
			printMem("fin")
		}
		return nil
	}

	// Conexión y capa Wayland.
	wl, err := wayland.Connect()
	if err != nil {
		return err
	}
	a.wl = wl
	defer wl.Close()

	maxW, maxH, _, _, _, _ := a.layout()
	top, right, bottom, left := a.scaledMargins()
	initCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	confW, confH, err := wl.ConfigureOverlay(initCtx, wayland.OverlayConfig{
		Layer:        layer,
		Anchor:       anchor,
		Width:        int32(maxW),
		Height:       int32(maxH),
		MarginTop:    top,
		MarginRight:  right,
		MarginBottom: bottom,
		MarginLeft:   left,
		InputX:       0,
		InputY:       0,
		InputW:       int32(maxW),
		InputH:       int32(maxH),
		Namespace:    "wuwa-tappo-any",
	})
	cancel()
	if err != nil {
		return err
	}
	if confW > 0 && confH > 0 {
		maxW, maxH = int(confW), int(confH)
	}
	if err := wl.EnsureBuffers(maxW, maxH); err != nil {
		return err
	}
	if *debugMem {
		fmt.Fprintf(os.Stderr, "desktop: surface=%dx%d\n", maxW, maxH)
	}
	a.bufW, a.bufH = maxW, maxH
	a.dirty = true

	err = a.loop(ctx, evdevCh, evdevErr, *debugMem)
	a.saveIfDirty()
	if *debugMem {
		printMem("fin")
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

func modeName(live bool) string {
	if live {
		return "live"
	}
	return "dry-run"
}

func flagPassed(fs *flag.FlagSet, name string) bool {
	found := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}

// app reúne el estado de UI; todo se usa desde el bucle de eventos salvo los
// canales de entrada.
type app struct {
	cfg         config.Config
	sf          float64
	layer       wayland.Layer
	anchor      wayland.Anchor
	sprite      *image.NRGBA
	baseW       int
	baseH       int
	spriteLabel string
	pet         *pet.Pet
	eng         *core.Engine
	wl          *wayland.Client

	bufW, bufH int
	hideBadge  bool
	dirty      bool
	waitBuf    bool

	pressing  bool
	dragging  bool
	pressX    float64
	pressY    float64
	lastX     float64
	lastY     float64
	lastDragX float64
	lastDragY float64
	axisAccum float64

	lastFrame      time.Time
	lastPointerTap time.Time
	lastEvdev      time.Time

	cfgDirty  bool
	saveTimer *time.Timer
	saveC     <-chan time.Time
	uiTimer   *time.Timer
	uiC       <-chan time.Time
	uiLast    string

	evdevWarned bool
}

func (a *app) initMargins() {
	if a.cfg.Positioned {
		return
	}
	if a.cfg.MarginTop == 0 && a.cfg.MarginRight == 0 && a.cfg.MarginBottom == 0 && a.cfg.MarginLeft == 0 {
		if a.anchor&wayland.AnchorTop != 0 {
			a.cfg.MarginTop = 24
		}
		if a.anchor&wayland.AnchorBottom != 0 {
			a.cfg.MarginBottom = 24
		}
		if a.anchor&wayland.AnchorLeft != 0 {
			a.cfg.MarginLeft = 24
		}
		if a.anchor&wayland.AnchorRight != 0 {
			a.cfg.MarginRight = 24
		}
	}
}

// layout devuelve W,H y el rectángulo del pet dentro de la superficie.
func (a *app) layout() (W, H, petX, petY, petW, petH int) {
	petW, petH = pet.ScaledSize(a.baseW, a.baseH, a.sf)
	if a.hideBadge {
		return petW, petH, 0, 0, petW, petH
	}
	bh := badgeHeightPx(a.sf)
	bw := badgeMaxWidthPx(a.sf, 10)
	W = petW
	if bw > W {
		W = bw
	}
	H = bh + petH
	petX = (W - petW) / 2
	petY = bh
	return
}

func (a *app) scaledMargins() (top, right, bottom, left int32) {
	sc := func(m int) int32 { return int32(math.Round(float64(m) * a.sf)) }
	return sc(a.cfg.MarginTop), sc(a.cfg.MarginRight), sc(a.cfg.MarginBottom), sc(a.cfg.MarginLeft)
}

func (a *app) markCfgDirty() {
	a.cfgDirty = true
	if a.saveTimer != nil {
		if !a.saveTimer.Stop() {
			select {
			case <-a.saveTimer.C:
			default:
			}
		}
	} else {
		a.saveTimer = time.NewTimer(saveDelay)
	}
	a.saveTimer.Reset(saveDelay)
	a.saveC = a.saveTimer.C
}

func (a *app) stopSaveTimer() {
	if a.saveTimer != nil {
		if !a.saveTimer.Stop() {
			select {
			case <-a.saveTimer.C:
			default:
			}
		}
		a.saveTimer = nil
		a.saveC = nil
	}
}

func (a *app) saveConfig() error {
	a.stopSaveTimer()
	if !a.cfgDirty {
		return nil
	}
	a.cfgDirty = false
	if err := config.Save(a.cfg); err != nil {
		return err
	}
	return nil
}

func (a *app) saveIfDirty() {
	if a.cfgDirty {
		if err := a.saveConfig(); err != nil {
			fmt.Fprintln(os.Stderr, "aviso: no se pudo guardar config:", err)
		}
	}
}

func (a *app) scheduleUITick() {
	stats := a.eng.Stats()
	if stats.Pending == 0 {
		a.stopUITimer()
		return
	}
	if a.uiTimer == nil {
		a.uiTimer = time.NewTimer(uiTickMs)
	} else {
		if !a.uiTimer.Stop() {
			select {
			case <-a.uiTimer.C:
			default:
			}
		}
		a.uiTimer.Reset(uiTickMs)
	}
	a.uiC = a.uiTimer.C
}

func (a *app) stopUITimer() {
	if a.uiTimer != nil {
		if !a.uiTimer.Stop() {
			select {
			case <-a.uiTimer.C:
			default:
			}
		}
		a.uiTimer = nil
		a.uiC = nil
	}
}

func (a *app) loop(ctx context.Context, evdevCh <-chan int, evdevErr <-chan error, debugMem bool) error {
	defer a.stopSaveTimer()
	defer a.stopUITimer()
	defer a.saveIfDirty()
	for {
		if a.dirty {
			if err := a.render(); err != nil {
				return err
			}
			a.scheduleUITick()
		}
		select {
		case <-ctx.Done():
			return nil
		case <-a.wl.Done():
			if err := a.wl.Err(); err != nil {
				return err
			}
			return errors.New("wayland: conexión cerrada")
		case ev := <-a.wl.Events():
			if err := a.handleWaylandEvent(ctx, ev); err != nil {
				return err
			}
		case n := <-evdevCh:
			a.handleEvdevTaps(n)
		case err := <-evdevErr:
			if err != nil && !a.evdevWarned {
				a.evdevWarned = true
				fmt.Fprintln(os.Stderr, "aviso: actividad evdev desactivada:", err)
			}
		case <-a.saveC:
			if err := a.saveConfig(); err != nil {
				fmt.Fprintln(os.Stderr, "aviso: no se pudo guardar config:", err)
			}
		case <-a.uiC:
			a.handleUITick()
		}
	}
}

func (a *app) handleUITick() {
	a.uiTimer = nil
	a.uiC = nil
	stats := a.eng.Stats()
	key := stats.LocalTotal
	status := statusSynced
	if stats.LastError != "" {
		status = statusError
	} else if stats.Pending > 0 {
		status = statusPending
	}
	cur := fmt.Sprintf("%d|%d", key, status)
	if cur != a.uiLast {
		a.dirty = true
	}
	if stats.Pending > 0 {
		a.uiTimer = time.NewTimer(uiTickMs)
		a.uiC = a.uiTimer.C
	}
}

func (a *app) render() error {
	W, H := a.bufW, a.bufH
	if W <= 0 || H <= 0 {
		a.dirty = false
		return nil
	}
	buf, ok := a.wl.AcquireBuffer()
	if !ok {
		a.dirty = false
		a.waitBuf = true
		return nil
	}
	a.waitBuf = false
	cv := newCanvas(buf.Bytes(), W, H, buf.Stride(), a.sf)
	cv.clear()

	petW, petH := pet.ScaledSize(a.baseW, a.baseH, a.sf)
	petX := (W - petW) / 2
	petY := 0
	if !a.hideBadge {
		petY = badgeHeightPx(a.sf)
	}
	st := a.pet.State()
	offX, offY := pet.ScaleOffset(st.OffsetX, st.OffsetY, a.sf)
	cv.drawSprite(a.sprite, petX, petY, petW, petH, st.ScaleX, st.ScaleY, offX, offY, st.Rotation)

	stats := a.eng.Stats()
	status := statusSynced
	if stats.LastError != "" {
		status = statusError
	} else if stats.Pending > 0 {
		status = statusPending
	}
	cv.drawBadge(stats.LocalTotal, status, a.hideBadge)
	a.uiLast = fmt.Sprintf("%d|%d", stats.LocalTotal, status)

	if st.Active {
		a.lastFrame = time.Now()
	}
	if err := a.wl.CommitBuffer(buf, st.Active); err != nil {
		return err
	}
	a.dirty = false
	return nil
}

func (a *app) handleWaylandEvent(ctx context.Context, ev wayland.Event) error {
	switch ev.Type {
	case wayland.EventFrame:
		now := time.Now()
		dt := now.Sub(a.lastFrame)
		if dt < 0 {
			dt = 0
		}
		a.lastFrame = now
		a.pet.Step(dt)
		a.dirty = true
	case wayland.EventBufferRelease:
		if a.waitBuf {
			a.waitBuf = false
			a.dirty = true
		}
	case wayland.EventConfigure:
		if err := a.wl.AckConfigure(ev.Serial); err != nil {
			return err
		}
		if ev.Width > 0 && ev.Height > 0 && (int(ev.Width) != a.bufW || int(ev.Height) != a.bufH) {
			a.bufW, a.bufH = int(ev.Width), int(ev.Height)
			if err := a.wl.EnsureBuffers(a.bufW, a.bufH); err != nil {
				return err
			}
			a.dirty = true
		}
	case wayland.EventLayerClosed:
		return errors.New("wayland: layer surface cerrada por el compositor")
	case wayland.EventError:
		return errors.New(ev.Message)
	case wayland.EventPointerEnter, wayland.EventPointerMotion:
		a.lastX, a.lastY = ev.X, ev.Y
		if ev.Type == wayland.EventPointerMotion && a.pressing {
			a.handleDrag(ev.X, ev.Y)
		}
	case wayland.EventPointerLeave:
		if !a.pressing {
			a.axisAccum = 0
		}
	case wayland.EventPointerButton:
		if err := a.handleButton(ctx, ev); err != nil {
			return err
		}
	case wayland.EventPointerAxis:
		if err := a.handleAxis(ctx, ev.Value); err != nil {
			return err
		}
	}
	return nil
}

func (a *app) handleDrag(x, y float64) {
	if !a.dragging {
		thr := 4 * a.sf
		if thr < 2 {
			thr = 2
		}
		if math.Hypot(x-a.pressX, y-a.pressY) < thr {
			return
		}
		a.dragging = true
		a.lastDragX, a.lastDragY = a.pressX, a.pressY
	}
	dxLog := (x - a.lastDragX) / a.sf
	dyLog := (y - a.lastDragY) / a.sf
	a.lastDragX, a.lastDragY = x, y
	if a.anchor&wayland.AnchorRight != 0 {
		a.cfg.MarginRight = clampInt(a.cfg.MarginRight-int(math.Round(dxLog)), 0, 1<<20)
	} else if a.anchor&wayland.AnchorLeft != 0 {
		a.cfg.MarginLeft = clampInt(a.cfg.MarginLeft+int(math.Round(dxLog)), 0, 1<<20)
	}
	if a.anchor&wayland.AnchorBottom != 0 {
		a.cfg.MarginBottom = clampInt(a.cfg.MarginBottom-int(math.Round(dyLog)), 0, 1<<20)
	} else if a.anchor&wayland.AnchorTop != 0 {
		a.cfg.MarginTop = clampInt(a.cfg.MarginTop+int(math.Round(dyLog)), 0, 1<<20)
	}
	top, right, bottom, left := a.scaledMargins()
	if err := a.wl.SetMargins(top, right, bottom, left); err != nil {
		fmt.Fprintln(os.Stderr, "aviso: no se pudo mover la capa:", err)
	}
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func (a *app) handleButton(ctx context.Context, ev wayland.Event) error {
	if ev.State == 1 {
		switch ev.Button {
		case btnLeft:
			a.pressing = true
			a.dragging = false
			a.pressX, a.pressY = a.lastX, a.lastY
			a.lastDragX, a.lastDragY = a.lastX, a.lastY
			a.axisAccum = 0
		case btnRight:
			a.hideBadge = !a.hideBadge
			a.cfg.HideBadge = a.hideBadge
			if err := a.resize(ctx); err != nil {
				return err
			}
			a.markCfgDirty()
			a.dirty = true
		}
		return nil
	}
	if ev.State == 0 && ev.Button == btnLeft && a.pressing {
		a.pressing = false
		if a.dragging {
			a.dragging = false
			a.cfg.Positioned = true
			a.markCfgDirty()
			return nil
		}
		a.handlePointerTap()
	}
	return nil
}

func (a *app) handlePointerTap() {
	now := time.Now()
	if now.Sub(a.lastPointerTap) < dupWindow {
		return
	}
	a.lastPointerTap = now
	if now.Sub(a.lastEvdev) >= dupWindow {
		if err := a.eng.AddTap(); err != nil {
			fmt.Fprintln(os.Stderr, "aviso: tap no contabilizado:", err)
		}
	}
	a.pet.TriggerTap(0)
	a.dirty = true
}

func (a *app) handleEvdevTaps(n int) {
	if n <= 0 {
		return
	}
	now := time.Now()
	a.lastEvdev = now
	if now.Sub(a.lastPointerTap) < dupWindow {
		return
	}
	if err := a.eng.AddLocalTaps(int64(n)); err != nil {
		fmt.Fprintln(os.Stderr, "aviso: actividad no contabilizada:", err)
	}
	a.pet.TriggerTap(0)
	a.dirty = true
}

func (a *app) handleAxis(ctx context.Context, value float64) error {
	if math.IsNaN(value) || math.IsInf(value, 0) || value == 0 {
		return nil
	}
	a.axisAccum += value
	if math.Abs(a.axisAccum) < axisUnit {
		return nil
	}
	steps := int(a.axisAccum / axisUnit)
	a.axisAccum -= float64(steps) * axisUnit
	// Rueda hacia arriba (valor negativo) acerca: +ScaleFactor.
	next := math.Round((a.sf-float64(steps)*scaleStep)*100) / 100
	next = pet.ClampScaleFactor(next)
	if next == a.sf {
		return nil
	}
	a.sf = next
	a.cfg.ScaleFactor = next
	a.pet.SetScaleFactor(next)
	if err := a.resize(ctx); err != nil {
		return err
	}
	a.markCfgDirty()
	a.dirty = true
	return nil
}

func (a *app) resize(ctx context.Context) error {
	W, H, _, _, _, _ := a.layout()
	top, right, bottom, left := a.scaledMargins()
	if W != a.bufW || H != a.bufH {
		rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		err := a.wl.ResizeOverlay(rctx, int32(W), int32(H), a.anchor, top, right, bottom, left)
		cancel()
		if err != nil {
			return err
		}
		if err := a.wl.EnsureBuffers(W, H); err != nil {
			return err
		}
		a.bufW, a.bufH = W, H
		return nil
	}
	return a.wl.SetMargins(top, right, bottom, left)
}

// loadLocalSprite busca en el catálogo cacheado un character_skin con PNG ya
// descargado en la caché local o en el directorio BYO-EXE, sin abrir red.
func loadLocalSprite(cfg config.Config, cacheDir string) (*image.NRGBA, string, error) {
	base, err := cfg.AssetsDirPath()
	if err != nil {
		return nil, "", err
	}
	store, err := assetcache.New(assetcache.Config{Root: cacheDir, BaseDir: base})
	if err != nil {
		return nil, "", err
	}
	_, asset, _, ok := store.LocalCharacter()
	if !ok {
		return nil, "", errors.New("no hay character_skin en caché local ni en BYO-EXE")
	}
	return decodeSpriteAsset(asset)
}

// loadSprite sincroniza el catálogo y resuelve bajo demanda el PNG del
// personaje del usuario usando assetcache (caché → BYO-EXE → CDN oficial).
func loadSprite(ctx context.Context, cfg config.Config, live *session.Live, cacheDir string) (*image.NRGBA, string, error) {
	base, err := cfg.AssetsDirPath()
	if err != nil {
		return nil, "", err
	}
	store, err := assetcache.New(assetcache.Config{Root: cacheDir, BaseDir: base})
	if err != nil {
		return nil, "", err
	}
	status, err := store.SyncCatalog(ctx, live.Client)
	if err != nil {
		return nil, "", fmt.Errorf("catálogo de assets: %w", err)
	}
	id := firstAssetID(live.User.Character)
	if id == "" {
		return nil, "", errors.New("user/me no trae character_id")
	}
	entry, ok := store.Lookup(assetcache.KindCharacter, id)
	if !ok {
		return nil, "", fmt.Errorf("character_skin[%s] no está en el catálogo", id)
	}
	url := strings.TrimSpace(entry.Layer.URL)
	if url == "" {
		urls := assetcache.EntryURLs(entry)
		if len(urls) == 0 {
			return nil, "", fmt.Errorf("character_skin[%s] sin URL", id)
		}
		url = urls[0]
	}
	asset, err := store.Resolve(ctx, url)
	if err != nil {
		return nil, "", err
	}
	_ = status
	return decodeSpriteAsset(asset)
}

// decodeSpriteAsset decodifica el PNG resuelto y lo recorta a su caja opaca
// con un pequeño margen para la animación.
func decodeSpriteAsset(asset assetcache.Asset) (*image.NRGBA, string, error) {
	f, err := os.Open(asset.Path)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, "", fmt.Errorf("PNG %s: %w", asset.RelPath, err)
	}
	nrgba := toNRGBA(img)
	cropped := cropNRGBA(nrgba, maxInt(4, minInt(nrgba.Bounds().Dx(), nrgba.Bounds().Dy())/80))
	return cropped, fmt.Sprintf("%s %s", asset.Source, filepath.Base(asset.RelPath)), nil
}

func toNRGBA(src image.Image) *image.NRGBA {
	if n, ok := src.(*image.NRGBA); ok {
		return n
	}
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// firstAssetID extrae el primer id numérico/string de un RawMessage de user/me.
func firstAssetID(raw json.RawMessage) string {
	var v any
	if len(strings.TrimSpace(string(raw))) == 0 || json.Unmarshal(raw, &v) != nil {
		return ""
	}
	var walk func(any) string
	walk = func(x any) string {
		switch t := x.(type) {
		case float64:
			if t > 0 {
				return strconv.FormatInt(int64(t), 10)
			}
		case string:
			if s := strings.TrimSpace(t); s != "" {
				return s
			}
		case map[string]any:
			for _, k := range []string{"id", "character_id", "accessory_id", "emote_id"} {
				if val, ok := t[k]; ok {
					if id := walk(val); id != "" {
						return id
					}
				}
			}
		case []any:
			for _, item := range t {
				if id := walk(item); id != "" {
					return id
				}
			}
		}
		return ""
	}
	return walk(v)
}

// printMem imprime RSS/HWM puntuales desde /proc/self/status.
func printMem(label string) {
	data, err := os.ReadFile("/proc/self/status")
	if err != nil {
		fmt.Fprintf(os.Stderr, "mem[%s]: no se pudo leer /proc/self/status: %v\n", label, err)
		return
	}
	rss, hwm := "", ""
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			rss = strings.TrimSpace(strings.TrimPrefix(line, "VmRSS:"))
		} else if strings.HasPrefix(line, "VmHWM:") {
			hwm = strings.TrimSpace(strings.TrimPrefix(line, "VmHWM:"))
		}
	}
	fmt.Fprintf(os.Stderr, "mem[%s]: VmRSS=%s VmHWM=%s\n", label, rss, hwm)
}
