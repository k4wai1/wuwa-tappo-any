// Comando cli es un cliente headless para probar configuración, login, estado
// del contador y validación BYO-EXE sin ventana gráfica. No toca UI.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/k4wai1/wuwa-tappo-any/internal/api"
	"github.com/k4wai1/wuwa-tappo-any/internal/config"
	"github.com/k4wai1/wuwa-tappo-any/internal/core"
	"github.com/k4wai1/wuwa-tappo-any/internal/extractor"
	"github.com/k4wai1/wuwa-tappo-any/internal/input"
	"github.com/k4wai1/wuwa-tappo-any/internal/session"
)

const (
	webLoginPendingFile = "web-login-pending.json"
	webLoginPendingTTL  = 15 * time.Minute
	schemeDesktopName   = "wuwa-tappo-any-login.desktop"
	schemeDesktopMarker = "# wuwa-tappo-any-handler=wuwa-buddy"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, `uso: wuwa-cli <comando> [flags]

Comandos:
  config       muestra/actualiza la configuración (ScaleFactor, rutas, API)
  login        login: -web (KrSDK + callback) o por UID (-player-id ... -send-code|-code)
  login-callback  completa el login web con una URL wuwa-buddy://auth/callback?...
  me           muestra el usuario autenticado (GET /api/frontend/user/me)
  status       muestra configuración, rutas y estado de sesión local
  tap-test     simula taps y sincroniza el total absoluto (por defecto dry-run)
  listen       escucha teclado/ratón por evdev y cuenta taps (dry-run o -live)
  verify-exe   valida SHA-256 y contenedor del instalador BYO-EXE
  extract-assets extrae los assets Brotli a -out o al directorio XDG (-skip-fonts omite woff2)
  assets-check   sincroniza appearance_asset.json y descarga los PNG del estado actual (token.json)
`)
}

func run(args []string) error {
	if len(args) == 0 {
		usage()
		return errors.New("falta comando")
	}
	switch args[0] {
	case "config":
		return cmdConfig(args[1:])
	case "login":
		return cmdLogin(args[1:])
	case "login-callback":
		return cmdLoginCallback(args[1:])
	case "me":
		return cmdMe(args[1:])
	case "status":
		return cmdStatus(args[1:])
	case "tap-test":
		return cmdTapTest(args[1:])
	case "listen":
		return cmdListen(args[1:])
	case "verify-exe":
		return cmdVerifyExe(args[1:])
	case "extract-assets":
		return cmdExtractAssets(args[1:])
	case "assets-check", "cache-sync":
		return cmdAssetsCheck(args[1:])
	case "-h", "--help", "help":
		usage()
		return nil
	default:
		usage()
		return fmt.Errorf("comando desconocido: %s", args[0])
	}
}

func baseURL(cfg config.Config) string {
	if cfg.APIBaseURL != "" {
		return cfg.APIBaseURL
	}
	return api.DefaultBaseURL
}

func cmdConfig(args []string) error {
	fs := flag.NewFlagSet("config", flag.ContinueOnError)
	setScale := fs.Float64("set-scale", 0, "guardar ScaleFactor (0.25–2.0)")
	setAPI := fs.String("api-base-url", "", "guardar URL base de la API")
	setData := fs.String("data-dir", "", "guardar directorio de datos")
	setAssets := fs.String("assets-dir", "", "guardar directorio de assets")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	changed := false
	if *setScale != 0 {
		if *setScale < config.MinScaleFactor || *setScale > config.MaxScaleFactor {
			return fmt.Errorf("scale fuera de rango [%.2f, %.2f]: %.2f",
				config.MinScaleFactor, config.MaxScaleFactor, *setScale)
		}
		cfg.ScaleFactor = *setScale
		changed = true
	}
	if *setAPI != "" {
		cfg.APIBaseURL = *setAPI
		changed = true
	}
	if *setData != "" {
		cfg.DataDir = *setData
		changed = true
	}
	if *setAssets != "" {
		cfg.AssetsDir = *setAssets
		changed = true
	}
	if changed {
		if err := config.Save(cfg); err != nil {
			return err
		}
	}
	return printConfig(cfg)
}

func printConfig(cfg config.Config) error {
	cfgPath, err := config.Path()
	if err != nil {
		return err
	}
	dataDir, err := cfg.DataDirPath()
	if err != nil {
		return err
	}
	assetsDir, err := cfg.AssetsDirPath()
	if err != nil {
		return err
	}
	fmt.Println("Configuración:")
	fmt.Printf("  archivo:                %s\n", cfgPath)
	fmt.Printf("  scale_factor:           %.2f\n", cfg.ScaleFactor)
	fmt.Printf("  batch_size:             %d\n", cfg.BatchSize)
	fmt.Printf("  flush_interval_seconds: %d\n", cfg.FlushIntervalSeconds)
	fmt.Printf("  api_base_url:           %s\n", baseURL(cfg))
	fmt.Printf("  data_dir:               %s\n", dataDir)
	fmt.Printf("  assets_dir:             %s\n", assetsDir)
	return nil
}

func cmdLogin(args []string) error {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	web := fs.Bool("web", false, "login web global (KrSDK + callback wuwa-buddy://)")
	lang := fs.String("lang", "", "idioma de la página de login web (por defecto es)")
	noOpen := fs.Bool("no-open", false, "no intentar abrir la URL de login con xdg-open")
	installScheme := fs.Bool("install-scheme", false, "registrar handler .desktop para wuwa-buddy:// y salir")
	uninstallScheme := fs.Bool("uninstall-scheme", false, "quitar el handler .desktop de wuwa-buddy:// y salir")
	playerID := fs.String("player-id", "", "UID o playerId de Kuro Games")
	code := fs.String("code", "", "código de verificación recibido")
	sendCode := fs.Bool("send-code", false, "solicitar código al UID y salir")
	apiBase := fs.String("api-base-url", "", "URL base alternativa de la API")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *installScheme {
		return installSchemeHandler()
	}
	if *uninstallScheme {
		return uninstallSchemeHandler()
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if *web {
		return cmdLoginWeb(cfg, *lang, *noOpen)
	}
	if *apiBase != "" {
		cfg.APIBaseURL = *apiBase
	}
	if *playerID == "" {
		return errors.New("login: falta -player-id (o usa -web para login web)")
	}
	base := baseURL(cfg)
	client := api.NewClient(base, "")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if *sendCode {
		if err := client.UIDSendCode(ctx, *playerID); err != nil {
			return err
		}
		fmt.Println("Código solicitado. Revisa el correo/SMS y ejecuta:")
		fmt.Printf("  wuwa-cli login -player-id %s -code <codigo>\n", *playerID)
		return nil
	}
	if *code == "" {
		return errors.New("login: falta -code (o usa -send-code)")
	}
	sess, err := client.UIDLogin(ctx, *playerID, *code)
	if err != nil {
		return err
	}
	expireMs := sess.ExpireAtMs()
	if sess.Token == "" || expireMs <= 0 {
		return errors.New("login: respuesta sin token o expire_time válido")
	}
	stored := config.Session{
		InfoToken:     sess.Token,
		ExpireAtMs:    expireMs,
		LastLoginTime: int64(sess.ExpireTime),
	}
	if err := config.SaveSession(stored); err != nil {
		return err
	}
	fmt.Println("Sesión guardada.")

	client.SetToken(sess.Token)
	u, err := client.Me(ctx)
	if err != nil {
		return fmt.Errorf("sesión guardada, pero user/me falló: %w", err)
	}
	if u.CUID != "" {
		stored.CUID = u.CUID
		if err := config.SaveSession(stored); err != nil {
			return err
		}
	}
	fmt.Printf("Login OK: cuid=%s nickname=%s\n", u.CUID, u.Nickname)
	return nil
}

type webLoginPending struct {
	State      string `json:"state"`
	ExpireAtMs int64  `json:"expire_at_ms"`
}

func webLoginPendingPath(cfg config.Config) (string, error) {
	dir, err := cfg.DataDirPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, webLoginPendingFile), nil
}

func saveWebLoginPending(cfg config.Config, state string) error {
	path, err := webLoginPendingPath(cfg)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("login web: creando directorio de datos: %w", err)
	}
	data, err := json.Marshal(webLoginPending{
		State:      state,
		ExpireAtMs: time.Now().Add(webLoginPendingTTL).UnixMilli(),
	})
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("login web: guardando state pendiente: %w", err)
	}
	return nil
}

func loadWebLoginPending(cfg config.Config) (webLoginPending, error) {
	path, err := webLoginPendingPath(cfg)
	if err != nil {
		return webLoginPending{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return webLoginPending{}, errors.New("login web: no hay state pendiente; ejecuta login -web primero")
		}
		return webLoginPending{}, err
	}
	var p webLoginPending
	if err := json.Unmarshal(data, &p); err != nil {
		return webLoginPending{}, fmt.Errorf("login web: state pendiente corrupto: %w", err)
	}
	if strings.TrimSpace(p.State) == "" {
		return webLoginPending{}, errors.New("login web: state pendiente vacío")
	}
	if p.ExpireAtMs <= 0 || time.Now().UnixMilli() > p.ExpireAtMs {
		return webLoginPending{}, errors.New("login web: state pendiente expirado; ejecuta login -web de nuevo")
	}
	return p, nil
}

func clearWebLoginPending(cfg config.Config) error {
	path, err := webLoginPendingPath(cfg)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func cmdLoginWeb(cfg config.Config, lang string, noOpen bool) error {
	state, err := api.GenerateWebLoginState()
	if err != nil {
		return err
	}
	loginURL, err := api.BuildWebLoginURL(state, lang)
	if err != nil {
		return err
	}
	if err := saveWebLoginPending(cfg, state); err != nil {
		return err
	}
	fmt.Println("Abre esta URL en tu navegador e inicia sesión con tu cuenta Kuro:")
	fmt.Println(loginURL)
	if !noOpen {
		if openWithXDG(loginURL) {
			fmt.Println("(abriendo con xdg-open...)")
		}
	}
	fmt.Println("Cuando redirija a wuwa-buddy://auth/callback?..., pega la URL completa aquí y pulsa Enter.")
	fmt.Println("Si tienes instalado el handler (-install-scheme), el navegador puede completarlo solo.")

	pendingPath, err := webLoginPendingPath(cfg)
	if err != nil {
		return err
	}
	reader := bufio.NewReader(os.Stdin)
	type lineResult struct {
		line string
		err  error
	}
	lines := make(chan lineResult, 1)
	go func() {
		for {
			line, readErr := reader.ReadString('\n')
			if strings.TrimSpace(line) != "" || readErr != nil {
				lines <- lineResult{line: line, err: readErr}
				return
			}
		}
	}()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case res := <-lines:
			raw := strings.TrimSpace(res.line)
			if raw == "" {
				if res.err != nil {
					return fmt.Errorf("login web: no se recibió callback: %w", res.err)
				}
				continue
			}
			return completeWebLogin(cfg, raw, reader)
		case <-ticker.C:
			if _, statErr := os.Stat(pendingPath); errors.Is(statErr, os.ErrNotExist) {
				fmt.Println("Login completado por el handler.")
				return nil
			}
		}
	}
}

func cmdLoginCallback(args []string) error {
	fs := flag.NewFlagSet("login-callback", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("login-callback: uso: wuwa-cli login-callback <wuwa-buddy://auth/callback?...>")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	return completeWebLogin(cfg, fs.Arg(0), bufio.NewReader(os.Stdin))
}

func completeWebLogin(cfg config.Config, rawCallback string, reader *bufio.Reader) error {
	pending, err := loadWebLoginPending(cfg)
	if err != nil {
		return err
	}
	cb, err := api.ParseWebCallback(rawCallback, pending.State)
	if err != nil {
		return err
	}
	client := api.NewClient(baseURL(cfg), "")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	sess, err := client.LoginWithWebCallback(ctx, cb, func(items []api.Player) (api.Player, error) {
		return promptPlayerSelection(items, reader)
	})
	if err != nil {
		return err
	}
	expireMs := sess.ExpireAtMs()
	if sess.Token == "" || expireMs <= 0 {
		return errors.New("login web: respuesta sin token o expire_time válido")
	}
	stored := config.Session{
		InfoToken:     sess.Token,
		ExpireAtMs:    expireMs,
		CUID:          cb.CUID,
		LastLoginTime: int64(sess.ExpireTime),
	}
	if err := config.SaveSession(stored); err != nil {
		return err
	}
	if err := clearWebLoginPending(cfg); err != nil {
		return err
	}

	client.SetToken(sess.Token)
	u, err := client.Me(ctx)
	if err != nil {
		return fmt.Errorf("sesión guardada, pero user/me falló: %w", err)
	}
	if u.CUID != "" {
		stored.CUID = u.CUID
		if err := config.SaveSession(stored); err != nil {
			return err
		}
	}
	fmt.Printf("Login OK: cuid=%s nickname=%s\n", u.CUID, u.Nickname)
	return nil
}

func promptPlayerSelection(items []api.Player, reader *bufio.Reader) (api.Player, error) {
	fmt.Println("Se encontraron varios personajes:")
	for i, p := range items {
		name := p.PlayerName
		if name == "" {
			name = "-"
		}
		fmt.Printf("  [%d] playerId=%d serverId=%s name=%s\n", i, int64(p.PlayerID), p.ServerID, name)
	}
	fmt.Print("Elige índice: ")
	line, err := reader.ReadString('\n')
	line = strings.TrimSpace(line)
	if line == "" && err != nil {
		return api.Player{}, errors.New("selección de personaje: sin entrada (ejecuta login-callback en una terminal)")
	}
	idx, err := strconv.Atoi(line)
	if err != nil || idx < 0 || idx >= len(items) {
		return api.Player{}, fmt.Errorf("selección de personaje inválida: %q", line)
	}
	return items[idx], nil
}

func openWithXDG(rawURL string) bool {
	path, err := exec.LookPath("xdg-open")
	if err != nil {
		return false
	}
	cmd := exec.Command(path, rawURL)
	if err := cmd.Start(); err != nil {
		return false
	}
	go func() { _ = cmd.Wait() }()
	return true
}

func applicationsDir() (string, error) {
	if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
		return filepath.Join(xdg, "applications"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "applications"), nil
}

func desktopExecQuote(path string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`)
	return `"` + replacer.Replace(path) + `"`
}

func schemeDesktopContent(exe string) string {
	lines := []string{
		schemeDesktopMarker,
		"[Desktop Entry]",
		"Type=Application",
		"Name=Wuwa Tappo Any (wuwa-buddy callback)",
		"Comment=Completa el login web de Wuwa Tappo con el callback wuwa-buddy://",
		"Exec=" + desktopExecQuote(exe) + " login-callback %u",
		"NoDisplay=true",
		"Terminal=false",
		"MimeType=x-scheme-handler/wuwa-buddy;",
	}
	return strings.Join(lines, "\n") + "\n"
}

func installSchemeHandler() error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("install-scheme: no se pudo obtener el ejecutable: %w", err)
	}
	dir, err := applicationsDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, schemeDesktopName)
	content := schemeDesktopContent(exe)
	if existing, err := os.ReadFile(path); err == nil {
		if string(existing) != content && !strings.Contains(string(existing), schemeDesktopMarker) {
			return fmt.Errorf("install-scheme: %s ya existe y no pertenece a wuwa-tappo-any; no se sobrescribe", path)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return fmt.Errorf("install-scheme: escribiendo %s: %w", path, err)
	}
	if xdgMime, err := exec.LookPath("xdg-mime"); err == nil {
		if out, err := exec.Command(xdgMime, "default", schemeDesktopName, "x-scheme-handler/wuwa-buddy").CombinedOutput(); err != nil {
			return fmt.Errorf("install-scheme: %s creado pero xdg-mime falló: %v: %s", path, err, strings.TrimSpace(string(out)))
		}
	} else {
		fmt.Println("Aviso: xdg-mime no está instalado; el .desktop se creó pero el esquema puede no quedar asociado.")
	}
	if upd, err := exec.LookPath("update-desktop-database"); err == nil {
		_ = exec.Command(upd, dir).Run()
	}
	fmt.Printf("Handler wuwa-buddy:// instalado en %s\n", path)
	fmt.Printf("Ejecutable: %s\n", exe)
	return nil
}

func uninstallSchemeHandler() error {
	dir, err := applicationsDir()
	if err != nil {
		return err
	}
	path := filepath.Join(dir, schemeDesktopName)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		fmt.Println("Handler wuwa-buddy:// no estaba instalado.")
		return nil
	}
	if err != nil {
		return err
	}
	if !strings.Contains(string(data), schemeDesktopMarker) {
		return fmt.Errorf("uninstall-scheme: %s no pertenece a wuwa-tappo-any; no se borra", path)
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	if upd, err := exec.LookPath("update-desktop-database"); err == nil {
		_ = exec.Command(upd, dir).Run()
	}
	fmt.Printf("Handler wuwa-buddy:// eliminado (%s).\n", path)
	return nil
}

func cmdMe(args []string) error {
	fs := flag.NewFlagSet("me", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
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
		return errors.New("me: no hay sesión guardada; ejecuta login primero")
	}
	client := api.NewClient(baseURL(cfg), sess.InfoToken)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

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
		fmt.Printf("Token renovado hasta %s\n", time.UnixMilli(newExpire).Format(time.RFC3339))
	}
	u, err := client.Me(ctx)
	if err != nil {
		return err
	}
	if u.CUID != "" && u.CUID != sess.CUID {
		sess.CUID = u.CUID
		if err := config.SaveSession(sess); err != nil {
			return err
		}
	}
	fmt.Printf("cuid:               %s\n", u.CUID)
	fmt.Printf("nickname:           %s\n", u.Nickname)
	fmt.Printf("player_type:        %d\n", u.PlayerType)
	fmt.Printf("total_click_count:  %d\n", int64(u.TotalClickCount))
	fmt.Printf("total_click_consume:%d\n", int64(u.TotalClickConsume))
	fmt.Printf("room_no:            %s\n", u.RoomNo)
	return nil
}

func cmdStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := printConfig(cfg); err != nil {
		return err
	}
	sess, ok, err := session.LoadOptional()
	if err != nil {
		return err
	}
	fmt.Println("Estado local:")
	fmt.Printf("  sesión guardada:        %t\n", ok)
	if ok {
		fmt.Printf("  cuid:                   %s\n", sess.CUID)
		if sess.ExpireAtMs > 0 {
			exp := time.UnixMilli(sess.ExpireAtMs)
			fmt.Printf("  token expira:           %s (en %s)\n", exp.Format(time.RFC3339), time.Until(exp).Round(time.Second))
			fmt.Printf("  renovación necesaria:   %t\n", api.ShouldRenewToken(true, sess.ExpireAtMs, time.Now()))
		} else {
			fmt.Println("  token expira:           desconocido")
		}
	}
	return nil
}

type drySyncer struct {
	total int64
}

func (d *drySyncer) Report(_ context.Context, num int64) (int, error) {
	d.total = num
	return core.SuccessCode, nil
}

func cmdTapTest(args []string) error {
	fs := flag.NewFlagSet("tap-test", flag.ContinueOnError)
	taps := fs.Int64("taps", 1, "número de taps locales simulados")
	live := fs.Bool("live", false, "enviar el total absoluto real por Socket.IO (cr)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *taps <= 0 {
		return errors.New("tap-test: -taps debe ser > 0")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var (
		syncer     core.Syncer
		serverBase int64
		socket     *api.SocketClient
	)
	if *live {
		liveSess, liveErr := session.PrepareLive(ctx, cfg)
		if liveErr != nil {
			return liveErr
		}
		socket, serverBase = liveSess.Socket, liveSess.ServerTotal
		defer socket.Close()
		syncer = socket
	} else {
		syncer = &drySyncer{}
	}

	engine := core.NewEngine(syncer, core.Options{Debounce: 100 * time.Millisecond, MinInterval: 200 * time.Millisecond})
	if err := engine.Start(); err != nil {
		return err
	}
	if err := engine.SetServerTotal(serverBase); err != nil {
		return err
	}
	if err := engine.AddLocalTaps(*taps); err != nil {
		return err
	}
	st := engine.Stats()
	fmt.Printf("Antes:  server=%d pending=%d total=%d\n", st.ServerTotal, st.Pending, st.LocalTotal)
	sent, err := engine.Flush(ctx)
	if err != nil {
		return err
	}
	st = engine.Stats()
	fmt.Printf("Enviado: num=%d (%s)\n", sent, map[bool]string{true: "live cr", false: "dry-run"}[*live])
	fmt.Printf("Después: server=%d pending=%d total=%d ack_code=%d\n",
		st.ServerTotal, st.Pending, st.LocalTotal, st.LastAckCode)
	return nil
}

func cmdListen(args []string) error {
	fs := flag.NewFlagSet("listen", flag.ContinueOnError)
	live := fs.Bool("live", false, "sincronizar el total absoluto con el servidor (por defecto dry-run local sin red)")
	scanInterval := fs.Duration("scan", time.Second, "intervalo de sondeo de /dev/input para hotplug")
	statusInterval := fs.Duration("status", 5*time.Second, "intervalo del resumen agregado (0 = solo inicio/fin)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *scanInterval <= 0 {
		return errors.New("listen: -scan debe ser > 0")
	}
	if *statusInterval < 0 {
		return errors.New("listen: -status debe ser >= 0")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	mode := "dry-run"
	var (
		syncer     core.Syncer
		socket     *api.SocketClient
		serverBase int64
	)
	if *live {
		mode = "live"
		setupCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		liveSess, liveErr := session.PrepareLive(setupCtx, cfg)
		cancel()
		if liveErr != nil {
			return liveErr
		}
		socket, serverBase = liveSess.Socket, liveSess.ServerTotal
		defer socket.Close()
		syncer = socket
	} else {
		syncer = &drySyncer{}
	}

	opts := core.DefaultOptions()
	if cfg.FlushIntervalSeconds > 0 {
		opts.MaxInterval = time.Duration(cfg.FlushIntervalSeconds) * time.Second
	}
	engine := core.NewEngine(syncer, opts)
	if err := engine.Start(); err != nil {
		return err
	}
	if err := engine.SetServerTotal(serverBase); err != nil {
		return err
	}

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	watcher := &input.Watcher{
		ScanInterval: *scanInterval,
		OnTaps: func(n int) {
			if n > 0 {
				_ = engine.AddLocalTaps(int64(n))
			}
		},
	}
	watcherDone := make(chan error, 1)
	go func() { watcherDone <- watcher.Run(runCtx) }()
	engineDone := make(chan error, 1)
	go func() { engineDone <- engine.Run(runCtx) }()

	printStatus := func(st core.Stats) {
		fmt.Printf("listen[%s]: taps=%d total=%d pendientes=%d sync=%s\n",
			mode, st.LocalTotal-serverBase, st.LocalTotal, st.Pending, listenSyncDesc(mode, st))
	}

	var tickC <-chan time.Time
	if *statusInterval > 0 {
		ticker := time.NewTicker(*statusInterval)
		defer ticker.Stop()
		tickC = ticker.C
	}

	fmt.Printf("listen: modo=%s (Ctrl+C para salir)\n", mode)
	last := engine.Stats()
	printStatus(last)

	sig := ctx.Done()
	var listenErr error
	wDone, eDone := false, false
	for !wDone || !eDone {
		select {
		case <-sig:
			sig = nil
			cancelRun()
		case err := <-watcherDone:
			watcherDone = nil
			wDone = true
			if err != nil && listenErr == nil {
				listenErr = err
			}
			cancelRun()
		case err := <-engineDone:
			engineDone = nil
			eDone = true
			if err != nil && listenErr == nil {
				listenErr = err
			}
			cancelRun()
		case <-tickC:
			st := engine.Stats()
			if st != last {
				printStatus(st)
				last = st
			}
		}
	}

	final := engine.Stats()
	printStatus(final)
	if *live && final.Pending > 0 {
		fmt.Printf("ADVERTENCIA: quedan %d taps pendientes sin sincronizar\n", final.Pending)
	}
	return listenErr
}

func listenSyncDesc(mode string, st core.Stats) string {
	if mode != "live" {
		return "dry-run (sin red)"
	}
	if st.LastError != "" {
		return "error: " + st.LastError
	}
	if st.HasAck {
		return fmt.Sprintf("ok (ack=%d)", st.LastAckCode)
	}
	return "conectado"
}

func cmdVerifyExe(args []string) error {
	fs := flag.NewFlagSet("verify-exe", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("verify-exe: uso: wuwa-cli verify-exe <ruta-al-exe>")
	}
	v, err := extractor.VerifyFile(fs.Arg(0))
	if err != nil {
		return err
	}
	fmt.Printf("archivo:        %s\n", v.Path)
	fmt.Printf("tamaño:         %d bytes\n", v.Size)
	fmt.Printf("sha256:         %s\n", v.SHA256)
	fmt.Printf("recomendado:    %s (v%s)\n", extractor.RecommendedInstallerSHA256, extractor.RecommendedVersion)
	fmt.Printf("coincide:       %t\n", v.MatchesRecommended)
	fmt.Printf("contenedor:     %s\n", v.Container)
	fmt.Printf("versión:        %s\n", v.Version)
	if v.PayloadOffset >= 0 {
		fmt.Printf("payload_offset: 0x%x\n", v.PayloadOffset)
	}
	if v.ChildPEOffset >= 0 {
		fmt.Printf("child_pe_offset:0x%x\n", v.ChildPEOffset)
	}
	if v.Warning != "" {
		fmt.Printf("ADVERTENCIA:    %s\n", v.Warning)
	}
	return nil
}

func cmdExtractAssets(args []string) error {
	fs := flag.NewFlagSet("extract-assets", flag.ContinueOnError)
	in := fs.String("in", "", "instalador oficial o app Tauri (BYO-EXE)")
	out := fs.String("out", "", "directorio de salida (por defecto <XDG>/assets)")
	verifyAgainst := fs.String("verify-against", "", "directorio de referencia para paridad byte a byte")
	skipFonts := fs.Bool("skip-fonts", false, "omitir fuentes .woff2 (~58 MB) durante la extracción")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *in == "" {
		return errors.New("extract-assets: falta -in <ruta.exe>")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	outDir := *out
	if outDir == "" {
		outDir, err = cfg.AssetsDirPath()
		if err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	res, err := (&extractor.Extractor{SkipFonts: *skipFonts}).Extract(ctx, *in, outDir)
	if res.Verification.Path != "" {
		fmt.Printf("archivo:        %s\n", res.Verification.Path)
		fmt.Printf("sha256:         %s\n", res.Verification.SHA256)
		fmt.Printf("coincide:       %t (recomendado %s)\n", res.Verification.MatchesRecommended, extractor.RecommendedInstallerSHA256)
		if res.Verification.Warning != "" {
			fmt.Printf("ADVERTENCIA:    %s\n", res.Verification.Warning)
		}
	}
	for _, w := range res.Warnings {
		fmt.Printf("ADVERTENCIA:    %s\n", w)
	}
	if err != nil {
		return err
	}
	if len(res.Warnings) > 0 || res.Verification.Warning != "" {
		fmt.Println("AVISO: el archivo no coincide con la versión recomendada; extracción parcial o incompatible.")
	}
	fmt.Printf("assets:         %d\n", res.Assets)
	fmt.Printf("bytes:          %d\n", res.TotalBytes)
	if res.SkippedFonts > 0 || *skipFonts {
		fmt.Printf("fuentes omitidas: %d (%d bytes)\n", res.SkippedFonts, res.SkippedBytes)
	}
	fmt.Printf("salida:         %s\n", outDir)
	fmt.Printf("manifest:       %s\n", res.ManifestPath)
	if *verifyAgainst != "" {
		total, ok, bad, missing, extra, err := verifyParity(*verifyAgainst, outDir)
		if err != nil {
			return err
		}
		fmt.Printf("paridad:        %d/%d OK, %d distintos, %d faltantes, %d extra\n", ok, total, bad, missing, extra)
		if bad > 0 || missing > 0 {
			return fmt.Errorf("extract-assets: paridad fallida (%d distintos, %d faltantes)", bad, missing)
		}
	}
	return nil
}

func verifyParity(refDir, outDir string) (total, ok, bad, missing, extra int, err error) {
	seen := make(map[string]bool)
	err = filepath.WalkDir(refDir, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(refDir, p)
		if err != nil {
			return err
		}
		total++
		relSlash := filepath.ToSlash(rel)
		refData, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		targetSlash := relSlash
		if strings.HasPrefix(relSlash, "assets_") && !strings.Contains(relSlash, "/") {
			targetSlash = "assets/" + strings.TrimPrefix(relSlash, "assets_")
		}
		seen[targetSlash] = true
		outData, err := os.ReadFile(filepath.Join(outDir, filepath.FromSlash(targetSlash)))
		if errors.Is(err, os.ErrNotExist) {
			missing++
			return nil
		}
		if err != nil {
			return err
		}
		if string(refData) == string(outData) {
			ok++
		} else {
			bad++
		}
		return nil
	})
	if err != nil {
		return
	}
	err = filepath.WalkDir(outDir, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return walkErr
		}
		rel, err := filepath.Rel(outDir, p)
		if err != nil {
			return err
		}
		slash := filepath.ToSlash(rel)
		if slash == "manifest.json" || seen[slash] {
			return nil
		}
		extra++
		return nil
	})
	return
}
