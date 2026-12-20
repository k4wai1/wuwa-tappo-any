# Protocolo — Wuwa Tappo 1.0.6 (Global)

Contrato extraído por ingeniería inversa del instalador oficial
`WuwaTappo-global_1.0.6_x64-setup.exe`. **Nada de lo que no esté aquí debe
inventarse en `internal/api`.** Las secciones marcadas como *inferido* o
*pendiente* necesitan validación antes de implementarse.

## 1. Artefacto analizado

- URL oficial: `https://wutheringwaves-wuwatappo.kurogames-global.com/app/913ef0c2-3449-4d82-89cd-cd345f3e749b/WuwaTappo-global_1.0.6_x64-setup.exe`
- Página de descarga: `https://download-wutheringwaves-wuwatappo.kurogames-global.com/download/en/`
- SHA-256 del instalador:
  `ed5ea0871b1fca6cc86d41d7fe7e1e85fc7083cb937873669d212754e65ad72c`
- El instalador es un shell Tauri (Java/WebView) que embebe un hijo NSIS
  (`NullsoftInst`, LZMA sólido) tras el marcador `ENDWUWAPAYLOAD`.
- El hijo NSIS contiene un único ejecutable de aplicación (`$_21_`, PE32+
  x64, ~64 MB, Tauri v2 con Rust + Vue/Vite) y plugins NSIS.
- SHA-256 de la app completa extraída del instalador (`$_21_`, 79 197 408
  bytes, 131 assets):
  `d1a05e6a37b8584ea915278e5cd82e1f8608c8abc67b81e1f18c259043d1d696`
- SHA-256 de la app truncada de referencia (`wuwa-app.exe`, 66 691 072 bytes,
  115 assets completos):
  `0d757ea7c80d801fb60ec6024da08c40bd40df8f6a627d91d116da35e0f35ac7`
- Nota: el instalador declara en su manifiesto interno
  `{"region":"global","version":"1.0.6","arch":"x64","manufacturer":"kuro",
  "sha256":"4ce6c38c...","main_binary_sha256":"44aa0f59..."}`. No coincide con
  el hash de `$_21_` extraído; probablemente identifica el paquete/actualizador.
  Verificar antes de usarlo como comprobación de integridad.

### Notas de extracción (repetibles, sin subir artefactos al repo)

1. Descargar el instalador a un directorio fuera del repo (p. ej. `~/wuwa-re/`).
2. Buscar `ENDWUWAPAYLOAD` en el PE exterior; justo después empieza un PE i386
   con sección `.ndata` (el stub NSIS) en el offset `0x415bca7` de esta build.
   Recortar desde ahí hasta el final del archivo.
3. `7z x` sobre ese PE hijo extrae `$_21_` (la app) y `$PLUGINSDIR/`.
4. La app Tauri v2 guarda sus assets del frontend comprimidos con Brotli en
   `.rdata`. En la app completa una tabla final de fat pointers
   (`[u64 ptr][u32 len][u32 pad]`, 16 B por entrada, alternando ruta y stream)
   enumera las 131 parejas `[ruta ASCII][stream Brotli]`; el extractor la usa
   como vía principal y recurre a escaneo secuencial si la app está truncada.
   El resultado se escribe en el directorio XDG local con `manifest.json`.
5. Los JS relevantes son `assets/index-0FdLwWnc.js` (API, auth, clicks, config),
   `assets/index-Cacuf2dR.js` (Socket.IO, salas, sync de clicks) y
   `assets/login-B2dzVNZs.js` (UI de login).
6. No commitear `.exe`, volcados ni assets extraídos (`.gitignore` ya los cubre).

## 2. Hosts y descubrimiento

Confirmado en el bundle JS y en los strings del binario Rust:

| Uso | URL |
|---|---|
| API base (`ApiHost`, GLOBAL) | `https://api-wutheringwaves-wuwatappo.kurogames-global.com` |
| WebSocket (mismo host, path `/socket.io`) | `https://api-wutheringwaves-wuwatappo.kurogames-global.com` |
| Assets / host fijo de respaldo | `https://wutheringwaves-wuwatappo.kurogames-global.com` |
| SDK web Kuro | `//pro-cdn-sdk.kurogame.com/pro/web-sdk/1.x/kr-sdk.js` |
| Log de SDK (analítica, opcional) | `https://mp-gb-sdklog.kurogames.net/` |
| Logins web / descarga | `https://login-wutheringwaves-wuwatappo.kurogames-global.com/login/`, `https://download-wutheringwaves-wuwatappo.kurogames-global.com/download/` |

Descubrimiento de host de assets (confirmado en vivo, 1.0.6):

1. `GET {ApiHost}/api/common/activity-config` (sin auth) →
   `data: {server_time, assets_host, assets_json_ts}`. En 1.0.6 el host viaja
   en `assets_host`; `build_config` no aparece (el bundle conserva el fallback).
2. `GET {assets_host}/app/json-host/latest-global_host.json` →
   `{url}` que apunta a `{assets_host}/app/version-json/latest-global.json?t=<epoch_s>`.
3. `GET {assets_host}/app/json-host/appearance_asset_host.json` →
   `{url}` que apunta a `{assets_host}/app/asset-json/appearance_asset.json?t=<epoch_s>`.
4. Los PNG del catálogo se piden a `{assets_host}/{url_del_catalogo}` (la URL ya
   incluye `?v=<ts>`); no requieren auth, cookies ni firma.
5. Catálogos auxiliares para `GET {assets_host}`:
   `/app/oss-notice-json/oss-notice.dictionary.json`,
   `/app/filter/filter-order.json`, y `dict_host.json` (solo si la UI los usa).

## 3. Convenciones HTTP

- Base: `ApiHost` (sin barra final). Timeout del cliente original: 10 s.
- Peticiones y respuestas JSON. Cabeceras observadas:
  - `Accept: application/json`, `Content-Type: application/json`
  - `Authorization: Bearer <infoToken>` en endpoints autenticados (el frontend
    lo añade a toda petición si existe la cookie `kuro_infoToken`; los
    endpoints `/api/frontend/*` fallan en cliente con código 10002 si falta).
  - `X-BLM-FRID: <uuid v4 aleatorio por petición>` (trazabilidad).
  - `X-BLM-CID`: se envía el valor guardado en `localStorage["KURO_YCK_REQ_CID"]`
    (o cadena vacía); se rellena con la cabecera de respuesta `x-request-id`.
  - `x-request-id` de respuesta se usa como `request_id` de traza.
- Sobre de respuesta: `{ "code": <int>, "message": "<str>", "request_id": "<str>", "data": {...} }`
  (algunos endpoints usan `result` en lugar de `data`).
- `code` 0 y 200 son éxito. Códigos de sesión inválida: 10002, 10003, 10024
  (limpiar token). HTTP 401/403 se mapean a 10002/10003.
- HTTP 601 se trata como mantenimiento (respuesta de aviso).
- El frontend no reintenta salvo configuración marcada `reload`; no hay firma
  HMAC ni cabecera `signature` en las peticiones observadas (`signature` solo
  aparece como nombre de campo/cookie en strings genéricos; *confirmar con
  tráfico real antes de asumir*).

## 4. Endpoints confirmados

Rutas relativas a `ApiHost`. `Auth` = requiere `Authorization: Bearer`.

### Autenticación

| Método | Ruta | Cuerpo | Respuesta (`data`) | Notas |
|---|---|---|---|---|
| POST | `/api/auth/login` | `{cuid, puid, channelId, userid, cname, accessToken, source, playerId, serverId, is_domestic}` | `{token, expire_time}` | Login global tras SDK. `source` observado: `"sdk"`; `is_domestic: 0`. `expire_time` se guarda en cookie `kuro_lastLoginTime` (epoch s o ms; el parser acepta ambos) |
| POST | `/api/auth/uid-send-code` | `{playerId}` (número, `Number(UID)`) | pendiente (sin uso en JS al responder) | Envío de código por UID |
| POST | `/api/auth/uid-login` | `{playerId, code}` (ambos números, `Number(...)`) | `{token, expire_time}` (*inferido*: el handler pasa la respuesta por `afterLogin`, que llama `applyAuthTokens(response.data)` esperando `token` y `expire_time`) | Login por UID + código |
| POST | `/api/auth/player/query` | `{cuid, is_domestic, accessToken, cname}` | `{cuid, channelId, items:[{playerId, serverId}]}` | Usado para selección de rol tras SDK |
| GET | `/api/frontend/user/renew-token` | — | `{expire_at_ms}` | Auth. Devuelve el mismo token con nueva expiración (el frontend conserva la cookie `infoToken`) |
| POST | `/api/frontend/user/logout` | `{click_num}` | pendiente | Auth. Envía el total bruto de clicks antes de cerrar sesión |

Renovación de token (confirmado en JS):

- Umbral: renovar si quedan menos de 2880 min (48 h) para expirar.
- Sondeo periódico cada 3600 s (1 h) y antes de cada petición si toca.
- `renew-token` devuelve `data.expire_at_ms` (entero en ms). El token no cambia;
  el cliente conserva la cookie `infoToken` y actualiza `lastLoginTime` con ese
  valor. Si `expire_at_ms` no es un entero positivo válido se ignora.
- Si `renew-token` devuelve 10002/10003 se propaga el error de sesión (10024
  también se trata como sesión caducada en `restartOverseasLoginOnAuthError`).

Login web global (confirmado en bundle + página de login):

- Página: `https://login-wutheringwaves-wuwatappo.kurogames-global.com/login/`
  con query `state=<aleatorio>`, `scheme=wuwa-buddy`, `lang=<locale>`.
- La página carga `KrSDK` con `gameId=G153`, `channelId=173` y al completar
  el login redirige a `wuwa-buddy://auth/callback?state=...&access_token=...&cuid=...&puid=...&userId=...&userName=...`.
- El callback exige `state` igual al generado y `access_token` (alias `token`).
  `code` sin `access_token` no se soporta. `cuid` es obligatorio; `puid`
  (default `cuid`), `userId`/`user_id` (default `cuid`) y
  `userName`/`user_name` (default vacío) son opcionales.
- El state pendiente es de un solo uso y expira a los 15 min (900 s, igual que
  `PENDING_TTL_MS` en el bundle).
- Con `{cuid, accessToken, userName}` se llama `POST /api/auth/player/query`
  con `is_domestic: 0`; `channelId` y `items[0].{playerId,serverId}` salen de
  la respuesta. Después `POST /api/auth/login` con `source: "sdk"`,
  `is_domestic: 0`, `puid` (o `cuid`), `userid` (o `userName`/`cuid`),
  `cname` y `accessToken`.
- `uid-send-code` devolvió en pruebas reales `10023 Third-party API call
  failed`; el flujo global real es el login web (pasarela Kuro).

Login SDK (confirmado en JS):

- `Login(cuid, puid, channelId, userid, cname, accessToken, source, playerId,
  serverId, is_domestic)`: `cuid` y `puid` vienen del SDK (en overseas `puid`
  suele ser `cuid`), `userid` es `sdk_openid`/`userId`/`cuid`, `cname` es el
  nombre de usuario, `accessToken` es `token` del SDK, `source` es `"sdk"`,
  `is_domestic` es `1` (CN) o `0` (GLOBAL), `channelId`/`playerId`/`serverId`
  salen de `player/query` (`items[0]`).
- `afterLogin(response)` llama `applyAuthTokens(response.data)` y luego
  `applyUserInfoFromApi()` (`user/me`); `expire_time` se parsea aceptando
  segundos (`< 1e12`) o milisegundos.

### Usuario y actividad

| Método | Ruta | Cuerpo | Respuesta (`data`) | Notas |
|---|---|---|---|---|
| GET | `/api/frontend/user/me` | — | objeto usuario | Auth. Campos usados: `cuid`, `nickname`, `player_type`, `total_click_count`, `total_click_consume`, `room_no`, `character`, `accessory`, `emote`, `role_id` |
| GET | `/api/common/activity-config` | — | `{server_time, assets_host, assets_json_ts}` | Sin auth. `assets_host` es la base del catálogo de assets; también se usa como healthcheck |
| GET | `/api/common/atlas` | — | array de 929 entradas `{asset_id, asset_name, asset_code, asset_type, star_level, rarity, region_code, series_name}` | Sin auth. `asset_type`: `character_skin_atlas` (272), `accessory_atlas` (135), `emote_atlas` (522) |
| PUT | `/api/frontend/user/me/appearance` | `{character_asset_id, accessory_asset_id, emote_asset_ids}` | pendiente | Auth. Solo PUT (GET devuelve 405) |
| POST | `/api/frontend/chests/open` | `{place, click_num}` | pendiente | Auth. Consume clicks |
| POST | `/api/frontend/bags/list` | objeto | lista | Auth. Solo POST (GET devuelve 405) |
| GET/POST/PUT/DELETE | `/api/frontend/presets` | `{character_asset_id, accessory_asset_id, emote_asset_ids, ...}` / `{preset_id}` | GET devuelve array de presets | Auth |
| POST | `/api/frontend/assets/favorites` | `{asset_id}` | pendiente | Auth |
| POST | `/api/frontend/assets/favorites/cancel` | `{asset_id}` | pendiente | Auth |
| POST | `/api/frontend/assets/synthesis` | `{asset_ids}` | pendiente | Auth |
| POST | `/api/frontend/assets/synthesis/same-level` | `{asset_ids}` | pendiente | Auth |
| POST | `/api/frontend/redeems/use` | `{code}` | pendiente | Auth |
| POST | `/api/frontend/rooms` | objeto | pendiente | Auth |
| POST | `/api/frontend/rooms/join` | `{room_no}` | pendiente | Auth |
| POST | `/api/frontend/rooms/random-join` | `{}` | pendiente | Auth |
| POST | `/api/frontend/rooms/public` | `{room_no, is_public}` | pendiente | Auth |

> Los endpoints de salas/backend se usan junto a eventos Socket.IO (`rc`, `rl`,
> etc.); su forma exacta no es necesaria para el contador/sync inicial.
>
> Verificado en vivo (solo lectura): `GET /api/frontend/user/me` sin token
> devuelve 401; `GET /api/frontend/report/config` devuelve 404 (la ruta del
> bundle no está expuesta en 1.0.6); `PUT /api/frontend/user/me/appearance`
> existe y valida parámetros (código 10001 con cuerpo vacío).

### Catálogo de assets (`appearance_asset.json`)

`GET {assets_host}/app/asset-json/appearance_asset.json?t=<ts>` devuelve un
objeto con seis mapas indexados por ID de apariencia:

| Mapa | Entradas | Ruta de cada `url` |
|---|---|---|
| `character_skin` | 272 | `character/<uuid>.png?v=<ts>` (+ capas `body1..3`, `head1..2`) |
| `accessory` | 135 | `accessory/<uuid>.png?v=<ts>` |
| `emote` | 522 | `emote/<uuid>.png?v=<ts>` |
| `character_skin_atlas` | 272 | `character_atlas/<uuid>.png?v=<ts>` |
| `accessory_atlas` | 135 | `accessory_atlas/<uuid>.png?v=<ts>` |
| `emote_atlas` | 522 | `emote_atlas/<uuid>.png?v=<ts>` |

Entrada de `character_skin`: `{game_role_id, url, offset_x, offset_y,
my_offset_x, my_offset_y, body1, body2, body3, head1, head2}`, donde cada capa
es `{url, offset_x, offset_y, my_offset_x, my_offset_y}`. El resto de mapas
son `{game_role_id|height_light_id, url, offset_*}`. Las URLs de assets no
llevan firma ni token: son PNG públicos con caché por `?v=<ts>`.

### Actualizador (`latest-global.json`)

`GET {assets_host}/app/version-json/latest-global.json?t=<epoch_s>` devuelve:

- `version` (p. ej. `"1.0.6"`), `pub_date` (ISO 8601), `notes` (mapa por
  idioma: `zh`, `tw`, `en`, `jp`, `kr`, `de`, `es`, `fr`, `pt-br`, `th`),
  `force_manual_download`, `min_ota_client_version`.
- `platforms["windows-x86_64"] = {url, signature}`: `url` es el instalador
  (`{assets_host}/app/<uuid>/WuwaTappo-global_<version>_x64-setup.exe`) y
  `signature` la firma Tauri del paquete. El updater no descarga assets del
  catálogo: solo el instalador completo cuando hay versión nueva.

## 5. Sincronización de clicks (contrato real)

El contador **no usa un endpoint HTTP por tap**. El frontend:

1. Suma clicks localmente (`localClickCount`) y los persiste en disco vía
   comandos Tauri (`load_key_press_count` / `save_key_press_count`; store
   `kuro-mc-keypress-store-v1`, entorno `global-global-prod`). En Linux/Go se
   puede replicar con un contador local + archivo de estado.
2. Calcula el **total bruto** a reportar:
   `gross = user.total_click_count + localClickCount` (con reglas adicionales
   de cuenta acumulada entre logins: `load_cumulative_click_count`,
   `resolveFinalGrossAfterLogin`, archivo de reset; ver JS si se necesita
   paridad exacta). Fórmulas confirmadas en `resolveClickReportGrossTotal` y
   `restoreCumulativeClickAfterLogin`:
   - `localClickCount` se hidrata con `max(store local, load_key_press_count)`.
   - `gross = clamp(total_click_count + localClickCount)`.
   - Tras login, si la cuenta acumulada pertenece al mismo `cuid`:
     `gross = max(total_click_count, acumulado, total_click_count + local)`;
     si es de otra cuenta: `gross = max(total_click_count, local)`.
   - La UI muestra `total_click_count - total_click_consume - serverClickSpend + localClickCount`
     (los clicks gastados en cofres se descuentan visualmente, pero el `num`
     del reporte es el bruto `total_click_count + localClickCount`).
3. Abre Socket.IO 4.x contra `{ApiHost}` con:
   - `path: "/socket.io"`, `transports: ["websocket"]`, `upgrade: false`
   - `query: { token: <infoToken>, rm: <room_no o user id> }`. Confirmado en el
     bundle: si `room_no` está vacío, `rm` es `String(userInfo.id)` (el entero
     `data.id` de `user/me`, p. ej. `62404`), no el `cuid`; si hay sala, es
     `room_no`. El servidor aceptó `cr` con `rm=<cuid>` y actualizó
     `total_click_count`, pero el cliente Go usa el `id` para paridad.
   - `forceNew: true`, `timeout: 10000`, `reconnection: false` (reconecta la app)
4. Emite evento **`cr`** con `{ "num": <gross total> }` y espera ACK.
   El ACK es un objeto con `c` = código (`parseSocketAckCode` hace
   `Number(e.c)`; si no es finito el ACK se ignora) y opcionalmente `message` y
   `request_id`. Éxito si `c` es 0 o 200 (`isApiSuccess`); los códigos de sesión
   inválida se gestionan igual que en HTTP (`handleSocketAckCode`).
5. Al recibir ACK de éxito: el cliente toma `num` enviado como nuevo
   `total_click_count` del usuario, pone `localClickCount = 0`, resetea
   `serverClickSpend` y emite `cat-click-report-success`.
6. Disparadores del envío: al conectar, tras cambios de clicks (debounce),
   con un temporizador de ~30 s si hay cambios pendientes, y al cerrar/ocultar.

**Importante para `internal/core`:** el servidor recibe el **total absoluto**
(`num`), no un delta. `internal/core` puede seguir acumulando deltas en memoria,
pero al sincronizar debe enviar `syncedTotal + pending` como `num` y tomar el
valor confirmado como nuevo total. Eventos adicionales de sala (`rl`, etc.) no
afectan al contador.

*Pendiente de validar con tráfico real:* esquema completo del ACK, si el
servidor exige cookie `kuro_infoToken` además del query `token`, y si hay
límite de frecuencia para `cr`.

## 6. Cookies, almacenamiento local y claves

- Cookies (prefijo `kuro_`): `infoToken` (token de sesión), `lastLoginTime`
  (expiración), `lang`.
- `localStorage`: `KURO_YCK_REQ_CID` (X-BLM-CID), `wuwatappo-locale`,
  `wuwatappo-login-cuid`, `overseas-pending-role-select`,
  `room_last_session_v1`.
- Persistencia nativa del contador: store `kuro-mc-keypress-store-v1`,
  environment `global-global-prod`; también `save/load_cumulative_click_count`.
- Config del SDK global embebida en el bundle (no copiar credenciales aquí;
  consultar el JS extraído localmente si se implementa el login SDK):
  `isdkConfigs` con `gameId`, `pkgId`, `clientId`, `clientSecret`.
- Evento de analítica: `aki_wuwatappo` / `TRACK_EVENT_ID=20028` (opcional).

## 7. Paleta hexadecimal (extraída de CSS de 1.0.6)

Colores más frecuentes en los CSS de la app (tema cálido principal):

| Hex | Uso aproximado |
|---|---|
| `#8e5e43` | Texto/marrón principal |
| `#995e3f` | Marrón secundario |
| `#8e7b6a` | Marrón grisáceo |
| `#e7b77c` | Borde de botón (`--button-border`) |
| `#ebce9b` | Arena claro |
| `#c88865` | Marrón medio |
| `#fef6dd` | Fondo crema |
| `#fdf9ed` | Fondo crema claro |
| `#fed291` | Relleno de botón/activo (`--button-fill`) |
| `#eed4b8` | Beige |
| `#ffdca8` | Amarillo suave |
| `#ddc7ac` | Beige sombra |
| `#ffe179` | Amarillo acento (drop-shadow activo) |
| `#845137` | Marrón oscuro |
| `#fff3dd`, `#f4e1c8`, `#f7fce5` | Fondos/cremas |
| `#ffd166`, `#cfe6ba`, `#adb054`, `#c4c761` | Acentos verde/amarillo |
| `#7792c5`, `#e4edff`, `#bac9e6` | Acentos azul (raras) |
| `#eec2e6`, `#f9998c` | Acentos rosa/rojo |
| `#0f0f0f` | Texto base (`:root`) |
| `#42454b` | Gris oscuro |
| `#2c241b88`, `#58433255`, `#745a3f44`, `#4c463c99`, `#00000059` | Sombras translúcidas |

Variables CSS destacadas: `--button-border`, `--button-fill`,
`--hover-auto-hide-opacity`, `--fan-duration`, `--fan-ease`, `--fan-stagger`
y familias tipográficas (`--font-main`, `--font-bold`: GenSenRounded,
NanumGothic, SourceHanSansCN, Prompt, 975MaruSC). La lista completa de colores
está en `assets/palette/palette.md`.

## 8. Implementación Go (Fase 1) y pendientes de RE

Implementado en Fase 1 respetando este contrato:

- `internal/config`: config JSON con `ScaleFactor=0.5`, `BatchSize`,
  `FlushIntervalSeconds`, `api_base_url`, `data_dir`/`assets_dir` (XDG por
  defecto) y sesión (`info_token`, `expire_at_ms`, `cuid`) en `token.json` 0600.
- `internal/api`: sobre `{code,message,request_id,data|result}`, códigos
  0/200, sesión inválida 10002/10003/10024, HTTP 601 mantenimiento, cabeceras
  `Authorization: Bearer`, `X-BLM-FRID` (UUID v4), `X-BLM-CID` (se rellena con
  `x-request-id`), login SDK, `uid-send-code`, `uid-login`, `player/query`,
  `user/me`, `renew-token` con umbral 48 h, `user/logout`, `activity-config`.
- `internal/api/ws.go`: Socket.IO mínimo (`/socket.io/`, EIO=4, websocket,
  query `token`+`rm`, evento `cr`, ACK por `c`), con conexión inyectable para
  tests.
- `internal/core`: contador por total absoluto (`SetServerTotal`,
  `AddLocalTaps`, `PendingSync`, `NextTotal`, `Flush`), ACK por código y
  `Run` con debounce/throttling (debounce 500 ms, intervalo mínimo/máximo
  30 s y cooldown 30 s para ACK `80013` por defecto; `80013` no actualiza
  total ni limpia pendientes y el reintento se descarta si cambia la
  revisión/`SetServerTotal`).
- `internal/extractor`: extracción BYO-EXE en Go puro (NSIS LZMA sólido,
  tabla de punteros/Brotli con fallback para app truncada, `DirSink` seguro y
  `manifest.json` con metadatos/dimensiones) y aviso claro si el SHA-256 no
  coincide con los hashes conocidos de 1.0.6.
- `cmd/cli`: `config`, `login`, `me`, `status`, `tap-test`, `verify-exe`,
  `extract-assets`.

Pendiente de RE/validación:

- Capturar tráfico real de `activity-config`, `user/me`, `uid-login` y `cr`
  para fijar formas exactas de respuesta/ACK no inferidas.
- Confirmar si el backend exige cookies (`kuro_infoToken`) en HTTP/WS o basta
  `Authorization`/query `token`.
- Detallar login global vía SDK web (flujo OAuth/callback en
  `login-wutheringwaves-wuwatappo.kurogames-global.com/login/`), o decidir si
  el cliente Go solo soporta login por UID (`uid-send-code` + `uid-login`).
- Verificar `source`, `channelId`/`serverId` válidos para `api/auth/login`.
- Mantener la extracción NSIS LZMA + Brotli en Go puro y sin binarios en el
  repo; ampliar tests si cambia el formato del instalador.

## 9. Fase 4A — 80013, sync real y contratos verificados

Auditoría de solo lectura del bundle `1.0.6` (sin modificar `android/` ni
`cmd/desktop` y sin abrir cofres reales). Precisión sobre la sección 5.

### 9.1 Código 80013 (ACK rechazado de `cr`)

- `SILENT_ERROR_CODES = new Set([1, 80013])`; `isSilentErrorCode` /
  `isSilentApiError` hacen que `80013` **no muestre toast** y no se trate como
  error fatal. El rango de errores de negocio conocido incluye
  `[80001, 80021]`, por lo que `80013` es un error de negocio reconocido.
- El bundle solo documenta el **tratamiento**, no la causa semántica: no hay
  mensaje i18n local para `80013`. **Confirmado con tráfico real** (cliente Go
  contra el backend global): `cr` enviado inmediatamente después de un `cr`
  aceptado devuelve `80013`; pasada la ventana de ~30 s el mismo reporte se
  acepta con `0`. Es un **rechazo por frecuencia/cooldown** (el cliente
  original reporta como máximo cada ~30 s; tras `cr` sólo se encadena el
  siguiente `je(true, P)` a los 30 s). No confundir con `80022`: cuando el
  `num` es menor que el `total_click_count` actual del servidor, el ACK es
  `80022` (fuera del rango de negocio conocido) y no `80013`.
- `handleSocketAckCode(e)` convierte el ACK en `ApiBusinessError` y llama a
  `showApiErrorToast` (silencioso para `80013`); `logSocketAckError` registra
  `[SOCKET] ack <código> c=<valor>`. En éxito (`c` 0 o 200) no hay toast.
- Ante `80013`: no se actualiza `total_click_count`, no se limpian los clicks
  locales pendientes y no se dispara `cat-click-report-success`. Si la
  revisión del contador no cambió, se reintenta el reporte a los 30 s.

### 9.2 Flujo real de sincronización (`cr`, revisión y reintento)

- `Pe()` incrementa la revisión `P` y cancela el temporizador de reintento.
  `je(y=false, _=P)` es el único emisor: si la revisión coincide, hay socket
  conectado y sesión iniciada, calcula `A = await Zd()` y emite
  `Be("cr", {num: A})` (ACK por callback; **nunca lotes**). Si `y` es `true`
  arma `Hr(_)`; al volver el ACK comprueba `_===P && isApiSuccess(ack)` y
  aplica el éxito.
- `Hr(rev)` programa `setTimeout(..., 3e4)` solo si `rev === P` y hay sesión;
  al vencer llama `je(true, rev)`.
- Disparadores: `jt()` (`Pe()` + `je(true, P)`) en cada conexión/reconexión
  del socket; `Mt()` en logout fija `B = true`, `Pe()` y hace `je(true, P)`
  con `Promise.race` de 5 s; también hay `Pe()` en teardown y cambios de sala.
  Cualquier ACK o temporizador con revisión vieja se ignora.
- `Zd()` = `resolveClickReportGrossTotal()`:
  - Sin login: `localClickCount`.
  - Con login: `clamp(serverTotal + max(localClickCount, loadKeyPressClickCount()))`.
    En login, `restoreCumulativeClickAfterLogin` / `resolveFinalGrossAfterLogin`
    usan el acumulado persistido `{count, cuid, environment}`: mismo `cuid` →
    `max(total_click_count, acumulado, total_click_count + local)`; otro `cuid`
    → `max(total_click_count, local)`.
- `applyClickReportSuccess(e)` (ACK 0/200 de `cr`): fija
  `userInfo.total_click_count = e`, `localClickCount = 0`,
  `serverClickSpend = 0` y despacha `cat-click-report-success`.
  `persistCumulativeClickCount` / `writeCumulativeClickCount` guardan
  `{count, cuid, environment}`.
- `applyChestClickConsume(t)`: si `t <= 0` no hace nada. En estado congelado
  suma `t` a `total_click_consume` y resetea local/spend. En estado normal fija
  `total_click_count = clamp(serverTotal + local)` (pliega los clicks locales
  en el total del servidor **solo en el estado local**), suma `t` a
  `total_click_consume` y resetea local/spend.
- `spendClickCount(t)`: exige `totalClickCount >= t`; descuenta primero
  `localClickCount` y el resto se anota en `serverClickSpend` (solo UI).
- `incrementLocalClickCount`: no-op si `clickInputPaused` o
  `localClickCount >= Number.MAX_SAFE_INTEGER`.
- Estado UI (`useGlobalStore`): `cumulativeClickCount = frozen ? serverTotal :
  clamp(serverTotal + localClickCount)`; `totalClickCount = frozen ? serverTotal :
  clamp(serverTotal - total_click_consume - serverClickSpend + localClickCount)`.
- Socket.IO: `path: "/socket.io"`, `transports: ["websocket"]`,
  `upgrade: false`, `query: {token, rm}`, `forceNew: true`, `timeout: 1e4`,
  `reconnection: false`. `rm` = `room_no` si existe; si no, `String(userInfo.id)`.
  Eventos entrantes observados: `rj, rl, ro, rk, rt, rs, rd, rc, ru, fd`; se
  emiten `rc` y `rd` además de `cr`. Sin frames por lotes.

### 9.3 Contratos de endpoints verificados (Fase 4A)

| Método | Ruta | Cuerpo | Respuesta/normalización |
|---|---|---|---|
| GET | `/api/frontend/user/me` | — | Auth. `id` (para `rm`), `cuid`, `nickname`, `player_type`, `total_click_count`, `total_click_consume`, `room_no`, `character`, `accessory`, `emote`, `role_id` |
| PUT | `/api/frontend/user/me/appearance` | `{character_asset_id, accessory_asset_id, emote_asset_ids}` | Auth. Solo PUT; GET devuelve 405; cuerpo vacío → 10001 |
| POST | `/api/frontend/bags/list` | `{}` | Auth. Array; `normalizeBagList` pasa `rarity` a minúsculas y `role_id` a string (`"0"` si vacío = universal). Campos por item: `asset_id`, `asset_name`, `asset_type`, `rarity`, `role_id`, `is_collect`, `quantity`, … |
| POST | `/api/frontend/chests/open` | `{place, click_num}` (`place`: `"left"`/`"right"`; `click_num` = `cumulativeClickCount`) | Auth. `{click_consume, asset_name, asset_type, asset_id, rarity_type}` |
| GET | `/api/frontend/presets` | — | Auth. Array normalizado con `normalizePresetList` |
| POST | `/api/frontend/presets` | `{character_asset_id, accessory_asset_id, emote_asset_ids}` | Auth |
| PUT | `/api/frontend/presets` | Preset aplanado (`preset_id`, IDs y offsets) | Auth. El segundo argumento `errorToastMessage` es opción UI, no campo de negocio |
| DELETE | `/api/frontend/presets` | `{preset_id}` | Auth |
| POST | `/api/frontend/assets/favorites` | `{asset_id}` | Auth |
| POST | `/api/frontend/assets/favorites/cancel` | `{asset_id}` | Auth |
| POST | `/api/frontend/assets/synthesis` | `{asset_ids}` | Auth |
| POST | `/api/frontend/assets/synthesis/same-level` | `{asset_ids}` | Auth |
| POST | `/api/frontend/redeems/use` | `{code}` | Auth |
| POST | `/api/frontend/rooms` | `{}` | Auth. Crear sala |
| POST | `/api/frontend/rooms/join` | `{room_no}` | Auth |
| POST | `/api/frontend/rooms/random-join` | `{}` | Auth |
| POST | `/api/frontend/rooms/public` | `{room_no, is_public}` | Auth |
| GET | `/api/common/atlas` | — | Sin auth. 929 entradas normalizadas por `normalizeAtlasList` |

Detalles de normalización y reglas de UI verificados:

- **Bag / rarezas**: orden `["epic", "rare", "uncommon", "common"]`
  (`compareBagRarityOrder`); `sortBagAppearancesByCollect` ordena por
  `is_collect` descendente y luego rareza. `quantity` se usa para detectar
  ítems nuevos. `role_id` `"0"` es universal (`isUniversalBagAsset`).
- **Cofres**: el cliente valida `click_consume` finito y `> 0` (si no, error
  local `click_consume_invalid`); si `totalClickCount < click_consume` muestra
  `click_not_enough`; si faltan `asset_name`/`asset_type` → `asset_missing`.
  En éxito llama `applyChestClickConsume(click_consume)` y reproduce la
  recompensa. Los errores de negocio del servidor se mapean por código
  (`click_consume_invalid`, `click_not_enough`). El cooldown visual de cofres
  (`left_treasure_chest` / `right_treasure_chest`) se calcula en cliente con
  `left_next_time`/`right_next_time` y el reloj de `activity-config`
  (`server_time`, `Fo(...)`/`lo()` por segundo); `wh(place)` arma el cooldown.
- **Presets**: `normalizePresetList` exige `character_asset_id > 0`; si
  `preset_id` no es entero positivo asigna uno sintético `-(n+1)`; conserva
  `accessory_asset_id > 0` opcional, nombres, y offsets
  `character_offset_x/y`, `character_my_offset_x/y`,
  `accessory_offset_x/y`, `accessory_my_offset_x/y`; emotes normalizados con
  `normalizePresetEmotes` a `{asset_id, asset_name?, x?, y?}`.
- **Atlas**: `normalizeAtlasList` acepta array o mapa agrupado y produce
  `{asset_code, asset_id, asset_name, asset_type (por defecto
  "character_skin_atlas"), rarity, region_code, role_id, series_name,
  star_level}`. `resolveAtlasRoleId` deriva el rol de `role_<id>_...` o
  `emote_<id>_...` (si no, `"0"`); `resolveAtlasSeriesName` lo deriva de
  `series_name`/`series_id` o del nombre de archivo. En el catálogo de assets,
  `asset_type` de atlas: `character_skin_atlas` (272),
  `accessory_atlas` (135), `emote_atlas` (522).
- **Catálogo `appearance_asset.json`**: `normalizeAtlasEntry` exige `url` y
  `height_light_id > 0` y conserva `game_role_id`, `offset_x/y`,
  `my_offset_x/y`; `normalizeAssetEntry` exige `url` y conserva `game_role_id`
  y offsets. Cada skin de `character_skin` tiene `url` + capas
  `body1..3`/`head1..2` con sus propios `url/offset_*/my_offset_*`.
  `resolveAppearanceAssetDisplayUrl` / `resolveAppearanceAtlasUrl` construyen la
  URL final contra `assets_host`.
- **Offsets de apariencia**: `getUserAccessoryOffset(e)` (alias `ff` en el
  componente pet) devuelve `{x: offset_x, y: offset_y}` y
  `getUserCharacterMyOffset(e)` (alias `sg`) `{x: my_offset_x, y: my_offset_y}`;
  ambos leen la **skin del personaje** (`e.character`, tipo `character_skin`).
  Los offsets propios del accesorio (`accessory_offset_*`,
  `accessory_my_offset_*`) se usan al aplicar apariencia/presets, no en el
  transform principal del render (ver `docs/assets-audit.md`).
- **Salas**: los endpoints HTTP crean/unen/salen de sala y los eventos
  Socket.IO (`rc`, `rd`, `rl`, `rj`, `ro`, `rk`, `rt`, `rs`, `ru`, `fd`)
  sincronizan el estado; los ACK de sala usan el mismo `c` con `0/200` como
  éxito.

### 9.4 Plan de Bloques B y C (resumen)

- **Bloque B (Go puro)**:
  - `internal/api` + `internal/core`: tratar `80013` como rechazo silencioso
    sin actualizar total ni limpiar pendientes; reintento a 30 s solo si la
    revisión no cambió; `cr` siempre absoluto y sin lotes; revisión/descarte de
    ACK viejos; ACK `0/200` como éxito y errores de sesión como hasta ahora.
  - `internal/core`: reflejar `applyChestClickConsume` y `spendClickCount` para
    que el total absoluto reportado y la UI de clicks gastados coincidan.
  - `internal/assetcache`: resolver capas `body1..3`/`head1..2` por acción con
    `normalizeCharacterLayerAction`, descarga bajo demanda y caché en disco.
  - `internal/pet` + `mobile/`: animación real de capas (`body`/`head` con
    acciones independientes), compositor de malla unificada pet + accesorio y
    toggle de resolución nativa/mitad.
- **Bloque C (Android shell mínimo + Go puro)**:
  - Pinch con overlay temporal `MATCH_PARENT` (un dedo dentro y otro fuera).
  - Minimizar a burbuja y restaurar.
  - Selector de personajes, accesorios, emotes y cofres; fuente personalizada
    si es viable.
  - Toque global opcional: `ACTION_OUTSIDE` sin permisos extra y modo global
    experimental sin root vía `AccessibilityService` que sólo cuenta toques
    (Android no usa `evdev`).

### 9.5 Hallazgos finos de gameplay (Bloque B)

- **Posesión vs favorito (`is_collect`)**: la posesión de un ítem de
  `bags/list` se determina por `quantity > 0` (equivale a `unowned`/estado
  bloqueado en la UI: `locked = quantity <= 0`). `is_collect` **no** es
  propiedad ni desbloqueo: es el marcador de favorito que alternan
  `POST /api/frontend/assets/favorites` y
  `POST /api/frontend/assets/favorites/cancel` con `{asset_id}`. Orden de la
  UI: `is_collect` descendente y luego rareza `epic, rare, uncommon, common`;
  nunca usar `is_collect` para decidir si se puede equipar.
- **Normalización de `bags/list`**: `rarity` a minúsculas; `role_id` a string
  (`"0"` si viene vacío = universal); `asset_id`/`quantity` numéricos
  tolerantes a string. Equipar personaje/skin, accesorio y emotes se hace en
  un solo `PUT /api/frontend/user/me/appearance` con
  `{character_asset_id, accessory_asset_id, emote_asset_ids}`; desequipar
  accesorio envía `accessory_asset_id: 0`. Error de negocio por ítem no
  poseído: `50006` ("You don't own this collectible yet").
- **Cofres — contrato explícito**: no existe endpoint para listar cofres. El
  estado local sale de `user/me` (`left_treasure_chest`,
  `right_treasure_chest`, epoch ms) y del reloj de servidor de
  `activity-config` (`server_time`); el restante es
  `max(0, treasure_chest - server_time)`. La única operación HTTP es
  `POST /api/frontend/chests/open` con `{place, click_num}` (`place`:
  `"left"`/`"right"`; `click_num` = total acumulado). Validaciones locales
  antes/después de responder: `click_consume` debe ser finito y `> 0`
  (`click_consume_invalid`), `totalClickCount >= click_consume`
  (`click_not_enough`) y `asset_name`/`asset_type` no vacíos
  (`asset_missing`). Respuesta de éxito:
  `{click_consume, asset_name, asset_type, asset_id, rarity_type}`. Códigos
  de negocio: `70004` sin cofres (`no_chest`), `70005` clicks restantes
  insuficientes (`click_not_enough`), `70006` cooldown (`cooldown`).
  **Prohibido** invocar `OpenChest` contra el servidor real en tests.
- **Cooldown visual de cofres**: `wh(place)` fija un cooldown local de
  `Or = 30 * 6e4` ms (30 min) desde `performance.now()`; la plantilla local
  `v0(e)` usa `left/right_next_time = Us() + 5e3` (5 s). Son dos relojes
  distintos del bundle, no asumir equivalencia: exponer ambos como
  `VisualCooldownMs = 30 min` y el estado de servidor (`treasure_chest` vs
  `server_time`).
- **Acciones de render (bundle)**: capas `body` (`body1..3`) y `head`
  (`head1..2`) con acciones independientes; `normalizeCharacterLayerAction`:
  body `2→2`, `3→3`, resto `1`; head sólo `2→2`, resto `1`. `Sc("left")=2`,
  `Sc("right")=3`; `Mc`/`Pc`/`Ic` fijan esa acción de cuerpo y la devuelven a
  `1` a los **220 ms**. Parpadeo de cabeza: `setInterval(..., 5000)` fija
  cabeza `2` y vuelve a `1` a los **250 ms**. `dm()` reparte `faceAction`
  `2`/`1`. No hay interpolación: el PNG cambia de forma discreta y el
  movimiento es física/CSS. Apilado DOM: cuerpo `z=2`, cabeza `z=2`,
  accesorio `z=3` (estático, sin acción).
- **Compositor y resolución**: lienzo offscreen único alineado al tamaño base
  del pet (PNG nativo 560×560), capas escaladas de forma relativa aunque sus
  resoluciones sean mixtas, offsets de la skin (`offset_x/offset_y`) aplicados
  al accesorio. El bitmap compuesto se cachea por frame lógico en LRU
  (`idle`/`press`/acciones) y la deformación física se aplica siempre al
  conjunto. `ResolutionMode` (`"native"` 100 %, `"half"` 50 %) sólo afecta a
  la resolución del bitmap compuesto; `ScaleFactor` (0.25–2.0) es el zoom
  visual continuo y no debe confundirse con el modo de resolución.

### 9.6 Bloque C — verificación read-only, toques y fuentes

- **Comprobación real de solo lectura** (token local, sin imprimir secretos,
  sin `renew-token` ni escrituras contra el servidor):
  - `GET /api/common/activity-config` → HTTP 200; `server_time` entero epoch en
    **milisegundos** (~1.7e12), `assets_host` https y `assets_json_ts` epoch ms.
    Confirma el reloj de servidor en ms usado por `ServerTimeMs`.
  - `GET /api/frontend/user/me` y `POST /api/frontend/bags/list` (`{}`) →
    HTTP 401 `{"code":10003,"message":"Invalid token"}` con el token local.
    Por ello sigue **pendiente de token válido** confirmar en vivo si
    `bags/list.data` es array directo u objeto envolvente y si
    `left_treasure_chest`/`right_treasure_chest` viene en epoch ms, segundos,
    `0` o `null`. El parser Go se mantiene tolerante: array directo o
    envolvente `{items|list|bags|data|result}`, epochs en segundos
    (~1e9–1e12) normalizados a ms y `0`/`null` como sin cofre/cooldown.
- **Toques (Android, apagado por defecto)**:
  - `Solo pet`: único modo por defecto; sin flags globales.
  - `Toque externo` sin permisos extra: `FLAG_NOT_TOUCH_MODAL` +
    `FLAG_WATCH_OUTSIDE_TOUCH`; Android entrega un único `ACTION_OUTSIDE` por
    gesto fuera del pet (sin coordenadas ni streaming); se ignora mientras hay
    menú o pinza abiertos y depende del OEM.
  - `Global (Experimental · Accesibilidad)`: sin root. Un
    `AccessibilityService` mínimo (`TouchAccessibilityService`,
    `canRetrieveWindowContent="false"`, sin leer texto, vistas, contraseñas ni
    coordenadas) sólo incrementa un contador genérico ante eventos de
    interacción configurados (`typeTouchInteractionStart|typeViewClicked|
    typeViewLongClicked`) con debounce de 300 ms; el overlay lo consume cada
    250 ms. Si el servicio no está activo se avisa y se abre el ajuste de
    accesibilidad; puede no funcionar en todos los dispositivos o versiones
    de Android. Con el modo global activo, el toque directo sobre el pet no se
    cuenta dos veces.
  - **Sin root**: Android no ejecuta `su`, no lee `/dev/input` ni `getevent`;
    `internal/input` (`evdev`, `//go:build linux`) queda sólo para escritorio
    Linux.
- **Render del overlay**: consume `RenderCompositeIfNew(revision)`; sólo
  decodifica el PNG compuesto cuando cambia la revisión/clave lógica, cachea
  capas ya decodificadas en Go y aplica la deformación física con `Matrix`
  sobre el bitmap compuesto completo (cuerpo+cabeza+accesorio juntos). Un
  único `postDelayed` despierta a 33 ms mientras hay física/acción o al
  `NextBlinkMs` (sin bucle activo en idle). Escala mostrada a 2 decimales
  (`0.52×`) y `CooldownRemainingMs` visible en el menú flotante.
- **Fuentes personalizadas (Android)**: se cargan `.ttf`/`.otf` desde el
  directorio privado de datos con `Typeface.createFromFile` (MainActivity,
  menú flotante y contadores), con fallback a la fuente del sistema. **No** se
  implementa WOFF2→TTF en este bloque; viabilidad para Bloque D (detalle en
  `docs/assets-audit.md` §9.5): las 4 fuentes CFF sólo requieren Brotli +
  reensamblar tablas en Go puro; las 8 TrueType usan transformación
  `glyf/loca` de WOFF2 y requieren reconstruir glifos (decodificador WOFF2 Go
  puro o mantener fallback), sin Node/WebView/CGO. Subconjunto ES/EN
  implementado en `internal/fontsubset` (detalle en
  `docs/assets-audit.md` §9.5b): GenSenRounded-M (OFL, TrueType glyf) →
  `app-font.ttf` de ~16 KB con `-extract-latin-font`.

### 9.7 Paso 1/5 del Bloque D — sync 60 s, contador monotónico y cofres en CLI

- **Intervalo de sync**: `core.SyncInterval = 60 s` es el intervalo automático
  por defecto entre reportes `cr` (`MinInterval`/`MaxInterval`). El piso de
  seguridad del servidor se mantiene en `core.ServerCooldownFloor = 30 s`
  (cooldown tras `80013` y mínimo para reintentos o sincronizaciones manuales;
  `listen` nunca programa por debajo de 30 s aunque
  `flush_interval_seconds` sea menor).
- **Contador monotónico**: el total visible
  (`Stats.LocalTotal` = `Stats.TotalClickCount`) es un máximo histórico: los
  taps incrementan al instante y ningún ACK (éxito, `80013`, `80022`), error
  de transporte ni corrección a la baja de `user/me` lo reduce. El ACK de
  éxito sólo confirma hacia delante (`server = max(server, num)`) y descuenta
  del pendiente el delta enviado, preservando los taps que llegaron en vuelo.
  `Stats.AvailableClicks = TotalClickCount - TotalClickConsume` (nunca
  negativo) separa los clics gastables de cofres del acumulado.
- **Umbral real de cofres**: `ChestRequiredClicks = 1000`, hardcodeado en el
  bundle (`assets_index-Cacuf2dR.js`: `wl=1e3` y
  `if(S.totalClickCount<wl){… 70005 … return}` **antes** de invocar
  `chests/open`). No es un campo de `activity-config` (que sólo expone
  `server_time`, `assets_host`, `assets_json_ts`) ni de `user/me`.
  `totalClickCount` del bundle es el **disponible**
  (`serverClickTotal - serverClickConsume - serverClickSpend + localClickCount`),
  mientras que `click_num` enviado es el **acumulado**
  (`cumulativeClickCount`).
- **Estado de cofres** (`api.ChestStates(user, serverTimeMs, availableClicks)`):
  `ready = true` sólo si cooldown == 0 **y** `available >= 1000`. Si no,
  `Reason` es `cooldown`, `not_enough_clicks` o `cooldown_not_enough_clicks`,
  con `RemainingMs`, `MissingClicks` (faltan para 1000), `RequiredClicks` y
  `AvailableClicks`. `70005` se previene localmente sin llamar al servidor.
- **CLI** (`cmd/cli`): `status`/`cooldown` muestran el intervalo de 60 s, el
  piso de 30 s, el cooldown restante del proceso y (si hay sesión legible)
  `total_click_count`, `total_click_consume`, `available_clicks` y cuántos
  faltan para el umbral; `chests` lista left/right (solo lectura); `chest-open
  -side left|right -yes` valida disponibilidad, escribe y refresca `user/me`;
  `tap-test -live -repeat N -interval 60s -until-available 1000` acumula y
  envía respetando el intervalo (24 h de límite).
- **Verificación read-only real de este paso**: con el token local,
  `GET /api/common/activity-config` responde 200 con `server_time` en ms
  (solo `assets_host`, `assets_json_ts`, `server_time`), mientras que
  `GET /api/frontend/user/me` sigue devolviendo HTTP 401 `10002`, por lo que
  el umbral se confirmó leyendo el bundle y `available_clicks` real sigue
  pendiente de un token válido. No se ejecutó `chest-open` real.

### 9.8 Paso 3/5 del Bloque D — latencia al equipar y fluidez/nitidez del overlay

- **Causa raíz de la latencia al equipar** (auditoría, no suposición):
  1. `EquipCharacter`/`EquipAccessory`/`UnequipAccessory` llamaban a
     `session.LoadClient`, que hace `user/me` extra, y luego a
     `reloadLocalSpriteLocked`.
  2. `assetcache.New` se creaba de nuevo en cada tick de render (y cada
     `reloadLocalSpriteLocked`) y re-leía/re-parseaba los 720 013 B de
     `appearance_asset.json` en un mapa Go: era el coste dominante por tick
     (~80–100 ms medidos en escritorio; más en móvil).
  3. `lookupBase` hacía `ReadDir` del directorio de assets por cada URL que no
     estaba en caché local (272 skins × 6 capas = miles de listados bajo el
     mutex del Store).
  4. Tras equipar, la UI volvía a `refreshGameplay`: placeholder
     "Cargando catálogo…", `user/me` + `bags/list` + `activity-config`,
     re-parseo del JSON y re-inflado de 272+135 filas en el hilo de UI.
- **Arreglos Go**:
  - `assetcache`: catálogo parseado compartido por `Root` (se reutiliza el mapa
    en memoria; sólo se re-parsea si cambia tamaño/mtime) e índice en memoria
    de los nombres del BYO-EXE (`InvalidateBaseIndex` tras extraer).
  - `mobile`: un único `Store` reutilizado por el puente; bolsa de la tienda
    memorizada 90 s y `user/me` reutilizado 45 s en listados; equipar usa
    `session.LoadTokenClient` (sin `user/me` extra), actualiza el estado local
    al instante y pre-calienta en segundo plano los frames del personaje
    equipado (idle/press/blink).
  - Android: tras equipar sólo se repintan las filas existentes
    (`updateAppearanceSelection`), sin placeholder ni recarga de cofres.
- **Causa raíz del pixelado**: el compuesto usa el lienzo base del PNG (560×560
  en los assets reales) y Android lo dibuja con `FILTER_BITMAP_FLAG`; el
  problema real era que `Compose` reducía capas con muestreo *nearest-neighbor*
  (un píxel por bloque) y que el fallback sin catálogo usaba el PNG recortado
  al bbox (480×331 en vez de 560×560). Ahora `Compose` usa filtro de caja
  (promedio ponderado por alfa) al reducir y el fallback conserva el lienzo
  completo. Un sprite 560×560 da bitmap `560×560` en `native` y `280×280` en
  `half`; el tamaño mostrado es `base × ScaleFactor` en ambos modos
  (p. ej. 280 px a escala 0.5), con mínimo 1 px.
- **Fluidez del overlay (Android)**: `renderCompositeIfNew` se ejecuta ahora en
  el hilo de E/S (no en el de UI) y los `Bitmap` compuestos se cachean por
  `frameKey` (LRU de 8): al hacer tap o animar no se vuelven a cruzar píxeles
  por JNI ni se re-decodifica el PNG. `MarkBitmapKnown`/`ForgetBitmapKnown`
  sincronizan con Go qué claves ya tiene Android; `PetView` reutiliza `Paint`
  y `Matrix` y no asigna dentro de `onDraw`.
- **Medición local** (escritorio, assets reales 560×560): el tick de render sin
  cambio de frame pasó de ~85–115 ms a ~0,2 ms; el primer render (~1,3 s)
  queda oculto tras la extracción inicial y ahora comparte parseo entre
  llamadas.

### 9.9 Paso 4/5 del Bloque D — Android sin root, toques globales y cofres en el overlay

- **Cero root**: se eliminó `RootTouchWatcher` (ejecutaba `su -c "getevent -l
  /dev/input/event*"`). `android/` y `mobile/` ya no contienen `su`, `getevent`
  ni lecturas de `/dev/input`; `internal/input` (`evdev`, `//go:build linux`)
  queda sólo para escritorio Linux.
- **Tres modos de toque**: `Solo pet` (por defecto), `Toque externo`
  (`FLAG_WATCH_OUTSIDE_TOUCH`/`ACTION_OUTSIDE`, sin permisos extra) y `Global
  (Experimental · Accesibilidad)`.
- **Servicio de accesibilidad mínimo**: `TouchAccessibilityService` con
  `canRetrieveWindowContent="false"` en
  `res/xml/accessibility_service_config.xml`; sólo escucha
  `typeTouchInteractionStart|typeViewClicked|typeViewLongClicked`, no lee
  texto/vistas/contraseñas/coordenadas y reduce los eventos a un contador con
  debounce de 300 ms que el overlay consume cada 250 ms. La UI avisa de que
  puede no funcionar en todos los dispositivos o versiones de Android y de que
  nunca lee lo que se escribe. Declararlo en el manifest puede impedir
  actualizar encima del APK anterior.
- **Cofres en el overlay**: el menú flotante añade `Abrir cofre`, que lista el
  estado real (`ListChests`) y deja elegir izquierdo/derecho sólo si
  `ready = cooldown == 0 && available_clicks >= required_clicks`; si no, muestra
  cuántos clics faltan o el tiempo de espera restante. La apertura requiere
  confirmación compacta sobre el propio overlay y usa `OpenChest` (escritura
  real sólo tras confirmar). El badge del pet muestra un punto dorado sutil
  cuando al menos un cofre está listo (sondeo cada 30 s, sin abrir nada).

### 9.10 Paso 5/5 del Bloque D — UI mínima, nombres legibles, ES/EN y fuente ligera

- **UI sin detalles internos**: `MainActivity` se divide en tres pestañas
  (`Inicio`, `Colección`, `Ajustes`). Inicio muestra usuario, el contador
  monotónico y el botón grande Activar/Detener overlay; no se muestran rutas de
  disco, nombres de PNG/UUID, estado de sync, cooldown, pendientes ni flags de
  Android (`FLAG_WATCH_OUTSIDE_TOUCH`, `ACTION_OUTSIDE`). Esos detalles siguen
  sólo en `cmd/cli`. El menú flotante de la pet queda en Redimensionar,
  Minimizar, Abrir cofre (con aviso si hay uno listo), Abrir app y Cerrar.
- **Nombres legibles**: `ItemView.DisplayName` sale de `assetcache.Store.Name`
  (catálogo `appearance_asset.json` cacheado, sin red), que usa
  `Entry.DisplayName()` con campos tolerantes `name`/`title`/`label` y descarta
  valores técnicos (rutas, `.png`, `role_*`, `accessory_*`, UUID, IDs
  numéricos). Si falta, la UI usa el alias limpio `Personaje N`/`Accesorio N`;
  nunca un nombre de archivo.
- **ES/EN**: todos los textos visibles viven en `res/values/strings.xml`
  (inglés, idioma por defecto) y `res/values-es/strings.xml` (español).
  `LocalePrefs` guarda `Sistema / Español / English` y `attachBaseContext` aplica
  el idioma antes de inflar los layouts; cambiarlo recrea la Activity.
- **Fuente ligera**: `Fonts.find` usa `Mobile.fontPath()` (`app-font.ttf` del
  subconjunto ES/EN del Paso 2) con `Typeface.createFromFile` cacheado en
  memoria y cae a una `.ttf/.otf` local o a la del sistema sin error si no
  existe.
- **Cerrar sesión**: `Mobile.Logout()` detiene el live, borra `token.json` y
  limpia usuario/bolsa en memoria sin tocar los assets ya extraídos.
