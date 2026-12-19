# Auditoría de assets — Wuwa Tappo 1.0.6 (Global)

Fecha: 2026-12-19. Alcance: bundle extraído de
`WuwaTappo-global_1.0.6_x64-setup.exe` (SHA-256 recomendado
`ed5ea0871b1fca6cc86d41d7fe7e1e85fc7083cb937873669d212754e65ad72c`) y consulta
en vivo de solo lectura con el `token.json` local. No se guardaron tokens,
cookies, `cuid`, `playerId`, firmas ni imágenes en el repo; los secretos no se
imprimieron durante la auditoría.

## 1. Resumen ejecutivo

| Origen | Contenido | Peso |
|---|---|---|
| Dentro del `.exe` (extraído) | 131 archivos: UI estática, instalador, 12 fuentes `woff2`, 2 personajes de ejemplo (`role_1501_1001`, `role_1502_1001`) con sus piezas, 9 emotes y 1 accesorio con sus vistas/atlas | 63 055 868 B (~60,1 MiB); fuentes 58 334 176 B |
| Descargado tras login (bajo demanda desde CDN) | Catálogo `appearance_asset.json` (720 013 B) + 3 218 PNG: 272 skins de personaje (1632 imágenes con capas), 135 accesorios, 522 emotes y sus 6 atlas | Catálogo 0,7 MB; catálogo completo de PNG ≈ 106 981 189 B (102,0 MiB), medido con `HEAD`/`Content-Length` |
| Descargado por el updater | `latest-global.json` (7 668 B) y, solo si hay versión nueva, el instalador completo (`WuwaTappo-global_<ver>_x64-setup.exe`) con su firma | Manifiesto ~7,5 KB; instalador según versión |

Confirmado: **1.0.6 no trae las animaciones/skins extra dentro del `.exe`**.
El catálogo remoto tiene 272 skins, 135 accesorios y 522 emotes frente a los 2
personajes (dos variantes), 1 accesorio y 9 emotes empaquetados. La app pide
las imágenes remotas bajo demanda (solo las del personaje/emote visibles) y las
cachea en el WebView (IndexedDB/localStorage en la app original; en la
reescritura será caché en disco). No hay GIF/APNG/WebP ni Spine/Lottie/Rive:
todo son PNG estáticos animados por CSS/JS.

## 2. Qué viene dentro del `.exe`

Contenedor Brotli del instalador: 131 archivos según `manifest.json` del
extractor. Desglose por tipo:

| Tipo | Archivos | Bytes |
|---|---|---|
| Fuentes `woff2` | 12 | 58 334 176 |
| Código web (20 JS + 9 CSS + 1 TS) | 30 | 2 088 070 |
| Imágenes (83 PNG + 3 JPEG) | 86 | 2 628 932 |
| HTML/SVG | 3 | 4 690 |
| **Total** | **131** | **63 055 868** |

Categorías de imágenes empaquetadas:

- **UI estática**: logos, fondos de panel, iconos de navegación (`atlas`,
  `bags`, `rooms`, `setting`, `synthesis`), cofres (`chest-base-*`), estrellas,
  rayos, cintas, marcos y placeholders de emote (`preview-emote-*`).
- **Login/UID**: `login-select/*`, `uid/*` (logo Kuro, fondos, botones).
- **Instalador/desinstalador**: `installer/*` (fondos JPG, checkmarks,
  personajes, botones de ventana) y 11 eslóganes `slogan-<idioma>.png`.
- **Roles/accesorios/emotes de ejemplo**:
  - `role_1501_1001`: `body_1..3`, `head_1..2` + dos vistas combinadas y atlas.
  - `role_1502_1001`: `body_1..3`, `head_1..2` + dos vistas combinadas y atlas.
  - `accessory_1000`: imagen + atlas.
  - 9 emotes (`angry`, `effort`, `happy`, `idle`, `pain`, `stunned`,
    `surprised`, `threaten`, `triumph`) + sus 9 atlas.
- **Fuentes `woff2`** (12, 92,5 % del peso): `975MaruSC-Bold/Medium`,
  `GenSenRounded-B/M`, `GenSenRoundedJP-B/M`, `NanumGothicBold/ExtraBold`,
  `Prompt-Bold/Medium`, `SourceHanSansCN-Bold/Medium`. Son fuentes locales de
  la UI, no se descargan de red.

Estos assets locales funcionan como *fallback* offline: el bundle define
`LOCAL_ROLE_ASSETS_HOST="__local_role_assets__"` y cae a los módulos
`/src/assets/role/...` si no hay catálogo remoto.

## 3. Qué se descarga después del login

1. `GET {ApiHost}/api/common/activity-config` (sin auth) devuelve
   `data.assets_host` (`https://wutheringwaves-wuwatappo.kurogames-global.com`)
   y `data.assets_json_ts`; el frontend fija el host de assets y el timestamp
   del catálogo.
2. `GET {assets_host}/app/json-host/appearance_asset_host.json` →
   `{url}` con `…/app/asset-json/appearance_asset.json?t=<epoch_s>`.
3. Se descarga `appearance_asset.json` (720 013 B actuales) que contiene:
   - `character_skin`: 272 entradas; cada una con `url` y capas `body1`,
     `body2`, `body3`, `head1`, `head2` (6 URLs por skin = 1632 PNG,
     43 263 016 B / 41,3 MiB).
   - `accessory`: 135 PNG (2 574 438 B / 2,5 MiB).
   - `emote`: 522 PNG (22 530 425 B / 21,5 MiB).
   - `character_skin_atlas`: 272 PNG (13 531 934 B / 12,9 MiB).
   - `accessory_atlas`: 135 PNG (2 550 951 B / 2,4 MiB).
   - `emote_atlas`: 522 PNG (22 530 425 B / 21,5 MiB; medido de forma
     independiente al de `emote`, URLs distintas).
4. Las imágenes se piden a `{assets_host}/{url_del_catalogo}` (p. ej.
   `character/<uuid>.png?v=<ts>`, `accessory/<uuid>.png?v=<ts>`,
   `emote/<uuid>.png?v=<ts>`, `character_atlas/...`, `accessory_atlas/...`,
   `emote_atlas/...`). Comprobado: HTTP 200 `image/png`, sin auth, sin
   cookies y sin firma; solo caché por `?v=<ts>`.
5. Nombres heredados (`character/role_1501_1001_body_1.png`,
   `emote/emote_happy.png`, `emote_atlas/emote_happy.png`,
   `accessory/accessory_1000.png`, `accessory_atlas/accessory_1000.png`)
   siguen respondiendo 200, pero el catálogo actual usa UUID + `?v=`.

Total del catálogo remoto de imágenes: **3 218 URLs, 106 981 189 B (102,0 MiB)**
si se descargara entero. No ocurre así: la UI pide solo las piezas del
personaje/accesorio/emotes equipados y las miniaturas del catálogo visible.
Un personaje típico son 6 PNG de ~25–50 KB (unos 150–300 KB); un emote ~25–50
KB. El atlas se usa para listas/miniaturas. El peso bajo demanda es, por tanto,
de unos cientos de KB por cambio de apariencia, y solo se acerca a 102 MiB si
el usuario navega y muestra todo el catálogo.

## 4. Qué descarga el updater

- `GET {assets_host}/app/json-host/latest-global_host.json` →
  `{url}` que apunta a `…/app/version-json/latest-global.json?t=<epoch_s>`.
- `latest-global.json` (7 668 B) contiene `version` (`1.0.6`), `pub_date`,
  `force_manual_download`, `min_ota_client_version`, `notes` por idioma y
  `platforms["windows-x86_64"] = {url, signature}`.
- `platforms.windows-x86_64.url` es el instalador completo
  (`{assets_host}/app/<uuid>/WuwaTappo-global_1.0.6_x64-setup.exe`) y
  `signature` su firma Tauri.
- El updater **no** descarga ni actualiza assets individuales: solo consulta el
  manifiesto y, si hay versión nueva, descarga/abre el instalador. No guardar
  la firma ni la URL con parámetros de sesión en el repo.

## 5. Cómo anima el pet la app oficial

Evidencia del bundle (no hay formatos de animación empaquetados):

- **Sprites**: PNG estáticos por capa (`character_skin` con `body1..3` y
  `head1..2`, `emote`, `accessory`) y sus atlas. El render compone capas y
  aplica `offset_x/offset_y` y `my_offset_x/my_offset_y` del catálogo.
- **Física de arrastre/soltar**: JS con `requestAnimationFrame`,
  `performance.now()`, `setPointerCapture` y un muelle amortiguado
  (`targetX/targetY/targetR`, `vx/vy/vr`, `pressedAt`); al pulsar encoge
  (`~0.86/0.72`), al soltar rebota y vuelve a `1` en ~115 ms. Además el
  escalado global usa `--pet-scale` y la ventana es transparente/click-through
  fuera de las regiones interactivas.
- **Emotes**: burbujas `.local-emotion-bubble` con la animación CSS
  `@keyframes local-emotion-float-up` (1 s, sube ~102 px y se desvanece),
  posicionadas con variables `--bubble-ox/oy/rise`.
- **Cofres/recompensas**: `@keyframes chest-drop-*` (caída, pop, rayos, cintas,
  estrellas) y `reward-btn-press`; todo CSS.
- **Interacción**: cambio de personaje/emote por intercambio de `img` y
  transforms/transiciones CSS; no hay huesos ni keyframes de terceros.

## 6. Recomendación: `internal/assetcache` en Go puro

Módulo compartido Linux/Android, sin imports gráficos ni de input (solo
`net/http`, `encoding/json`, `os`, `crypto/sha256`):

- **Dos capas**:
  1. *Base offline* del BYO-EXE (`internal/extractor`), de solo lectura, con
     `manifest.json` propio. Opción de omitir los 12 `woff2` (~58 MB) si se
     prioriza tamaño; la UI usa fuentes del sistema como fallback.
  2. *Caché remota* en disco: `$XDG_CACHE_HOME/wuwa-tappo-any/assets` en Linux
     y `filesDir/cache/assets` en Android. Estructura plana por hash/ruta
     relativa (`character/<uuid>.png`, etc.) para evitar traversal.
- **Índice**: guardar `appearance_asset.json` + `assets_json_ts` + `assets_host`
  en un JSON atómico (fichero temporal + `rename`); revalidar al cambiar
  `assets_json_ts` o el host. Conservar el catálogo anterior si falla la red.
- **Descarga bajo demanda**: resolver primero la URL/ruta del catálogo en
  memoria; si no está en caché, `GET` sin `Authorization` ni cookies, con
  timeout, reintento acotado y verificación de que el contenido es PNG (firma
  `\x89PNG`) y de tamaño razonable. Deduplicar descargas concurrentes
  (*singleflight*) por URL.
- **Evicción LRU** por bytes (p. ej. 128–256 MiB) y pin opcional para el
  personaje/emotes equipados. No decodificar PNG dentro de `assetcache`: el
  renderizador pide bytes/rutas y decodifica solo lo visible.
- **Resolución de capas**: exponer helpers puros tipo
  `ResolveCharacter(assetID, bodyAction, headAction)` que devuelvan las 2–6
  rutas de capa + offsets; `ResolveAtlas(assetID)`, `ResolveEmote(assetID)`.
  Así `cmd/desktop` (Wayland/X11) y `cmd/mobile` comparten exactamente la
  misma lógica.
- **Actualizador**: un helper aparte que lea `latest-global.json` y compare
  versión; no mezclar con el catálogo de apariencia.
- **Seguridad**: nunca pasar el token de sesión al cliente de assets; no
  escribir URLs firmadas, tokens ni catálogo con datos de usuario en logs.
  Validar que las URLs del catálogo sean `https` y relativas al `assets_host`
  esperado.

## 7. Verificación de Wayland (mangowc)

Sondeo del registro Wayland de la sesión actual (`WAYLAND_DISPLAY=wayland-0`):

- `wl_compositor` v6, `wl_shm` v2, `wl_seat` v9, `wl_output` v4.
- **`zwlr_layer_shell_v1` v4 presente**: mangowc soporta overlays por capa, por
  lo que el renderizador nativo puede usar `wl_shm` + `wlr-layer-shell` con
  fondo transparente y región de entrada por hitboxes. `zxdg_output_manager_v1`
  v3 también está disponible para geometría/escala de salida.

## 8. Reproducibilidad y limpieza

- Las consultas en vivo fueron de solo lectura (`GET`/`HEAD`; una `PUT` con
  cuerpo vacío devolvió 10001 y no modificó estado). No se registraron tokens,
  `cuid`, `playerId`, firmas ni imágenes.
- Los temporales de auditoría en `~/.cache/wuwa-audit-*` deben borrarse tras
  cerrar la tarea. Antes de cerrar: `gofmt`, `go test ./...` y `go vet ./...`.
