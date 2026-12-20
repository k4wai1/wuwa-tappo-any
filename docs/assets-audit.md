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

## 9. Fase 4A — render real, animación, offsets y resoluciones

Auditoría de solo lectura del bundle `1.0.6` y del catálogo descargado en
caché local (fuera del repo). Sin GIF/APNG/WebP ni Spine/Lottie/Rive: el pet
es un compositor de capas PNG estáticas animado por CSS/JS.

### 9.1 Capas del personaje y máquina de acciones

- Resolución de catálogo (`character_skin`, 272 entradas): cada skin tiene
  `url` más 5 capas `{url, offset_x, offset_y, my_offset_x, my_offset_y}`:
  `body1`, `body2`, `body3`, `head1`, `head2`. Verificado que las 272 entradas
  actuales traen las 5 capas con URL. El render del pet usa las capas
  `body`/`head`, no la `url` combinada.
- `normalizeCharacterLayerAction(layer, action)`:
  - `head`: sólo `action == 2` conserva `2`; cualquier otro valor colapsa a `1`.
  - `body`: `2 → 2`, `3 → 3`, cualquier otro valor → `1`.
- `getCharacterSkinLayer(meta, layer, action)`: `body → body1|body2|body3`,
  `head → head1|head2`.
- `resolveCharacterSkinLayerUrl({assetId, fileKey, layer, action, assetsHost})`:
  resuelve meta, capa y URL; devuelve `""` si el tipo no es `character_skin`
  o falta la URL. `canResolveCharacterSkinLayers` exige
  `asset_type === "character_skin"` y `url` en `body1` y `head1`.
- Fallback local offline (`__local_role_assets__`): capas
  `character/<fileKey>_<body|head>_<action>.png`, accesorio
  `accessory/<fileKey>.png`, emote `emote/<fileKey>.png` (action 1-indexada).
- Render observado en el componente pet:
  - `Ae = $({layer:"body", action:I})` (cuerpo); `lt = $({layer:"head",
    action:M})` (cabeza); `I` y `M` son estados independientes (acción de
    cuerpo y de cabeza).
  - Accesorio `Ve = Ue ? resolveAppearanceAssetDisplayUrl(...) : ""`, con
    fallback `accessory/<file>.png`; **estático** (no recibe `action`).
  - Emote/burbuja con `emote/<file>.png` fuera del stack del cuerpo.
- DOM y apilado (CSS): `div.cat-mainbox.cat-stack` (`position:relative`,
  `width/height: var(--pet-base-size, 200px)`, `z-index:2`) contiene:
  - `img.cat.cat-stack__face` (cabeza): `position:absolute; left:0; top:0;
    z-index:2`.
  - `img.cat.cat-stack__base` (cuerpo): `position:relative; z-index:2`.
  - En la plantilla `__face` va antes que `__base` y ambos comparten
    `z-index:2`, así que el cuerpo (brazos/manos) se pinta **por encima** de la
    cabeza; coincide con el `character_atlas` precompuesto (p. ej. la pata
    delante de la cara en `role_1502_1001`).
  - `img.cat.cat-stack__layer` (accesorio): `position:absolute; left:0;
    top:0; z-index:3`, con `transform: translate(...)` inline (`pn`).
  - Capa de burbujas `local-emotion-bubble-layer` en `z-index:12`.
- Tamaños CSS: `.cat` y `.cat-stack` usan `--pet-base-size` (200 px por
  defecto) y el conjunto se multiplica por `--pet-scale`
  (`--pet-scale` leído en JS con `parseFloat(getComputedStyle(...))`).
  Burbuja `.local-emotion-bubble__img` 80×80 px con animación
  `local-emotion-float-up 1s ease-out forwards` (subida de ~102 px y fade);
  el menú de emociones usa física de resorte.
- Disparadores y duraciones observados:
  - Arrastrar/dockear con `Mc(dir)`: `Sc("left")=2`, `Sc("right")=3` para el
    cuerpo; `setTimeout` a **220 ms** devuelve el cuerpo a acción `1`.
  - `Xp()` y `Tc()` fuerzan acción `1` (reset).
  - Salas: `zp`/`Ic`/`Pc` fijan `action`/`faceAction` durante **220 ms**;
    `dm()` reparte `faceAction:2` y `faceAction:1`.
  - Parpadeo de cabeza: `la = setInterval(..., 5000)` pone `M=2` y lo vuelve a
    `1` a los **250 ms**; se limpia al desmontar.
  - `pet-clap`: llama `incrementLocalClickCount()`, `mr()`, `kt()`.
  - Pulsaciones de teclado (`Fu`/`Lu`): cuentan click local y llaman
    `mr()`/`Tc()`.
  - `Mc`/`Ic`/`Pc` y el resto usan temporizadores con `clearTimeout` para no
    solapar resets; no hay interpolación de fotogramas: el cambio de PNG es
    discreto y las transiciones visuales son CSS.

### 9.2 Offsets: `offset_*` vs `my_offset_*`

- `getUserAccessoryOffset(e)` (alias `ff` en el componente pet) lee la
  **skin del personaje** (`e.character`, `character_skin`) y devuelve
  `{x: offset_x, y: offset_y}`. `getUserCharacterMyOffset(e)` (alias `sg`) lee
  la misma skin y devuelve `{x: my_offset_x, y: my_offset_y}`.
- El `transform` inline de la capa de accesorio (`pn`) usa `ff(S.userInfo)`,
  es decir, `offset_x/offset_y` de la skin del personaje, no los offsets
  propios del accesorio.
- Los campos propios del accesorio (`accessory_offset_x/y`,
  `accessory_my_offset_x/y`) y los de personaje (`character_offset_x/y`,
  `character_my_offset_x/y`) se normalizan y aplican en presets/apariencia
  (`updateUserAppearance` / `normalizePresetList`), no en el transform
  principal del render.
- En el catálogo actual de `character_skin`: `offset_*` oscila entre `-6` y
  `22` (mediana 0); `my_offset_*` entre `-6` y `0` (mediana 0). En
  `accessory` y `emote` los offsets del catálogo son `0`.
- Geometría de escritorio en main: `MAIN_PET_CONTENT_PADDING=16`,
  `MAIN_PET_DOCK_PADDING_LEFT=24`, `MAIN_PET_DOCK_CONTENT_W=200`,
  `MAIN_PET_DOCK_CONTENT_H=211`, `MAIN_PET_PEAK_HEADROOM=120`,
  `MAIN_PET_SCALE_ORIGIN_X=124`, `MAIN_PET_SCALE_ORIGIN_Y=331`,
  `MAIN_PET_DOCK_LAYOUT_W=272`, `PET_SCALE_MIN=50`, `PET_SCALE_MAX=200`,
  `PET_SCALE_DEFAULT=100`, `RANDOM_EMOTE_PROBABILITY_MAX=50`.

### 9.3 Resoluciones reales y accesorios/atlas/cofres

- PNG de `character_skin` (capa y principal), `accessory` y `emote`:
  **560×560**. Comprobado en `manifest.json` (muestras `role_1501_1001`,
  `role_1502_1001`, `accessory_1000`, emotes) y en los 14 PNG cacheados en
  `~/.cache/wuwa-tappo-any/assets` (sin commitear), todos 560×560 (rango
  ~4–53 KB; un set de 5 capas + accesorio ocupa típicamente ~150–300 KB).
- Cofres: `chest-base-{blue,gold,green,purple}` **402×402**; máscara
  `chest-base-gold-mask` **359×359**; variantes `*2` **512×512**; las
  animaciones `chest-drop-*`/`reward-btn-press` son CSS.
- Miniaturas/UI: `preview-main` **228×207**; `atlas-thumb-1..4` **110×97**;
  logos/iconos de panel y placeholders de emote en `assets/` (tamaños variados).
- `appearance_asset.json` actual: 272 `character_skin`, 135 `accessory`,
  522 `emote`; mapas de atlas con las mismas cantidades
  (`character_skin_atlas`, `accessory_atlas`, `emote_atlas`). Las entradas de
  atlas llevan `{url, height_light_id, game_role_id, offset_x, offset_y,
  my_offset_x, my_offset_y}`; `GET /api/common/atlas` aporta 929 metadatos
  (`asset_code, asset_id, asset_name, asset_type, rarity, region_code,
  role_id, series_name, star_level`) para listas/miniaturas, y
  `findAppearanceAtlasByHeightLightId` / `resolvePetAssetIdFromAppearanceId`
  enlazan apariencia y atlas. El atlas no se usa para animar el pet.
- Accesorios: 135 PNG estáticos 560×560; sin capas ni acciones; pueden ser
  universales (`role_id "0"`) o de rol. Se muestran como capa `z-index:3`
  sobre el cuerpo/cabeza con los offsets de la skin (ver 9.2).
- Cofres: apertura vía `POST /api/frontend/chests/open` (ver
  `docs/protocol.md` §9.3); recompensa con `{asset_name, asset_type,
  asset_id, rarity_type}`; el cliente descuenta `click_consume` y reproduce
  la animación CSS/PNG local, con cooldown visual por reloj de servidor.

### 9.4 Hallazgos finos de render y cofres (Bloque B)

- **Posesión y favoritos**: `quantity > 0` indica propiedad (la UI marca
  `unowned`/bloqueado en caso contrario); `is_collect` es sólo favorito
  (`/api/frontend/assets/favorites` y `/favorites/cancel`). No usar
  `is_collect` para bloquear el equipamiento.
- **Cofres**: no hay listado remoto; `left_treasure_chest` y
  `right_treasure_chest` de `user/me` son epoch ms y se comparan con
  `server_time` de `activity-config` (`max(0, ts - server_time)`). Tras abrir,
  el bundle fija además un cooldown visual local de 30 min
  (`Or = 30*6e4` desde `performance.now()`); la plantilla local usa 5 s
  (`Us() + 5e3`). Documentar ambos; sólo `POST /api/frontend/chests/open` es
  escritura real y nunca debe probarse contra el servidor real.
- **Compositor**: un único lienzo offscreen alineado a la base nativa del pet
  (560×560) compone cuerpo/cabeza/accesorio con `z-index` 2/2/3 y offsets de
  skin; las capas de resoluciones mixtas se escalan relativamente al lienzo.
  El LRU cachea el bitmap compuesto por frame lógico (idle/press/acciones) y
  la deformación física (encogimiento, offsets, rotación, zoom) se aplica al
  conjunto al dibujar. `ResolutionMode` `"native"` (100 %) / `"half"` (50 %)
  cambia sólo la resolución del compuesto; `ScaleFactor` sigue siendo zoom
  visual continuo.
- **Animación**: acciones independientes de cuerpo (`body1..3`) y cabeza
  (`head1..2`); cuerpo 2/3 (izquierda/derecha) durante 220 ms y vuelta a 1;
  parpadeo de cabeza 2 durante 250 ms cada 5000 ms; sin interpolación de
  fotogramas. Accesorio estático en z=3.

### 9.5 Fuentes `.woff2` empaquetadas (12 archivos, 58 334 176 B)

Las 12 fuentes se extrajeron del `.exe` a caché local fuera del repo
(`~/.cache/wuwa-audit/assets/assets/`). Son WOFF2 (cabecera `wOF2`, Brotli +
tablas; algunas con transformación `glyf/loca` de WOFF2 y otras con `CFF `):

| Archivo | Familia / estilo | Sabor WOFF2 | Tamaño | sFnt | Tablas | cp | Cobertura clave |
|---|---|---|---|---|---|---|---|
| `975MaruSC-Bold-iviPgHHc.woff2` | 975 圆体 Bold | TrueType (`0x10000`), glyf transform v0 | 6 225 848 B | 15 419 344 B | 17 | 44 815 | latín-1 96, CJK 20 971, hangul 11 172, kana 189; ES sí |
| `975MaruSC-Medium-CqkJPt5f.woff2` | 975 圆体 Medium | TrueType, glyf transform v0 | 7 279 428 B | 18 033 520 B | 17 | 44 815 | igual que Bold; ES sí |
| `GenSenRounded-B-BZwrY0nR.woff2` | GenSenRounded TW B | TrueType, glyf transform v0 | 6 480 560 B | 15 487 436 B | 15 | 32 781 | latín-1 96, CJK 20 945, kana 189; ES sí |
| `GenSenRounded-M-IdyG9UEk.woff2` | GenSenRounded TW M | TrueType, glyf transform v0 | 6 306 744 B | 15 340 120 B | 15 | 32 781 | igual que B; ES sí |
| `GenSenRoundedJP-B-CrIO1d5e.woff2` | GenSenRounded2 JP B | CFF (`OTTO`) | 7 942 976 B | 15 776 096 B | 15 | 27 077 | latín-1 96, CJK 20 976, kana 189, hangul 2 350; ES sí |
| `GenSenRoundedJP-M-ChVtG1bu.woff2` | GenSenRounded2 JP M | CFF (`OTTO`) | 7 746 740 B | 15 956 876 B | 15 | 27 077 | igual que B; ES sí |
| `NanumGothicBold-DhuCROc1.woff2` | NanumGothic Bold | TrueType, glyf transform v0 | 1 827 508 B | 4 288 208 B | 15 | 17 666 | hangul 11 172, CJK 4 620, kana 171, latín-1 78; ES sí |
| `NanumGothicExtraBold-BLf8lYnQ.woff2` | NanumGothic ExtraBold | TrueType, glyf transform v0 | 1 688 760 B | 4 171 004 B | 15 | 17 666 | igual que Bold; ES sí |
| `Prompt-Bold-DMiQg2kd.woff2` | Prompt Bold | TrueType, glyf transform v0 | 50 520 B | 173 640 B | 17 | 725 | latín-1 95, tailandés 87; ES sí |
| `Prompt-Medium-2sUdh2as.woff2` | Prompt Medium | TrueType, glyf transform v0 | 49 380 B | 171 288 B | 17 | 725 | igual que Bold; ES sí |
| `SourceHanSansCN-Bold-B8C3iFQp.woff2` | Source Han Sans CN Bold | CFF (`OTTO`) | 6 475 624 B | 8 608 160 B | 15 | 30 789 | latín-1 96, CJK 20 945, kana 189; ES sí |
| `SourceHanSansCN-Medium-nCy0uXL7.woff2` | Source Han Sans CN Medium | CFF (`OTTO`) | 6 260 088 B | 8 390 124 B | 15 | 30 789 | igual que Bold; ES sí |

- Las 12 cubren español (`áéíóúüñÁÉÍÓÚÜÑ¿¡`) y latín básico. `975MaruSC` y
  `GenSenRounded` cubren CJK + kana; `GenSenRoundedJP` añade hangul básico;
  `SourceHanSansCN` cubre CJK/kana sin hangul; `NanumGothic` cubre hangul;
  `Prompt` cubre tailandés + latino.
- El CSS `index-DgN7tvXV.css` declara 12 `@font-face` con familias
  `975MaruSC`, `975MaruSC-Bold`, `SourceHanSansCN-Medium/Bold`,
  `GenSenRounded-M/B`, `GenSenRoundedJP-M/B`, `NanumGothic-ExtraBold/Bold`,
  `Prompt-Medium/Bold`, y asigna `--font-main`/`--font-bold` por locale
  (p. ej. `locale-zh` → `975MaruSC`; `locale-tw` → `SourceHanSansCN`).
- Viabilidad Go puro: `go.mod` ya incluye `github.com/andybalholm/brotli`
  v1.2.0. El contenedor WOFF2 (cabecera, directorio de tablas, `cmap`/`name`)
  es parseable sin CGO; las 4 fuentes CFF sólo requieren descomprimir Brotli y
  reensamblar tablas; las 8 TrueType usan la transformación `glyf/loca` de
  WOFF2 y requieren reconstruir glifos (más complejo) o usar fallback del
  sistema. No se usaron fuentes del sistema para esta auditoría. Decidir en
  Bloque C si se implementa el decodificador WOFF2→TTF en Go puro o se
  mantiene fallback.

### 9.5b Subconjunto latino ES/EN implementado (`internal/fontsubset`)

- **Fuente usada para ES/EN**: `.locale-en,.locale-fr,.locale-de,.locale-es,
  .locale-pt` del CSS asignan `--font-main: "GenSenRounded-M"` y
  `--font-bold: "GenSenRounded-B"`. Se usa `GenSenRounded-M` (Regular).
  - Familia: `GenSenRounded TW M` (`GenSenRoundedTW-M`), versión 1.501.
  - Formato WOFF2: sabor TrueType `0x00010000`, `glyf`/`loca` WOFF2 transform
    v0, 15 tablas, 33 955 glifos, `unitsPerEm` 1000.
  - Licencia declarada en la propia fuente (`name` ID 13/14): SIL Open Font
    License 1.1 (OFL). No se copia la fuente al repo: se transforma en
    tiempo de ejecución desde el archivo aportado por el usuario.
  - Sin `fpgm`/`prep`/`cvt ` y 0 glifos con instrucciones: quitar el hinting
    en el subconjunto no pierde nada.
- **Implementación Go pura** (`internal/fontsubset`):
  - Descompresión Brotli (`andybalholm/brotli`) y directorio WOFF2 con
    `Base128` y tags conocidos.
  - Reconstrucción del transform `glyf`/`loca` (sub-streams `nContour`,
    `nPoints` 255UInt16, flags de triplete, instrucciones, bbox y overlap
    bitmap) y escritura de `glyf`/`loca` estándar con `indexFormat` de la
    cabecera.
  - Subsetting: se conservan sólo los glifos mapeados por `cmap` (formatos 4
    y 12) para ES/EN (`LatinRunes`: ASCII imprimible, `¡¿áéíóúüñ` y
    mayúsculas, `·×✓—…°€`), los compuestos se expanden a contornos simples y
    se reempaqueta un sfnt con `cmap`, `glyf`, `head`, `hhea`, `hmtx`, `loca`,
    `maxp`, `name`, `OS/2` y `post` 3.0 (sin hinting).
  - Resultado real con `GenSenRounded-M`: **16 336 B** (6 306 744 B WOFF2),
    119 glifos, 118/118 runes ES/EN/UI presentes; validado con fontTools
    (bbox coherente en todos los glifos, `loca` larga, `post` 3.0).
- **Integración**: `extract-assets -extract-latin-font` genera
  `<assetsDir>/fonts/app-font.ttf`; combinado con `-skip-fonts` convierte el
  `.woff2` latino al vuelo desde el stream (no se guarda ningún `.woff2`) y
  omite el resto de fuentes. `mobile.FontPath()` devuelve la ruta si existe o
  `""` para que Android use la fuente del sistema. `Fonts.kt` ya busca
  `.ttf` en `filesDir`/`cacheDir` con fallback.


### 9.6 Plan de Bloques B y C (resumen)

- **Bloque B (Go puro)**:
  - `internal/api` / `internal/core`: `80013` como rechazo silencioso sin
    perder pendientes; reintento a 30 s sólo si la revisión no cambió; `cr`
    absoluto y sin lotes; revisión de ACK obsoletos; `applyChestClickConsume`
    y `spendClickCount` para el total reportado/UI.
  - `internal/pet` + `mobile/`: render de capas reales `body1..3`/`head1..2`
    con acciones independientes y disparadores 220/250/5000 ms; compositor de
    malla unificada pet + accesorio con offsets de skin; toggle de resolución
    nativa/mitad.
  - `internal/assetcache`: resolución de capas/atlas presets y emotes bajo
    demanda con caché en disco; nunca tokens/cookies en el cliente de assets.
- **Bloque C (Android shell mínimo + Go puro)**:
  - Pinch en overlay temporal `MATCH_PARENT` (un dedo dentro y otro fuera),
    minimizar a burbuja y restaurar.
  - Selector de personajes/accesorios/emotes/cofres y cooldown visual.
  - Toque global opcional: `ACTION_OUTSIDE` sin permisos extra y modo global
    experimental sin root vía `AccessibilityService` (sólo contador de
    toques); Android nunca usa `evdev`.
  - Fuente personalizada si es viable: evaluar WOFF2→TTF en Go puro
    (empezando por CFF o glifos TrueType) o fallback a fuentes del sistema.

### 9.5c Revisión de nitidez y rendimiento del compuesto (Bloque D, Paso 3)

- `Compose` reduce capas con filtro de caja ponderado por alfa (no
  nearest-neighbor), así que una capa 560×560 compuesta a 280×280 (modo
  `half`) o al lienzo base conserva detalle en vez de producir dientes.
- El fallback sin catálogo usa el PNG completo (560×560), no el recorte al
  bbox que sí usa el render legacy: el lienzo base no se encoge.
- Las dimensiones del compuesto no dependen de `ScaleFactor`: `native` es
  560×560 y `half` 280×280 para una skin de 560×560; `ScaleFactor` sólo escala
  al dibujar en Android (`base × ScaleFactor`, con mínimo 1 px).
- El catálogo `appearance_asset.json` se parsea una sola vez por proceso y
  `Root` (caché compartida en `internal/assetcache`); el índice de nombres del
  BYO-EXE también se construye una vez.

### 9.7 Cofres y burbuja: PNG, composición y animación (código original)

Revisado en el bundle web de la app (`assets/index-DgN7tvXV.css`,
`assets/index-0FdLwWnc.js`, `assets/index-Cacuf2dR.js` y
`assets/switchDisplayMonitor-BXKWguTn.js`). Todos los PNG viven en origen en
`/src/assets/img/<nombre>.png` y Vite los emite como
`assets/<nombre>-<hash>.png`; los menores de ~4 KB se inlinean como
`data:image/png;base64,...` dentro de `index-0FdLwWnc.js`. Nada de esto se
guarda en el repo.

#### 9.7.1 Inventario exacto de PNG de cofres

Bases (402×402, las del popup principal), bases alternativas (512×512, solo
`synthesis-success`), máscaras y efectos; datos tomados de `manifest.json` de
la copia truncada salvo donde se indica.

| Recurso origen | Archivo emitido / hash Vite | Dim. | Bytes | Uso |
|---|---|---|---|---|
| `chest-base-green.png` | `assets/chest-base-green-Cjinxc87.png` | 402×402* | —* | Base nivel 1 (`common`), popular |
| `chest-base-green2.png` | `assets/chest-base-green2-B7rOx7lH.png` | 512×512 | 12 662 | Base nivel 1 en síntesis |
| `chest-base-blue.png` | `assets/chest-base-blue-C9khToQ6.png` | 402×402 | 22 404 | Base nivel 2 (`uncommon`), popular |
| `chest-base-blue2.png` | `assets/chest-base-blue2-C5fw8WJ5.png` | 512×512 | 12 412 | Base nivel 2 en síntesis |
| `chest-base-purple.png` | `assets/chest-base-purple-B-cxm8kC.png` | 402×402 | 21 319 | Base nivel 3 (`rare`), popular |
| `chest-base-purple2.png` | `assets/chest-base-purple2-B_oZ4Zmn.png` | 512×512 | 12 251 | Base nivel 3 en síntesis |
| `chest-base-gold.png` | `assets/chest-base-gold-BKP4rDVz.png` | 402×402 | 46 965 | Base nivel 4 (`epic`), popular |
| `chest-base-gold2.png` | `assets/chest-base-gold2-CkeOQBEG.png` | 512×512 | 42 619 | Base nivel 4 en síntesis |
| `chest-base-mask.png` | `assets/chest-base-mask-BiegO2aN.png` | 402×402 | 8 938 | `mask-image` del premio (`.prize-layer`) |
| `chest-base-mask2.png` | `assets/chest-base-mask2-BqJrBxMz.png` | 402×402 | 8 392 | `mask-image` del icono de tipo (`.icon-layer`) |
| `chest-base-gold-mask.png` | `assets/chest-base-gold-mask-CPxqQ0gi.png` | 359×359 | 12 936 | Solo en `uiImageUrlMap`/precarga; sin uso en CSS ni plantillas |
| `green-star.png` | `assets/green-star-p7C4YQNP.png` | 209×157* | —* | Estrellas nivel 1 (referenciado en JS) |
| `blue-star.png` | `assets/blue-star-_bFKRIjT.png` | 209×157 | 9 058 | Estrellas nivel 2 |
| `purple-star.png` | `assets/purple-star-Bt6MA_zB.png` | 209×157 | 10 631 | Estrellas nivel 3 |
| `gold-star.png` | `assets/gold-star-Dl994PIs.png` | 209×157 | 15 754 | Estrellas nivel 4 |
| `purple-ray.png` | `assets/purple-ray-C1PmrCvF.png` | 120×120 | 20 583 | Rayos giratorios nivel 3 |
| `gold-ray.png` | `assets/gold-ray-CSyzYeGB.png` | 120×120 | 20 837 | Rayos giratorios nivel 4 |
| `ribbons-blue.png` | `assets/ribbons-blue-DkxlWDHD.png` | 690×361 | 36 720 | Cintas nivel 2 |
| `ribbons-purple.png` | `assets/ribbons-purple-TsMgf6e5.png` | 690×361 | 7 756 | Cintas nivel 3 |
| `ribbons-gold.png` | `assets/ribbons-gold-BMkqBO3j.png` | 690×361 | 7 873 | Cintas nivel 4 |

\* `chest-base-green-Cjinxc87.png` (402×402 en el inventario oficial) y
`green-star-p7C4YQNP.png` no están en `wuwa-app.exe` (app truncada de 66 MB,
SHA `0d757ea7…`); se deducen del CSS/JS y del `assets-inventory.md` completo.
El resto sí está en el `manifest.json` local (105 assets). Los 11 `chest-*`
del inventario completo suman 222 915 B.

`uiImageUrlMap` (156 entradas en `index-0FdLwWnc.js`) mapea cada
`/src/assets/img/*.png` a su binding `__vite_glob_0_N`; `chest-base-*` son
`__vite_glob_0_13..0_23` y `bubble.png` es `__vite_glob_0_12`.
`preloadAppUiImages()` precarga todos los valores con concurrencia 8 y
timeout de 4 s (`UI_IMAGE_PRELOAD_TIMEOUT_MS=4e3`).

#### 9.7.2 Mapeo rareza → nivel → assets y plantilla DOM

- `normalizeBagRarity(rarity)` y `chestDropLevel` (`index-0FdLwWnc.js`):
  `common→1`, `uncommon→2`, `rare→3`, `epic→4`, desconocido→1.
- `chestDropFxUrlsForLevel`: nivel 1 `[baseGreen, greenStar]`; nivel 2
  `[baseBlue, blueStar, ribbonsBlue]`; nivel 3 `[basePurple, purpleStar,
  ribbonsPurple, purpleRay]`; nivel 4 `[baseGold, goldRay, goldStar,
  ribbonsGold]`.
- `ChestDropMotion` (`switchDisplayMonitor-BXKWguTn.js`) recibe
  `prizeSrc, rarity, assetType, label, isDuplicate, mode ("drop"|"pop"),
  autoplay, playing, shown, persist`; calcula `level-1..4`, rareza
  `chest-reward-popup--{common,uncommon,rare,epic}`, tipo
  `chest-reward-popup--{asset_type}` y añade `active`, `playing`, `shown`,
  `settled`, `chest-drop-motion--pop`.
- Estructura: `.chest-drop-motion-root.chest-reward-popup.chest-drop-motion`
  → `.drop-group` con `.quality-layer` (`purple-rays`/`gold-rays` + `.ray-spin`,
  `*-stars` con `.star-piece`, `*-ribbons` con `.ribbon-piece`), cuatro
  `.base-layer.base-{green,blue,purple,gold}` (solo se ve la del nivel),
  `.prize-layer > img.prize-image`, `.icon-layer`, y
  `.chest-reward-popup__label` (clase `--new-type` si no es duplicado y el
  tipo es `character_skin[_atlas]`/`accessory[_atlas]`/`emote[_atlas]`).
- El premio llega de `POST /api/frontend/chests/open`:
  `{asset_id, asset_name, asset_type, rarity_type}`; `resolveChestRewardImageUrl`
  (`resolveBagAppearanceImageUrl`) construye la URL del PNG de apariencia
  (catálogo/atlas o `bagAppearanceAssetPath` como fallback). En la cola de
  recompensas de `index-Cacuf2dR.js`, cada entrada se añade con `shown:false`,
  pasa a `shown:true` a los **2500 ms** (`CHEST_DROP_PLAY_MS`) y se retira a
  los **3000 ms** (`CHEST_DROP_PLAY_MS + CHEST_DROP_FADE_MS`); la precarga de
  efectos (`preloadChestDropMotionAssets`) usa timeout de **2000 ms**
  (`CHEST_DROP_PRELOAD_MS`).

#### 9.7.3 Geometría y animación CSS

- Contenedor de popups en la ventana: `.chest-reward-popup-layer`
  (`position:absolute; width:180px; height:200px; top:0; right:0;
  z-index:13; pointer-events:none`), con el popup escalado a `0.9` desde
  `center top`. El popup base mide 260×260 y se centra horizontalmente
  (`left:50%; margin-left:-130px; top:-180px`).
- `.drop-group` ocupa `left/top:14.2857%` y `71.4286%` de tamaño (≈
  1/7 de margen, 5/7 de caja). `.base-layer` y `.prize-layer` van en
  `left/top:18.4417%` y `62.77%`; `.prize-layer` usa
  `mask-image: url(chest-base-mask-*.png)` con `img` al 110 % y
  `object-fit:cover`; `.icon-layer` usa `mask-image:
  url(chest-base-mask2-*.png)` y un `::after` de 28×28 con icono PNG inline
  según tipo (`emote`/`accessory`/`character_skin`) y color `#fef6dd`.
  Estrellas: `left:4.1667%; top:17.5%; width:91.7575%; height:68.3333%`.
  Rayos: `left/top:-5%; width/height:110%`. Cintas: `inset:0;
  transform-origin:50% 80%`, `img` al `height:56.425%` con offsets propios.
- Colores del label por rareza: `common #cfe6ba`, `uncommon #bac9e6`,
  `rare #eec2e6`, `epic #f9998c`; tamaño 17 px (22 px en `--new-type`).
- `playing` dispara: `chest-drop-group-in .7s cubic-bezier(.16,.72,.28,1)` en
  `.drop-group` (o `chest-drop-group-pop` si `mode=pop`); `base-land .56s` y
  `prize-lift .56s` (o `prize-pop`) con retardo `.2s`;
  `gold-ray-reveal .48s ease-out .08s`; piezas (`star`/`ribbon`) `.8s`
  retardo `.2s` con rebote `cubic-bezier(.16,.72,.28,1)`; label
  `chest-reward-label-in .45s .2s`. En `level-3/4` los rayos giran
  indefinidamente con `chest-drop-gold-ray-spin 3.2s linear .08s infinite`.
  `prefers-reduced-motion: reduce` reduce todas esas animaciones a
  `0.01ms` y una iteración.
- `settled`/`shown` dejan el grupo visible (`opacity:1; translateY(0)`),
  ocultan las piezas y muestran el label.
- Las variantes `*2` (512×512) sustituyen la base solo dentro de
  `.synthesis-main .synthesis-success` (popup de síntesis); el resto de
  contextos usa las bases de 402×402. `chest-base-gold-mask` no aparece en
  ninguna regla ni plantilla.

#### 9.7.4 `bubble.png` y `RewardCountdownBubble`

- `bubble.png` (origen `/src/assets/img/bubble.png`) mide **196×99**, pesa
  **3 658 B** (SHA-256 del PNG decodificado
  `3d18a535fd87c8221eb239fcadd14f81921eb10a6b7b2192ae32ba6fc25a4f00`) y
  Vite lo inlinea como `data:image/png;base64,…` en `__vite_glob_0_12`
  (`uiImageUrlMap["/src/assets/img/bubble.png"]`). La misma cadena base64 se
  duplica como constante `If` en `index-Cacuf2dR.js`.
- Se usa en el componente `RewardCountdownBubble` (props `progress` 0..1 y
  `text`): dos `<svg viewBox="-8 -10 212 119">` con `<image x="0" y="0"
  width="196" height="99" href=If>`; el segundo aplica alfa filtro/máscara
  (`feColorMatrix` + `feComposite`/`<mask>`) para el relleno de progreso y
  dibuja la barra `reward-countdown__bar` (`pathLength=100`, `stroke-dasharray:
  calc(var(--progress) * 100) 100`, transición `.9s linear`) más el texto
  centrado `mm:ss`. CSS: `.reward-countdown` con `--scale:.3` y tamaño
  `calc(212px * var(--scale))`; texto `#8e5e43`.
- Se muestra en los anclajes del cofre (`reward-anchor--left/right`) cuando
  el cofre no está listo (en lugar del botón `reward-btn`), con
  `progress = remaining / cooldown` (`zc(e,t)`) y texto `Kc(ceil(restante/1000))`
  cuando hay sesión iniciada. El resto del cofre (`left_treasure_chest`,
  `right_treasure_chest`) y el cooldown visual local de 30 min ya están en
  9.4.
- No confundir con las burbujas de emote: `.local-emotion-bubble-layer`
  (z-index 12) contiene `.local-emotion-bubble` con
  `.local-emotion-bubble__img` de 80×80 px; su `src` es el PNG del emote del
  catálogo (`emote/<fileKey>.png`), no `bubble.png`.
