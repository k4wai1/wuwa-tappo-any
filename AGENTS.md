# AGENTS.md — wuwa-tappo-any

Reescritura nativa y ligera de **Wuwa Tappo (1.0.6)** en **Go** para Linux (X11/Wayland) y Android.
Repositorio abierto: `github.com/k4wai1/wuwa-tappo-any`.

## Reglas estrictas
1. **Solo Go (lógica) + shell nativo mínimo en Android.** Prohibido Rust, Node.js, Electron, Tauri, WebView o CGO innecesario. Toda la lógica, red, Socket.IO, extracción, caché de assets, física y render del pet vive en Go puro (`mobile/`, exportado con `gomobile bind`). En Android solo se permite un shell nativo mínimo en Kotlin+XML (`android/`) para `WindowManager` overlay, `<intent-filter>` de `wuwa-buddy://auth/callback`, selector SAF del `.exe` y gestos táctiles.
2. **Ingeniería inversa primero:** No inventar endpoints, headers, firmas ni payloads de Kuro Games. Todo contrato de `internal/api` debe venir documentado en `docs/protocol.md` a partir de la inspección del instalador/binario `1.0.6`.
3. **Privacidad y simplicidad de input:** Solo se detecta *actividad* de teclado/mouse (nunca capturar, guardar ni loguear qué tecla o carácter se pulsó).
4. **Linux universal:** Usar `evdev` (`/dev/input/event*`) para detectar actividad tanto en X11 (Openbox) como en Wayland (Sway). Si faltan permisos en `/dev/input`, mostrar un error claro indicando añadir el usuario al grupo `input`. Entorno de escritorio en desarrollo: **mangowc (Wayland)**. Android es **100 % sin root**: no ejecuta `su`, no lee `/dev/input` ni `getevent`; `internal/input` se mantiene exclusivamente para Linux escritorio (`//go:build linux`).
5. **Escalado obligatorio:** Toda la UI de escritorio (ventana, hitboxes, chip/sprites y fuentes) DEBE multiplicarse por un único `ScaleFactor` configurable (`0.5` por defecto, rango `0.25`–`2.0`).
6. **Sin HTTP por cada tap:** `internal/core` acumula eventos en memoria y sincroniza por lotes con `internal/api`.
7. **Arquitectura desacoplada:** `internal/api` y `internal/core` deben ser Go puro (sin imports gráficos ni de input) para portear directo a Android.
8. **UI Android sin detalles internos:** La interfaz del usuario no muestra rutas, nombres de archivo, IDs técnicos, flags de Android ni estado interno de sync/cooldown (eso vive solo en `cmd/cli`). Todo texto visible va en `res/values/strings.xml` (inglés) y `res/values-es/strings.xml` (español); sin strings hardcodeados en Kotlin ni layouts. Los nombres de personajes/accesorios se resuelven legibles desde el catálogo y, si faltan, con alias limpios (`Personaje N`/`Accesorio N`).
9. **Compilación en la nube (GitHub Actions):** No ejecutar builds pesados ni cross-compiles de Android en local, **sin excepción**: toda compilación Android (APK/AAB, NDK, Gradle, gomobile) se hace siempre en `.github/workflows/build.yml`. En local solo se permite `go test ./...`, `go vet ./...` y builds puntuales de `cmd/cli`/`cmd/desktop`.
10. **Repo abierto seguro:** Nunca subir `.exe`, volcados de RE, cookies, tokens ni archivos de sesión.
11. **Assets externos (BYO-EXE):** El repo público NO incluye sprites ni binarios de Kuro Games. Tanto Linux como Android DEBEN usar un módulo `internal/extractor` en Go puro que reciba el `WuwaTappo-global_1.0.6_x64-setup.exe` aportado por el usuario, verifique su SHA-256 recomendado (`ed5ea0871b1fca6cc86d41d7fe7e1e85fc7083cb937873669d212754e65ad72c`), advierta claramente si difiere (posible incompatibilidad, sin fallar en silencio) y extraiga los assets Brotli al directorio de datos local (XDG en Linux, almacenamiento interno en Android). La extracción puede omitir opcionalmente los `woff2` pesados (12 fuentes, ~58 MB) si el usuario prioriza tamaño; el resto de assets base (UI, instalador, roles/emotes empaquetados) se conserva.
12. **Sync absoluto:** El conteo hacia el servidor viaja siempre como total absoluto (`cr` con `{num}`), nunca como delta.
13. **Arquitectura híbrida de assets:** base offline extraída del BYO-EXE + caché en disco bajo demanda (XDG en Linux, almacenamiento interno en Android) desde el CDN oficial de Kuro tras login (`appearance_asset.json` + PNG de `character_skin`/`accessory`/`emote` y sus atlas). Cero assets de Kuro en el repo; nunca descargar el catálogo completo de golpe: pedir solo lo que la UI muestra y cachear. El cliente HTTP de assets no debe incluir tokens ni cookies.

## Estructura
- `docs/protocol.md`: Contrato real extraído por ingeniería inversa (URLs, headers, login, refresh, sync, paleta hex).
- `internal/config/`: Carga/guardado de config JSON y token de sesión (ruta XDG en Linux).
- `internal/api/`: Cliente HTTP puro hacia Kuro Games basado únicamente en `docs/protocol.md`, más `ws.go` (Socket.IO `cr` + ACK) aislado y mockeable.
- `internal/core/`: Contador local basado en total absoluto, debounce/throttling y máquina de estado.
- `docs/assets-inventory.md`: inventario solo con metadatos de los 131 assets (tipos, dimensiones, RAM RGBA estimada).
- `docs/assets-audit.md`: auditoría de qué viene en el `.exe`, qué se descarga tras login y qué descarga el updater, con recomendación de `internal/assetcache`.
- `internal/extractor/`: extracción BYO-EXE en Go puro (NSIS LZMA, Brotli, `DirSink` y `manifest.json`).
- `internal/input/`: Listener `evdev` en Linux (`//go:build linux`; solo escritorio, Android no lo usa).
- `internal/session/`: Sesión Kuro, preparación live y cliente WebSocket `cr`.
- `internal/assetcache/`: Caché híbrida de assets (base BYO-EXE + CDN oficial bajo demanda).
- `internal/pet/`: Física y estado de la mascota; `ScaledSize`/`ClampScaleFactor`.
- `cmd/cli/`: Cliente headless para probar login y sync sin ventana.
- `cmd/desktop/`: UI ligera en Go respetando `ScaleFactor`.
- `mobile/`: Puente Go puro exportable con `gomobile bind` (login web, BYO-EXE, sync de assets, live, taps y frames renderizados del pet). Tests unitarios en Go normal.
- `android/`: Shell Android nativo mínimo (Kotlin+XML, sin AndroidX/Compose/WebView) que consume `android/app/libs/wuwatappo.aar`; pantalla principal y `OverlayService` (`TYPE_APPLICATION_OVERLAY`, arrastre/pinch/tap/menú, cofres), 100 % sin root (modo global opcional vía `AccessibilityService` mínimo que solo cuenta toques).
- `assets/`: Paleta hexadecimal y recursos extraídos de `1.0.6`.
- `.github/workflows/build.yml`: Compilación automática en GitHub (tests, Linux y APK Android con gomobile+Gradle).

## Flujo de trabajo
- **Fase 0 (RE):** Analizar `WuwaTappo-global_1.0.6_x64-setup.exe` localmente (sin subirlo al repo) y documentar endpoints, auth, payloads y paleta en `docs/protocol.md`.
- **Fase 1:** `internal/config` + `internal/api` (según `docs/protocol.md`) + `internal/core` + `cmd/cli`.
- **Fase 2:** `internal/input` (`evdev`) + `cmd/desktop` con `ScaleFactor=0.5`.
- **Fase 3:** `mobile/` (puente Go gomobile) + `android/` (shell mínimo) compilados en GitHub Actions (job `build-android`).
- Antes de cerrar una tarea local: correr `go test ./...` y `go vet ./...`. No tocar archivos fuera de la fase actual.
