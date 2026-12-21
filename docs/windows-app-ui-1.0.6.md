# App de Windows (Wuwa Tappo 1.0.6) — estructura de cara al usuario y tecnología

> **Nota de versión:** todo lo aquí descrito se auditó sobre **Wuwa Tappo
> 1.0.6 para Windows** (bundle web y recursos del instalador oficial,
> inspección local del `.exe`). Los textos, cifras, umbrales, catálogo de
> servidores, nombres y contratos **deben confirmarse en cada versión
> soportada**: la app se actualiza sola y parte de sus datos (diccionario de
> nombres, `appearance_asset.json`, rarezas) se sirven desde el CDN y cambian
> sin actualizar el binario (`assets_json_ts`).
>
> Este documento no contiene binarios, PNG, tokens, cookies ni identificadores
> de cuenta. Las fuentes auditadas fueron los bundles minificados del frontend
> (`index-*`, `login-*`, `switchDisplayMonitor-*`), los CSS y los textos i18n
> incrustados; el lado nativo (Rust/Tauri) se reconstruye a partir de los
> comandos IPC, eventos y etiquetas que el frontend invoca.
>
> Documentos relacionados: `docs/assets-audit.md` (assets, cofres y render),
> `docs/assets-inventory.md` (inventario del `.exe`),
> `docs/skins-accessories-rarity-1.0.6.md` (skins, accesorios, rarezas) y
> `docs/protocol.md` (endpoints y contratos).

## 1. Resumen ejecutivo

Wuwa Tappo 1.0.6 es una **app de escritorio Tauri v2** (Rust + WebView2) cuya
interfaz está hecha con **Vue 3 + Vite**, repartida en varias ventanas/rutas:

| Ventana / ruta | Papel de cara al usuario |
|---|---|
| `/` (`main`) | Mascota de escritorio transparente, cofres, burbuja de recompensa, menú de emotes en abanico, contador de clics, botón de ajustes, gatos de otros jugadores en salas. |
| `/panel` (`panel`) | Panel grande de módulos: **Backpack, Gallery, Synthesis, Multiplayer, Settings** y botón **Hide**. |
| `/login` (`login`) | Ventana emergente de login (pasarela Kuro / UID + código SMS / OAuth en navegador para servidores globales). |
| `/update` (`update`) | Ventana de actualización con notas, progreso y botón de instalar/reintentar. |
| `/toast` (`toast`) | Ventana mínima para mensajes flotantes (avisos, errores, recompensas). |
| `/about` (`about`) | Ventana "Sobre Wuwa Tappo" con texto legal/versión y opción de no mostrar al inicio. |
| `/oss-notice` (`oss-notice`) | Declaración de componentes de código abierto. |
| `/installer`, `/uninstaller` | Flujos propios del instalador/desinstalador NSIS con la misma estética. |

La app tiene además **menú contextual nativo** al hacer clic derecho sobre la
mascota, **icono de bandeja (tray)** y **atajos globales** (por defecto `F7`
modo juego, `F8` cambiar pantalla, `F9` mostrar/ocultar mascota).

La mecánica visible gira alrededor de **clics** (actividad de teclado/ratón):
se acumulan clics, se muestran en el pet, desbloquean cofres a partir de
**1000 clics acumulados** y sirven para reclamar recompensas cada **30
minutos** por cofre. El resto de la app (bolsa, galería, síntesis, multijugador
y ajustes) se abre en una ventana aparte desde el engranaje del pet, el menú
contextual o la bandeja.

## 2. Tecnología real

### 2.1 Frontend (WebView)

- **Tauri v2** (`window.__TAURI_INTERNALS__`, `@tauri-apps/api`): ventanas
  múltiples, eventos, diálogos, plugins y comandos nativos.
- **Vue 3** (`createApp`, `h`, `Teleport`, `defineComponent`), **vue-router**
  con **hash history** (`createWebHashHistory`) y rutas `main`, `panel`,
  `login`, `update`, `toast`, `oss-notice`, `about`, `installer`,
  `uninstaller`.
- **Pinia** (estado de sesión/usuario y ajustes) y **vue-i18n** (`i18n-t`,
  `i18n-n`, `id="zh|en|tw|jp|kr|de|es|fr|pt|th"`).
- **@unhead/vue** para metadatos de ventana.
- **axios** (y `axios-jsonp`) para HTTP; **socket.io-client** /
  **engine.io-client** (protocolo Socket.IO 4, transporte WebSocket) para
  salas multijugador.
- **Vite** como bundler (CSS con LESS/estilos compilados, assets con hash).
- Fuentes empaquetadas: `GenSenRounded` (pesada) y `NanumGothic`; fuentes
  indicadas como dependencia: `less`, `Prompt`.
- Diálogos nativos vía plugin `dialog` (`open`, `save`, `message`).

### 2.2 Lado nativo (Rust / Tauri)

Plugins oficiales usados (visibles en las llamadas del frontend y en los
avisos OSS):

- `@tauri-apps/plugin-autostart` (`plugin:autostart|is_enabled|enable|disable`)
  y comando propio `set_elevated_autostart` / `is_elevated_autostart_enabled`
  para el inicio con Windows.
- `@tauri-apps/plugin-deep-link` (`plugin:deep-link|get_current`, evento
  `deep-link://new-url`) para el callback de login global
  `wuwa-buddy://auth/callback`.
- `@tauri-apps/plugin-dialog`, `plugin-log`, `plugin-opener`,
  `plugin-process` (relanzar/cerrar), `plugin-updater` (actualizaciones).
- Dependencias Rust listadas en los avisos OSS: `reqwest`, `rdev`,
  `futures-util`.

Comandos/eventos propios observados (nombres literales del frontend):

- Ventana principal / escritorio: `set_main_hit_region`,
  `set_main_skip_taskbar`, `set_main_swallow_mouse`,
  `set_main_force_cursor_ignore`, `set_overlay_cursor`,
  `set_native_input_cursor`, `apply_main_window_position`,
  `sync_main_window_to_current_monitor`, `set_main_window_content_bounds`,
  `set_main_window_fullscreen_shell`, `get_main_desktop_safe_area`,
  `get_main_taskbar_insets`.
- Menú nativo: `sync_native_menu`,
  `popup_main_dock_context_menu`; eventos de tray/ventana como
  `tray-toggle-pet-visibility`, `tray-toggle-window-passthrough`,
  `tray-set-pet-scale`, `tray-set-window-opacity`,
  `tray-toggle-game-mode`, `tray-restart`, `tray-quit`.
- Panel: `open_panel_window`, `close_panel_window`,
  `raise_panel_window_above_pets`, `set_panel_window_collapsed`, difusión de
  estado `cat-panel-state`, `cat-panel-room-members-patch`,
  `cat-panel-action`, `cat-panel-window-closed`, `cat-panel-request-login`.
- Login: `open_login_window`, `close_login_window`,
  `resize_login_window_to_content`; ventanas modales
  `open_update_window`/`close_update_window`,
  `open_oss_notice_window`/`close_oss_notice_window`,
  `open_about_window`/`close_about_window`.
- Monitor: `resolve_displays`, `switch_display`,
  `sync_aux_windows_to_main_monitor`, preparar/cerrar el cambio de pantalla.
- Entrada global: `rdev` reenvía `key-press`, `key-release`, `mouse-move`,
  `mouse-button`, `mouse-leave`, `global-clap-mouse`,
  `gamepad-button-press`; atajos propios por `app-shortcut` /
  `app-shortcuts-changed`.
- Reinicio/limpieza: `reset_local_data`, `exit_app`, `relaunch`.
- Combate/cofre: comando de sincronización por lotes y `claim` de cofre
  (el frontend envía `place: left|right`, `click_num: total acumulado`).

### 2.3 Modelo de ventanas y transparencia

La mascota vive en una ventana **sin marco, transparente, siempre encima**
(configurable) con una **región de hit-test** que la app recalcula según los
elementos visibles (pet, botones de cofre, burbujas, menú de emotes, gatos de
sala). Cuando el modo juego o "deshabilitar arrastre" está activo, se marca
la zona como *passthrough* (`set_main_swallow_mouse`,
`set_main_force_cursor_ignore`). El panel es una **segunda ventana** con su
propio fondo, arrastrable y redimensionable (el frontend dibuja 8 tiradores:
N/S/E/W/NE/NW/SE/SW y un tirador de esquina), y se comunica por eventos.

### 2.4 Almacenamiento

- `localStorage` (por ventana WebView2):
  `wuwatappo-settings` (ajustes de UI/pet), `wuwatappo-main-dock` (posición
  del dock), `wuwatappo-random-outfit-deadline` (próximo cambio aleatorio),
  `wuwatappo-main-window-outer-pos`, `wuwatappo-main-display-v1`,
  `wuwatappo-room-session` (usuario/sala), tokens de sesión y datos de
  usuario, `pending-role-select`, estado OAuth pendiente
  (`overseas-oauth-pending-state` + `...-at`, TTL 15 min), caché de idioma y
  host de diccionario, `about_startup_skip`.
- Cookie `lang` (365 días) para el SDK/login.
- Logs y caché de assets en el directorio de datos de la app (botón **View
  Logs** en Ajustes).

## 3. Arranque y primer contacto

1. Arranca la ventana principal (`/`). Se carga la configuración local de
   `wuwatappo-settings` (por defecto: siempre encima, opacidad 100%, escala
   100%, sin passthrough, sin hover-transparente, sin mostrar siempre cofres,
   probabilidad de emote aleatorio 5%, sin personajes/accesorios aleatorios,
   sin modo juego, sin monitorización desactivada, auto modo juego en
   pantalla completa activado, sin autoarranque, con icono en barra de
   tareas).
2. Comprueba sesión: si no hay token, muestra el pet en estado local (sin
   datos de servidor) y los cofres quedan bloqueados; la app pide login al
   intentar abrir módulos que lo requieren o al pulsar un cofre.
3. Si hay actualización obligatoria, la app **bloquea** paneles/acciones y
   muestra el aviso `update_force_lock_hint`
   ("Please complete the version update first." / "Completa primero la
   actualización de versión").
4. Si el servidor está en mantenimiento, el frontend muestra el diálogo
   `maintenance_notice_title` ("Server Maintenance" / "Mantenimiento del
   servidor") con `maintenance_notice_content`.
5. El pet se coloca en la esquina inferior derecha por defecto
   (`position: "bottomRight"`), respetando la barra de tareas y el área segura
   del monitor; se puede arrastrar (salvo que el arrastre esté deshabilitado)
   y su posición se guarda.

## 4. Login y sesión

### 4.1 Ventana `/login`

El login se abre como ventana modal propia (`modal-window-root--login`,
tamaño ajustado al contenido del SDK). La UI combina:

1. **Selector de método** (`LoginSelectDialog`), con dos botones:
   - **通行证登录** (login con pasarela/passport de Kuro: se incrusta el
     host `KrSDK` y se muestra el widget de la pasarela; el texto de estos
     botones y del mensaje "活动需要登录参与，请选择登录方式" está
     hardcodeado en chino en el bundle, también en la build inglesa).
   - **游戏UID登录** (login por UID/特征码 del juego).
   Si la pasarela no está disponible aparece el aviso
   "通行证登录暂不可用，请稍后再试。".
2. **Login por UID** (`UidLoginDialog`):
   - Campo "游戏特征码或 UID" (máx. 10 caracteres).
   - Botón **发送验证码** (código de un solo uso, 6 dígitos; máx. 6).
   - Casilla obligatoria de aceptación de **《用户协议》** y
     **《隐私政策》** (enlaces a `sdk.kurogames.com`).
   - Botón **登录**. Validaciones visibles: "请输入UID",
     "请输入正确的UID", "请输入游戏特征码/UID",
     "请输入正确的游戏特征码/UID", "请输入验证码",
     "请输入正确的验证码", "请同意用户协议和隐私政策".
   - Enlace para volver a la selección de método.
3. **Login global (servidores fuera de China)** por **navegador externo**
   (OAuth/deep link):
   - Abre la página de login de Kuro en el navegador del sistema con un
     `state` aleatorio; vuelve por `wuwa-buddy://auth/callback`.
   - Guarda `state` y marca de tiempo (TTL **900 s**), rechaza callbacks con
     `state` inválido/expirado o repetidos (dedupe por `state`).
   - Al volver, la ventana principal procesa el callback y cierra el login.
4. **Selector de servidor y rol** (`ForeignRoleSelectDialog`):
   - Lista de **servidores** mostrados como América / Europa / Asia / HMT /
     SEA / HMT / SEA (los dos últimos repetidos en la lista de la build
     1.0.6; los nombres visibles salen de `server.*`).
   - Selector de **rol** cuando el servidor tiene más de un rol; si no hay
     roles muestra "暂无角色" ("No role" / sin rol).
   - Botón **Confirm / Sure** y cierre (X).
5. Estados de red visibles: `online`, `offline`, `degraded`,
   `reconnecting`; si se cae la conexión la UI de login se cierra o se vuelve
   a abrir según el estado.

### 4.2 Sesión y persistencia

- Guarda `accessToken`, `cuid`, `puid`, datos de usuario y `userInfo`
  (personaje, accesorio, emotes, clics, cofres izquierdo/derecho, etc.).
- Eventos globales `cat-auth-login-success` y `cat-auth-logout` refrescan las
  ventanas y módulos.
- **Cerrar sesión** (Settings/Log Out) limpia tokens, datos de usuario,
  caché de assets de apariencia y estado de diccionario; el pet vuelve al
  aspecto local por defecto y los módulos muestran datos locales/vacíos.
- **Cambiar personaje** (Settings → Switch Character) reabre el selector de
  servidor/rol.

## 5. Ventana principal: mascota, clics y animaciones

### 5.1 Composición visual del pet

- Lienzo base de la mascota: **200×200 px** lógicos; la ventana añade
  márgenes para el dock, la burbuja de emotes y el menú.
- Capas (orden real corregido, de atrás a delante):
  1. `head` (cara/cabeza, `z-index: 2`)
  2. `body` (cuerpo/brazos/manos, `z-index: 2`, se pinta **después** de la
     cabeza y queda por encima)
  3. `accessory` (accesorio, `z-index: 3`, con desplazamiento propio)
- Cada capa usa `character/<fileKey>_<layer>_<action>.png`
  (`head` con acciones 1/2 para parpadeo/expresión; `body` con acciones
  1..3; accesorio `accessory/<fileKey>.png`), con offsets
  `my_offset_x/y` para la posición y `offset_x/y` del catálogo para el
  anclaje.
- Mientras cargan los sprites se muestra el logo animado (`Hf`) y las capas
  quedan con opacidad 0 (`cat-stack--sprites-pending`), con transición de
  opacidad de 0,15 s.
- Escala: `var(--pet-scale)` con origen `124px 331px`; rango de ajuste
  **50 %–200 %**, por defecto **100 %**; el tamaño lógico de la ventana se
  recalcula proporcionalmente.
- Opacidad global: `0–100 %` (por defecto 100 %), transición de 0,35 s.
- **Semitransparente al pasar el ratón** (opcional): baja la opacidad a
  **0,4** mientras el cursor está encima.
- **Siempre encima** (opcional, activado por defecto).
- **Deshabilitar arrastre** (opcional): el pet no se puede mover y la ventana
  intercepta menos eventos.
- **Modo juego**: al activarse (atajo, menú o automáticamente si otra app
  está a pantalla completa) se bloquean las interacciones con el pet, se
  desactiva la obtención de cofres y se muestra el texto flotante
  `game_mode_entered` ("Enter Game Mode" / "Activar el modo de juego"); al
  salir, `game_mode_exited`. Si hay cofres pendientes el modo juego espera
  (`setting_game_mode_tip`).
- **Desactivar monitorización del puntero**: pausa el seguimiento del ratón y
  desactiva los cofres; no se aplica el efecto de semitransparencia.

### 5.2 Clics y contador

- El contador **local** sube con cada clic detectado (ratón global,
  gamepad y actividad de entrada; no se guarda qué tecla se pulsa).
- El contador **acumulado/total** se sincroniza por lotes con el servidor
  (siempre como total absoluto).
- En la esquina inferior del pet se muestra el total en una etiqueta
  (`pet-info`), formateado y con tope visual `99+`; al pulsar el engranaje se
  abre el panel de módulos en la pestaña **Backpack** por defecto.
- Los clics se representan con un pequeño efecto al pulsar sobre el pet y
  alimentan la probabilidad de emote aleatorio.

### 5.3 Menú de emotes en abanico (`EmotionMenu`)

- Se abre/cierra al **hacer clic sobre el pet** (salvo que haya un panel
  abierto o el modo juego esté activo).
- Muestra hasta **5 emotes equipados** (los slots configurados en Backpack)
  en abanico alrededor del pet, con animación de apertura/cierre:
  duración de abanico **0,52 s**, escalonado **45 ms** por slot, easing con
  rebote; respeta `prefers-reduced-motion` (sin animación).
- Los slots son de 32×32 px, se colocan en arco; el menú se cierra al
  seleccionar, al hacer clic fuera o al ocultarse el pet.
- Al seleccionar un emote se lanza una **burbuja local** (`local-emotion-bubble`,
  80×80 px) que flota y se desvanece en **1 s**
  (`local-emotion-float-up`), con un leve offset aleatorio; también se
  registra la interacción para estadísticas.
- Si el usuario teclea/pulsa y la opción **Send Random Emotes During Input**
  está activa, con probabilidad `randomEmoteProbability` (0–50 %, por
  defecto 5 %) se lanza automáticamente un emote aleatorio de los equipados.

### 5.4 Cambios aleatorios

- **Random Character** y **Random Accessory** (sección "Random Desktop Pet
  Outfit") cambian el aspecto cada **30 minutos** (temporizador persistido en
  `wuwatappo-random-outfit-deadline`). Solo se eligen ítems desbloqueados;
  si hay pocos elementos disponibles se evitan repeticiones/duplicados
  evidentes.

### 5.5 Gatos de otros jugadores (salas)

- En una sala multijugador, la ventana principal pinta una fila de "gatos"
  (`cat-friend`) con las mismas capas head/body/accessory, nickname encima y
  burbujas de emotes locales. Se posicionan a izquierda/derecha del pet en
  slots; se ocultan si el miembro está offline, si "Only Show My Desktop Pet"
  está activo o si se oculta ese miembro.
- Las acciones remotas (cambio de aspecto, emote, movimiento) llegan por
  Socket.IO y se animan en la ventana principal.

## 6. Menús del pet, bandeja y atajos

### 6.1 Menú contextual del pet

Clic derecho sobre el pet llama a `popup_main_dock_context_menu` (menú
**nativo** de Windows). Las etiquetas se sincronizan por idioma con
`sync_native_menu`:

| Elemento | Clave i18n | Comportamiento |
|---|---|---|
| **Backpack** / **Inventario** | `native_menu_open_bag` | Abre `/panel` en Backpack. |
| **Gallery** / **Galería** | `native_menu_open_atlas` | Abre `/panel` en Gallery. |
| **Synthesis** / **Síntesis** | `native_menu_open_exchange` | Abre `/panel` en Synthesis. |
| **Multiplayer** / **Multijugador** | `native_menu_open_room` | Abre `/panel` en Multiplayer. |
| **Settings** / **Ajustes** | `native_menu_open_settings` | Abre `/panel` en Settings. |
| **Hide Desktop Pet (F9)** / **Show Desktop Pet (F9)** | `native_menu_hide_pet` / `native_menu_show_pet` | Oculta/muestra el pet (texto y atajo según estado y atajo configurado). |
| **Desktop Pet Size** / **Tamaño de la mascota** | `native_menu_window_size` | Submenú/valor de escala (50–200 %); sincroniza `tray-set-pet-scale`. |
| **Desktop Pet Transparency** / **Opacidad de la mascota** | `native_menu_window_opacity` | Submenú/valor de opacidad (0–100 %); sincroniza `tray-set-window-opacity`. |
| **Disable Dragging** / **Desactivar arrastre** | `native_menu_window_passthrough` | Alterna passthrough/arrastre (`tray-toggle-window-passthrough`). |
| **Restart App** / **Reiniciar aplicación** | `native_menu_restart` | Reinicia la app (`tray-restart`). |
| **Exit** / **Salir** | `native_menu_quit` | Sale (`tray-quit`). |

`Game Mode` también aparece en los menús nativos
(`setting_game_mode`), con el atajo por defecto `F7`.

### 6.2 Bandeja (tray)

- Icono con tooltip **Wuwa Tappo**; clic (izquierdo/derecho) abre el mismo
  menú nativo que el dock (incluye abrir módulos, mostrar/ocultar pet,
  tamaño, opacidad, arrastre, modo juego, reiniciar y salir).

### 6.3 Atajos globales

Valores por defecto (`DEFAULT_APP_SHORTCUTS`):

| Acción | Atajo por defecto | Modificadores |
|---|---|---|
| Game Mode | `F7` (código 118) | ninguno |
| Switch Display | `F8` (código 119) | ninguno |
| Toggle Pet | `F9` (código 120) | ninguno |
| Always On Top / Auto Game Mode / Disable Pointer Monitoring | sin asignar | — |

Los atajos son reasignables desde Ajustes (`ShortcutInput`): al pulsar "Click
to Assign" se muestra "Press the Hotkey"; si choca con otra función:
"This hotkey is already assigned to another function."; si lo ocupa el
sistema/otra app: "This hotkey is occupied by the operating system or another
application."; también "The hotkey is currently unavailable. Please try again
later.".

### 6.4 Cambio de pantalla

- Ajustes muestra "Display: <n>" y el botón **Switch Display** (atajo por
  defecto `F8`).
- El cambio está orquestado entre ventanas: preparación, movimiento de la
  ventana principal al monitor destino, espera de viewport/layout,
  sincronización de ventanas auxiliares y restauración de entrada. Si falla,
  avisa ("切换显示器失败" aparece en logs) y restaura el estado anterior.

## 7. Cofres (estado, cuenta atrás y recompensas)

Los cofres aparecen **en los laterales del pet** (`reward-anchor--left` y
`reward-anchor--right`), como botón de **62×44 px** con sprite de cofre.

### 7.1 Desbloqueo y disponibilidad

- Los clics acumulados deben llegar a **1000** para poder abrir cofres
  (`wl = 1e3`). Antes de ese umbral el cofre aparece bloqueado; al pulsarlo se
  muestra el aviso de clics insuficientes (`click_not_enough`, código
  `70005`) y no se gasta nada.
- Entre **1000 y <2000** clics solo se muestra **un** cofre, alternando lado
  según el tiempo de espera; a partir de **2000** pueden mostrarse los dos.
- Cada cofre tiene su propio **cooldown de 30 minutos**
  (`Or = 30 * 60 000 ms`) tras reclamarlo. Mientras está en espera se muestra
  la **burbuja de cuenta atrás** (`RewardCountdownBubble`) en lugar del botón:
  - Fondo SVG con forma de burbuja/panel y barra de progreso circular que
    avanza según `progress` (0..1), con transición de 0,9 s y texto de tiempo
    restante (`xh`/`Oh` = tiempo formateado desde `left_next_time` /
    `right_next_time`).
  - Si la opción **Always Show Chests** está activa, la cuenta atrás se
    muestra siempre aunque el pet esté oculto o no haya cofre listo.
  - Con el modo juego activo o el puntero desactivado, los cofres no son
    interactivos.

### 7.2 Reclamar un cofre

1. Al hacer clic en el cofre listo:
   - Se reproduce la animación de pulsación del botón
     (`reward-btn--press`, 0,48 s) y el estado `--open`;
   - se envía al servidor el reclamo con `place` (`left`/`right`) y
     `click_num` = total acumulado; el servidor responde con
     `click_consume` y los datos de la recompensa;
   - se inicia el cooldown local de 30 min y se descontan los clics
     consumidos del total mostrado.
2. Si el servidor devuelve error o faltan clics, se muestra el toast/aviso
   correspondiente y no se reinicia el cooldown.
3. Si llega la recompensa pero faltan datos para pintarla, aparece
   `reward_asset_missing` ("Claimed successfully, but reward information is
   missing. Please check your Backpack later.").

### 7.3 Animación y tarjeta de recompensa

**No hay animación de "cofre abriéndose" en reposo**: el cofre es un botón
estático con la animación de pulsación; la animación de apertura/drop ocurre
**solo al reclamar**, cuando llega la recompensa (`ChestDropMotion`).

Secuencia de la animación de drop (`chest-drop-motion`):

1. Aparece la tarjeta `chest-reward-popup` (260×260 px, centrada sobre el
   pet) con:
   - capa base de cofre según rareza: verde / azul / morado / dorado
     (`base-green`, `base-blue`, `base-purple`, `base-gold`);
   - capa de premio (`prize-image`) con el atlas del ítem;
   - rayos dorados/morados, estrellas y lazos (`quality-layer`, `gold-rays`,
     `purple-rays`, `green/blue/purple/gold-stars`, `purple/gold-ribbons`);
   - etiqueta inferior (`chest-reward-popup__label`) con el texto de novedad
     (`New!`, `New Character!`, `New Accessory!`, `New Emote!` o
     `Duplicate Collectibles`).
2. Animaciones encadenadas: entrada del grupo desde arriba
   (`chest-drop-group-in`), rebote/pop del grupo, caída de la base
   (`chest-drop-base-land`), elevación y pop del premio
   (`chest-drop-prize-lift` / `chest-drop-prize-pop`), aparición y giro de
   rayos (`chest-drop-gold-ray-reveal`/`-spin`), estallido de estrellas
   (`chest-drop-star-burst`), pop del lazo central y entrada de la etiqueta
   (`chest-reward-label-in`).
3. La tarjeta se queda visible brevemente (~1 s) y luego se retira; se pueden
   acumular varias recompensas (cola de tarjetas).
4. El fondo de la tarjeta cambia de color/estilo por tipo de ítem
   (`chest-reward-popup--character_skin`, `--accessory`, `--emote`) y por
   rareza (`--common`, `--uncommon`, `--rare`, `--epic`).

### 7.4 Rarezas de recompensa

- Rarezas normalizadas en minúsculas: `common`, `uncommon`, `rare`, `epic`.
- La etiqueta de recompensa y el arte base de la tarjeta se eligen según la
  rareza del ítem devuelto; los `atlas-thumb-1..4` corresponden a 1–4
  estrellas/frame (ver `docs/skins-accessories-rarity-1.0.6.md`).

## 8. Panel de módulos (`/panel`)

### 8.1 Contenedor

- Ventana aparte con fondo de madera/marrón (`#995e3f`), borde `#845137`
  redondeado (**50 px**), altura fija **756 px** lógicos y ancho variable;
  arrastrable desde la cabecera/barra lateral y redimensionable con 8
  tiradores. La barra lateral mide **243 px** desplegada y **101 px**
  colapsada, con separación vertical de 20 px entre botones.
- Barra lateral izquierda (`tab-bar`) con logo y 6 botones (icono + texto):
  1. **Backpack** / **Inventario** (`nav_bags`)
  2. **Gallery** / **Galería** (`nav_atlas`)
  3. **Synthesis** / **Síntesis** (`nav_synthesis`)
  4. **Multiplayer** / **Multijugador** (`nav_rooms`)
  5. **Settings** / **Ajustes** (`nav_setting`)
  6. **Hide** / **Ocultar** (`nav_shrink`) — abajo del todo, colapsa el
     panel.
- Al **colapsar**, la barra se reduce a iconos (~101 px de rail) y el logo se
  hace pequeño; al pulsar otra vez se despliega. El botón de cerrar (X) está
  en la esquina superior derecha del contenido.
- El panel se abre por defecto en **Backpack** cuando se pulsa el engranaje
  del pet; desde el menú contextual/bandeja puede abrirse directo en otra
  pestaña. Si el pet está oculto, Settings permite mostrar/ocultar
  (`pet-hidden`).
- Mientras carga, muestra un indicador animado (`panel-data-loading` con
  `panel-data-loading-rotate`).
- Si hay una ventana de sala abierta, el panel está disponible desde el
  escritorio; las acciones de sala (crear/entrar/salir/expulsar/transferir)
  se envían por eventos (`cat-panel-action`).

### 8.2 Backpack / Inventario (`MainPanelBagTab`)

Estructura: columna izquierda de **vista previa + presets** y columna derecha
de **rejilla de ítems** con pestañas y filtros.

**Vista previa y presets**

- Vista previa del personaje actual con su accesorio y **5 slots de emote**
  (`Qo = 5`). Los emotes se pueden **arrastrar para reordenar** (umbral de
  arrastre 8 px, con imagen fantasma y slot objetivo resaltado) y quitar con
  la X.
- Lista **My Presets** (`bags_preset`): hasta **10 presets** (se muestran
  como mínimo 5 slots con hueco "+" para crear). Cada preset guarda
  personaje, accesorio y emotes.
- Acciones: crear preset (+), aplicar preset (clic en la miniatura), borrar
  (botón de papelera) y **Update Presets** (`bags_preset_save_changes`)
  cuando hay cambios sin guardar. Mensajes: "Update Successful" /
  "Update Failed".
- Si el personaje cambia y los emotes no están guardados como preset, salta
  el diálogo `RoleSwitchEmoteConfirmOverlay`:
  "The current Resonator's Emote configuration has not been saved as a
  preset. Emotes will need to be reconfigured after switching Resonators. Do
  you want to proceed?" con botones **Confirm / Cancel** y casilla **Do not
  show again** (`role_switch_emote_confirm_skip`).
- Equipar un emote cuando ya hay 5 muestra `bag_emote_max_limit` ("You can
  only deploy up to 5 Emotes" / "Solo puedes equipar un total de 5 emojis").

**Rejilla de ítems**

- Pestañas de tipo (`BagAtlasTypeTabs`): **Recently Obtained**, **Character**,
  **Accessory**, **Emote** (no hay pestaña "All" en el inventario; el
  inventario muestra solo ítems poseídos).
- Filtros: **Series** (solo en Character), **Character** (salvo en Emote),
  **Rarity** (Common / Uncommon / Rare / Epic).
- Botón **Current Character's Emote** (`filter_current_role_emotes`) para
  filtrar emotes del personaje actual.
- Cada ítem (`BagAtlasItem`):
  - miniatura con marco de rareza y nombre (con marquesina si es largo);
  - **cantidad** si >1 (tope visual `99+`);
  - icono de tipo (personaje/accesorio/emote);
  - **New** si está en `bagNewAssetIds` (se descartan las marcas al abrir);
  - **bloqueado** (no poseído): se muestra atenuado con overlay
    (`atlas-item--unowned`), no es clicable;
  - **activo** (`atlas-item--active`): el equipado actualmente;
  - **clicable** (`atlas-item--clickable`): poseído y seleccionable; los
    emotes con 5 equipados no son clicables y avisan del límite;
  - checkbox de colección (`atlas-collect`, solo con sesión iniciada) que
    llama a `collect`/`collect-change` para marcar/desmarcar el ítem.
- Lista **virtualizada** por filas (alto de fila 139 px + 20 px de separación,
  cabeceras pegajosas por grupo), con carga diferida de miniaturas y
  desplazamiento programático al ítem seleccionado.
- Debajo puede aparecer la vista de **síntesis** si se abre desde ahí
  (`synthesis-body`, `synthesis-success`, etc.), reutilizando la lista de
  materiales.

### 8.3 Gallery / Galería (`MainPanelAtlasTab`)

- Pestañas: **All**, **Character**, **Accessory**, **Emote**. En **All** se
  agrupa por tipo y los grupos son colapsables; en el resto se agrupa por
  rareza.
- Filtros: **Series** (solo Character), **Character** (salvo Emote) y
  **Rarity**. Al cambiar de pestaña o filtro se limpian los filtros
  secundarios y se vuelve arriba.
- Muestra **todos** los ítems del catálogo, poseídos y no poseídos:
  - no poseído → atenuado (`unowned`), clic no hace nada;
  - poseído → clicable para equipar (personaje/accesorio) o seleccionar
    emote; los emotes con 5 equipados no son clicables;
  - muestra contador de cantidad y marca **New** si procede.
- En Gallery el botón de colección (`atlas-collect`) aparece en todos los
  ítems con sesión para marcar/desmarcar `is_collect` (1/0) y ver el contador
  de posesión.
- Igual que en Backpack: rejilla virtualizada, miniaturas del atlas con marco
  de rareza, nombre con marquesina y popup de vista previa al seleccionar.
- Mientras cargan atlas o bolsa se muestra el loader; si falla la carga, la
  lista queda vacía y se reintenta al abrir.

### 8.4 Synthesis / Síntesis (`MainPanelExchangeTab`)

- Dos pestañas (`synthesis_tab_upgrade`, `synthesis_tab_same`):
  1. **Enhance Synthesis** (`upgrade`): **10** ítems de la misma categoría y
     rareza → **1** ítem aleatorio de **mayor** rareza.
  2. **Same-Tier Synthesis** (`same`): **5** ítems de la misma categoría y
     rareza → **1** ítem aleatorio de la **misma** rareza.
- Textos explicativos: "Materials Needed" y `synthesis_text_2` /
  `synthesis_text_3`.
- Controles: selector de **Type** (Character / Accessory / Emote), selector de
  **Rarity**, lista de materiales con slots llenos/vacíos
  (`synthesis-item--filled`), botón **Select All** (`synthesis_one_click`) y
  botón **Synthesize** (`synthesis_submit`, deshabilitado si no procede).
- Al pulsar un slot se abre un **popup selector** del atlas filtrado por tipo
  y rareza, con búsqueda por lista y clic para añadir/quitar; el mismo
  inventario alimenta la lista.
- Validaciones visibles:
  - "Please select collectibles of the same type and rarity for Synthesis!"
  - "Insufficient collectibles for Synthesis."
  - éxito: **"Synthesis successful."** con animación/pop del resultado
    (`synthesis-success`, `synthesis-atlas-pop`), y refresco de bolsa/atlas.
- Estados: carga, error de atlas con **Retry** (`update_retry`), listas
  vacías.

### 8.5 Multiplayer / Multijugador (`MainPanelRoomTab`)

- Acciones de entrada (cuando no está en sala):
  - **Create Room** (`rooms_create`).
  - Campo **Enter Room ID** + botón **Join Room** (`rooms_join`).
  - **Randomly Join Room** (`rooms_random_join`).
  - Si el servicio no está disponible: **Multiplayer Currently Unavailable**
    (`rooms_unavailable`).
- Dentro de una sala:
  - Cabecera **Room ({current}/{max})** (`rooms_member_count`) y **Room ID:**
    con botón de copiar (mensajes "Copied successfully" / "Copy failed").
  - **Leave Room** (`rooms_leave`).
  - Interruptor **Public Room** (`rooms_public`) con explicación de que otros
    jugadores pueden unirse por emparejamiento aleatorio; solo el anfitrión
    puede cambiarlo.
  - Interruptor **Only Show My Desktop Pet** (`rooms_only_show_self`).
  - Lista de **miembros**: nickname, etiqueta **Host** para el anfitrión,
    indicador **Offline**, botón de visibilidad del gato en el escritorio y,
    para el anfitrión, **Kick** y **Transfer Host**.
  - Confirmaciones modales para expulsar ("Are you sure you want to remove
    this player from the room?") y transferir anfitrión ("Are you sure you
    want to transfer host to this player?"), con texto **Confirm**.
- Avisos de estado: "You have become the host.", "The host has disbanded the
  room.", "You have been removed from the room.", "Disconnected from the
  server. Please log in again.".
- Transporte: Socket.IO sobre WebSocket (`/socket.io` por defecto, token en
  query), con reconexión; eventos `rc`/`rj`/`rl`/`ro`/`rd` para cambios de
  miembros, acciones, aspecto y estado; el estado de sala se comparte entre
  las ventanas por eventos `cat-panel-*`.
- Los gatos de los miembros aparecen en la ventana principal; sus emotes se
  pintan como burbujas locales en la fila de amigos.

## 9. Settings / Ajustes (`SettingsModule`)

Panel de una sola columna con scroll (`panel-content`), secciones separadas
por bloques. Orden y comportamiento observados:

| Bloque | Control | Texto visible (EN / ES) | Comportamiento / rango |
|---|---|---|---|
| Cabecera | Nickname + **Total Clicks** | `setting_nickname` "Nickname" / "Apodo"; `setting_total_click` "Total Clicks" / "Total de clics" | Solo lectura; el nickname por defecto es "Rover" / "Errante". |
| Canje | Campo + botón Confirm | `setting_redeem_code` "Redemption Code"; `setting_code_placeholder`; `setting_code_sure` "Confirm" / "Confirmar" | Envía código de canje; éxito "Redeemed" / "Canjeado correctamente"; error de API/toast si falla. |
| Inicio | Switch | `setting_auto_launch` "Launch at Startup" / "Iniciar automáticamente con el sistema" | Usa autostart nativo (con modo elevado si aplica); si falla: "Failed to set Launch at Startup." |
| Barra de tareas | Switch | `setting_show_taskbar_icon` "Show Taskbar Icon" + tip "Enable this option for OBS capture." / "Mostrar el icono en la barra de tareas" | Muestra/oculta el icono en la barra de tareas. |
| Arrastre | Switch | `setting_window_penetrate` "Disable Dragging" + tip / "Desactivar arrastre" | Impide arrastrar el pet. |
| Pet | Atajo + switch | `setting_toggle_pet` "Hide Desktop Pet" + tip / "Ocultar mascota de escritorio" | Graba atajo para mostrar/ocultar; el switch refleja si el pet está oculto. |
| Modo juego (grupo) | Switchs | Título `setting_game_mode_settings` "Game Mode Settings" / "Ajustes del modo juego"; `setting_game_mode` "Game Mode"; `setting_auto_game_mode_fullscreen` + tip; `setting_disable_pointer_monitoring` + tip. | Modo juego manual; auto al detectar app a pantalla completa (activado por defecto); pausa monitorización del puntero (desactiva cofres). |
| Aspecto | Switchs | `setting_always_on_top` + tip; sección `setting_random_outfit` "Random Desktop Pet Outfit": `setting_random_character` + tip, `setting_random_accessory` + tip; `setting_hover_auto_hide` + tip; `setting_always_show_chest` + tip; `setting_random_emote_on_input` + `setting_random_emote_probability_tip`. | Siempre encima; random char/acc cada 30 min; semitransparente al hover (opacidad 0,4); mostrar siempre cuenta atrás de cofres; slider de probabilidad 0–50 % (default 5). |
| Tamaño/opacidad | Sliders | `setting_window_opacity` "Desktop Pet Transparency" / "Ajuste de transparencia de la mascota"; `setting_pet_scale` "Desktop Pet Size" / "Tamaño de la mascota". | Opacidad 0–100 (default 100); escala 50–200 (default 100), con vista previa en vivo. |
| Pantalla | Atajo + botón | `setting_screen` "Display: <n>"; `setting_screen_btn` "Switch Display"; `setting_screen_tips` "Toggle with F8" (dinámico) | Cambia de monitor; muestra el atajo configurado. |
| Idioma | Select | `setting_language` "Language" / "Idioma"; opciones: English, 繁體中文, 日本語, 한국어, Français, Deutsch, Español, Português, ภาษาไทย, 简体中文 | Persiste locale y recarga textos/diccionarios; el selector puede ocultarse según estado del SDK. |
| Versión | Botones | `setting_version` "Current Version" + vX.Y.Z; `setting_version_check_btn` "Check for Updates"; `setting_clear_cache` "Reset App" / "Restablecer aplicación". | Comprueba actualizaciones (descarga/instala con ventana `/update`); Reset App pide confirmación (`setting_clear_cache_confirm` / descripción / `setting_clear_cache_restart` "Clear and Restart"), borra caché y ajustes, reinicia y exige login. |
| Registros | Botón | `setting_view_log` "View Logs" / "Ver registros" | Abre la carpeta de logs; si falla: "Failed to open log folder." |
| Cuenta | Botones | `setting_logout` "Log Out" / "Cerrar sesión"; `setting_switch_character` "Switch Character" / "Cambiar personaje"; `setting_login` "Log In" / "Iniciar sesión"; `setting_exit` "Exit" / "Salir". | Cierra sesión, reabre selector de personaje, inicia sesión o sale de la app. |
| Legal | Enlaces | `setting_copyright` "Copyright ©KURO GAMES. ALL RIGHTS RESERVED."; `setting_copyright_agreement` "Terms of Service"; `setting_copyright_privacy` "Privacy Policy"; `setting_copyright_child_privacy` (oculto si `null`); `setting_copyright_email` "Contact:" + email de soporte; `setting_copyright_opensource` "Open Source Licenses" (`app://oss-notice`). | Abre enlaces externos o ventanas internas (`/about`, `/oss-notice`). |

Además:

- **About** (`/about`): título "About Wuwa Tappo" localizado, contenido HTML
  de `about_content` (vacío en 1.0.6), botón **Close** y casilla "Do not show
  again" (`about_startup_skip`) para no mostrarlo al arrancar.
- **Open Source Licenses** (`/oss-notice`): lista de componentes/licencias
  desde el bundled o remoto (`ossNoticeData`), con aviso de fallback si el
  remoto no está disponible.
- Todos los errores de red/API se muestran como toasts/mensajes temporales
  (`/toast`); los códigos de error se traducen con claves `code.<n>`.

## 10. Actualizaciones (`/update`) y ventanas auxiliares

- La app comprueba actualizaciones de forma silenciosa al iniciar y
  periódicamente cuando hay red; al encontrar una nueva versión abre o
  actualiza `/update`.
- Ventana `/update`:
  - **New version v{version} available** / `update_current_version`
    "Current version v{version}";
  - notas de versión (`update_notes`, "Update Details"); si no hay:
    "No update notes available.";
  - badge **Mandatory Update** / "Actualización obligatoria" cuando es
    forzada; en ese caso el resto de la app queda bloqueada con
    `update_force_lock_hint`;
  - botón **Confirm Update** (`update_confirm`) con aviso
    `update_confirm_hint`; al confirmar descarga con progreso
    (`update_downloading`, `update_downloading_progress` con `{percent}%`),
    instala (`update_installing`) y reinicia;
  - estados de error con **Retry** (`update_failed_retry`): fuente no lista,
    timeout de instalación, URL de instalador/página vacía, apertura fallida,
    etc.;
  - modo manual (`update_manual_hint` + **Download Installation Package** /
    `update_download_installer`) cuando la versión actual no permite
    actualización online;
  - textos de error adicionales: `update_source_not_ready`,
    `update_no_pending`, `update_install_timeout`,
    `update_download_page_missing`, `update_installer_url_missing`,
    `update_open_download_failed`, `update_download_opened_exiting`,
    `update_installer_opened_exiting`; botón **Cancel** (`update_cancel`).
- `/installer` y `/uninstaller` comparten los textos localizados del
  instalador (validaciones de ruta de instalación, progreso, desinstalación
  silenciosa NSIS, diálogos de app en ejecución, etc.).
- `/toast`: ventana de una sola capa para mensajes flotantes.
- Diálogos de confirmación genéricos: **Confirm/Cancel** y opción **Do not
  show again** (p. ej. reset, expulsar, transferir, cambio de personaje).
  Textos exactos EN/ES del diálogo de cambio de personaje:
  `role_switch_emote_confirm_message`, `role_switch_emote_confirm_dont_remind`,
  `role_switch_emote_confirm_ok` ("Confirm" / "Confirmar cambio") y
  `role_switch_emote_confirm_cancel`.
- Además: `setting_version_new_confirm` ("New version available: v{version}"),
  `rooms_input_required` ("Please enter the room number."), `rooms_member_default`
  ("Member {id}") y el manifest de salas (`rooms_title`, `rooms_input_placeholder`,
  `rooms_member_count`, etc.) ya listados en §8.5.

## 11. Idiomas y textos visibles

- 10 idiomas en el selector: `zh` (简体中文), `en` (English), `tw`
  (繁體中文), `jp` (日本語), `kr` (한국어), `de` (Deutsch), `es` (Español),
  `fr` (Français), `pt` (Português), `th` (ภาษาไทย).
- El diccionario de la app incluye ~280 claves por idioma; los nombres de
  personajes, series y accesorios se resuelven además desde el diccionario
  remoto `/app/dict/<lang>.json` y, si falta, desde el catálogo o alias
  (`Personaje N`/`Accesorio N`).
- Excepciones observadas en 1.0.6: la selección de método de login y el
  formulario UID tienen varios textos hardcodeados en chino; el aviso de
  error de cambio de pantalla del nativo también aparece en chino en logs.
- El resumen de nombres de personajes/series y rarezas está en
  `docs/skins-accessories-rarity-1.0.6.md`.

## 12. Estados bloqueado / desbloqueado

| Elemento | Estado bloqueado | Cómo se desbloquea |
|---|---|---|
| Cofre | Botón bloqueado/aviso de clics insuficientes si total < 1000; cuenta atrás si está en cooldown. | Alcanzar 1000 clics acumulados; esperar 30 min tras reclamar. |
| Cofre derecho | Entre 1000 y <2000 clics solo un cofre; el lado alterna. | Alcanzar 2000 clics acumulados. |
| Módulos de sesión (bag/atlas/synthesis/room) | Datos vacíos o piden login (`cat-panel-request-login`) sin sesión. | Iniciar sesión. |
| Ítem de galería | `unowned`: atenuado, no clicable. | Se posee (`quantity > 0`) o se marca `is_collect`. |
| Emote | No clicable si ya hay 5 equipados; aviso `bag_emote_max_limit`. | Quitar un emote equipado. |
| Preset | No editable sin sesión; guardar deshabilitado si no hay cambios o se está guardando. | Iniciar sesión y modificar personaje/accesorio/emotes. |
| Modo juego / passthrough | Interacciones y cofres desactivados. | Desactivar modo juego / arrastre. |
| App con actualización forzada | Todo bloqueado con `update_force_lock_hint`. | Completar la actualización. |
| Multijugador | "Multiplayer Currently Unavailable" si el servicio no está listo. | Servicio disponible y sesión iniciada. |
| Filtro de idioma/diccionario | Nombres caen a alias/catálogo si falla el diccionario remoto. | Reintento automático/carga correcta. |

## 13. Animaciones y efectos (resumen)

| Efecto | Dónde | Detalles |
|---|---|---|
| Apertura/cierre del abanico de emotes | Pet | 0,52 s, escalonado 45 ms, easing con rebote; respeta `prefers-reduced-motion`. |
| Burbuja de emote local | Pet y gatos de sala | Flota y desaparece en 1 s (`local-emotion-float-up`). |
| Pulso de clic/tecla | Pet | Pequeño "pop" visual + texto `game_mode_entered/exited` al cambiar modo. |
| Carga de sprites | Pet y amigos | Placeholder animado + fade de capas 0,15 s. |
| Miniaturas de ítems | Panel | Carga lazy con fade; marco de rareza 1–4; marca New. |
| Pestañas del panel | Panel | Indicador deslizante con física (resortes) `atlas-tab-slider`. |
| Drag & drop de emotes | Backpack | Fantasma siguiendo el puntero, slot destino resaltado, umbral 8 px. |
| Drop de recompensa | Pet | Secuencia de capas (base, premio, rayos, estrellas, lazo) al reclamar cofre. |
| Cuenta atrás de cofre | Pet | Barra SVG animada con transición 0,9 s y texto de tiempo. |
| Pulso de botón de cofre | Pet | `reward-btn-press` 0,48 s + estados open/loading. |
| Loader del panel | Panel | Spinner `panel-data-loading-rotate`. |
| Marquesina de nombres | Panel | Desplazamiento `atlas-name-scroll` para nombres largos. |
| Toasts/diálogos | Global | Ventana `/toast` y modales con backdrop; fade/scale. |
| Cambio de pantalla | Global | Transición coordinada entre ventanas (sin corte visible; restaura posición y tamaño). |

## 14. Detalles técnicos útiles para portar

- **Constantes clave** (1.0.6): clics para cofre `1000`; umbral de segundo
  cofre `2000`; cooldown `30 min`; escala del pet `50–200` (default `100`);
  opacidad `0–100` (default `100`); probabilidad de emote aleatorio `0–50`
  (default `5`); tamaño base del pet `200 px`; huecos de emote `5`; presets
  máx. `10` (mínimo visual `5`); TTL de `state` OAuth `900 s`; cambio aleatorio
  de aspecto `30 min`; hover auto-hide `0,4` de opacidad.
- **Rutas**: hash router (`#/`, `#/panel`, `#/login`, `#/update`, `#/toast`,
  `#/oss-notice`, `#/about`, `#/installer`, `#/uninstaller`).
- **Ventanas**: principal siempre viva; panel y login/update/about/oss se
  abren y cierran por comandos nativos; el panel se sincroniza por eventos
  (`cat-panel-*`).
- **Entrada**: no se guarda ni registra la tecla pulsada; solo se cuenta
  actividad y se envía el total acumulado al servidor en lotes.
- **Coherencia de assets**: el frontend usa preferentemente los atlas de
  `appearance_asset.json` para miniaturas y previews, y las capas
  `character/<fileKey>_{head,body}_<action>.png` + `accessory/<fileKey>.png`
  para el pet; ver `docs/assets-audit.md` para el orden de capas y el detalle
  de los cofres (`§9.1` y `§9.7`).
- **Comportamiento observado vs. documentación de producto**: el rango de
  escala de la app Windows es 50–200 % (el proyecto Go usa 0.25–2.0 por
  requisito propio); el umbral de cofre (1000 clics) y el cooldown (30 min)
  son constantes del cliente 1.0.6 y pueden cambiar si el servidor/versión lo
  hace.

## 15. Pendiente de verificar en cada versión

- Textos exactos y disponibilidad de idiomas (el bundle y los diccionarios
  remotos cambian con el CDN).
- Umbrales de cofre, cooldown, probabilidad de emote y multiplicadores de
  síntesis (5/10) si se actualizan en el servidor o en la app.
- Lista de servidores/roles del login global y el flujo exacto del SDK de
  pasarela (puede depender de la región y de cambios en Kuro SDK).
- Comportamiento nativo exacto de los submenús de tamaño/opacidad y de la
  bandeja (el frontend solo envía etiquetas y valores; el dibujo del menú es
  Rust/Tauri).
- Cambios en assets, rarezas y nombres (ver documentos de assets y
  `docs/protocol.md`).
