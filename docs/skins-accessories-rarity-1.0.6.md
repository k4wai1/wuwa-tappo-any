# Skins de personaje, accesorios y rarezas — Wuwa Tappo 1.0.6

> **Nota de versión:** todo lo de este documento se auditó sobre **Wuwa Tappo
> 1.0.6** (bundle web del instalador oficial, catálogo cacheado y API pública).
> Los nombres, hashes, recuentos, UUIDs de CDN y rarezas **deben confirmarse
> para cada versión soportada** antes de darlos por válidos: el catálogo, el
> diccionario de nombres y el atlas se sirven desde el CDN y cambian sin
> actualizar la app (`assets_json_ts`). Aquí no se guardan binarios, PNG,
> tokens ni identificadores de cuenta.
>
> Documentos relacionados: `docs/assets-inventory.md` (inventario del
> `.exe`), `docs/assets-audit.md` §9.7 (cofres, efectos y burbuja) y
> `docs/protocol.md` (endpoints y catálogo).

## 1. Resumen

La app original separa tres cosas que no hay que confundir:

1. **Imagen del pet / skin** (`character_skin`): capas PNG del personaje que
   se componen en el escritorio. Salen del catálogo remoto
   `appearance_asset.json` (`character/<uuid>.png` + `body1..3`/`head1..2`).
2. **Miniatura de galería** (`*_atlas`): PNG ya compuesto para la rejilla de
   la galería, servido desde `character_atlas/`, `accessory_atlas/` o
   `emote_atlas/`. La UI de la app original **usa preferentemente el atlas**,
   no las capas del pet.
3. **Metadatos de presentación** (nombre, tipo, serie y rareza): no viven en
   `appearance_asset.json`; el nombre sale del diccionario de idioma
   (`/app/dict/<lang>.json`) y la rareza de `GET /api/common/atlas` (también
   de `bags/list` y de la respuesta de cofres).

El `.exe` (BYO-EXE) solo trae un **subconjunto offline** para la vista previa
local: dos skins de Rover, Abby, nueve emotes y las miniaturas de marco. El
resto se descarga bajo demanda tras el login.

## 2. Dónde están los archivos

### 2.1 Empaquetados en el instalador (BYO-EXE)

El frontend Tauri se emite como `assets/<nombre-lógico>-<hash>.png`. Vite
conserva el nombre lógico y añade 8 caracteres de hash. El bundle declara 34
módulos locales en `index-0FdLwWnc.js` (`localRoleAssetModules`), usados como
fallback cuando el host de assets es `__local_role_assets__` (modo local /
vista previa sin CDN):

| Grupo lógico | Entradas | Ejemplos de nombre lógico |
|---|---:|---|
| `character/` (capas) | 12 | `role_1501_1001.png`, `role_1501_1001_body_1..3.png`, `role_1501_1001_head_1..2.png`, ídem `role_1502_1001` |
| `character_atlas/` | 2 | `role_1501_1001.png`, `role_1502_1001.png` |
| `accessory/` | 1 | `accessory_1000.png` |
| `accessory_atlas/` | 1 | `accessory_1000.png` |
| `emote/` | 9 | `emote_angry.png`, `emote_effort.png`, `emote_happy.png`, `emote_idle.png`, `emote_pain.png`, `emote_stunned.png`, `emote_surprised.png`, `emote_threaten.png`, `emote_triumph.png` |
| `emote_atlas/` | 9 | los mismos nombres que `emote/` |

Nombres finales observados en el `manifest.json` de la copia truncada
(105 assets; la tabla no incluye los cuatro `role_*` ni las variantes
`*_atlas` que faltan en esa copia):

| Archivo emitido | Dim. | Bytes |
|---|---:|---:|
| `assets/role_1501_1001-B7Jun5uv.png` | 560×560 | 29 468 |
| `assets/role_1501_1001_body_2-2Sc2anyE.png` | 560×560 | 10 273 |
| `assets/role_1501_1001_head_1-DcDYrJQZ.png` | 560×560 | 24 158 |
| `assets/role_1501_1001_head_2-DzXpli8b.png` | 560×560 | 25 644 |
| `assets/role_1502_1001-D-TWsCaa.png` | 560×560 | 33 244 |
| `assets/role_1502_1001_body_1-DTr2AI-2.png` | 560×560 | 9 959 |
| `assets/role_1502_1001_body_2-D0-uX2J8.png` | 560×560 | 10 035 |
| `assets/role_1502_1001_body_3-mSXf9mwW.png` | 560×560 | 9 827 |
| `assets/role_1502_1001_head_1-I3MQ1g5X.png` | 560×560 | 28 023 |
| `assets/role_1502_1001_head_2-D99D0ANJ.png` | 560×560 | 28 453 |
| `assets/accessory_1000-CIBN2otw.png` | 560×560 | 14 540 |
| `assets/emote_angry-0NPaMRoN.png` | 560×560 | 25 967 |
| `assets/emote_effort-BpXjyIRa.png` | 560×560 | 25 939 |
| `assets/emote_happy-DbeXE30w.png` | 560×560 | 24 224 |
| `assets/emote_idle-CuKYElgo.png` | 560×560 | 24 672 |
| `assets/emote_pain-BsEvBL_J.png` | 560×560 | 26 660 |
| `assets/emote_stunned-BZGSbuwi.png` | 560×560 | 24 907 |
| `assets/emote_surprised-VoLgChQ8.png` | 560×560 | 25 646 |
| `assets/emote_threaten-m1WdXRA1.png` | 560×560 | 24 720 |
| `assets/emote_triumph-Cw1-2rLg.png` | 560×560 | 25 556 |
| `assets/atlas-thumb-1-BLGUkvwT.png` | 110×97 | 6 623 |
| `assets/atlas-thumb-2-CSkXBHLD.png` | 110×97 | 6 738 |
| `assets/atlas-thumb-4-CDuzFic3.png` | 110×97 | 6 837 |
| `assets/synthesis-caidai-By6O7BNV.png` | 274×196 | 5 870 |
| `assets/synthesis-circle-DvePk23l.png` | 264×264 | 13 252 |
| `assets/synthesis-success-1-DqKfhVZY.png` | 79×75 | 4 177 |
| `assets/synthesis-success-4--FpNJkXG.png` | 79×75 | 4 288 |

Notas de esta copia:

- El inventario del `.exe` completo (`docs/assets-inventory.md`) cuenta
  **14 archivos `role_*`** y **9 `emote_*`**: los 12 PNG de capas de las dos
  skins de Rover más los 2 PNG de `character_atlas/` (mismo nombre lógico).
  Faltan en la copia truncada `role_1501_1001_body_1`, `role_1501_1001_body_3`
  y los dos `character_atlas/role_*.png`.
- `atlas-thumb-3` no está en la copia truncada, pero el CSS referencia
  `assets/atlas-thumb-3-Cf7ixdnU.png` (110×97) y el inventario completo cuenta
  los cuatro marcos.
- `accessory_atlas/accessory_1000.png` y los 9 `emote_atlas/*.png` existen como
  módulos lógicos; no aparecen en el manifiesto de la copia truncada.
- `internal/extractor` escribe estos archivos en el directorio XDG y los indexa
  en `manifest.json`. `internal/assetcache` sabe resolver el nombre lógico
  `character/role_1501_1001_body_1.png` contra el archivo emitido
  `assets/role_1501_1001_body_1-<hash>.png`.

### 2.2 Catálogo remoto (`appearance_asset.json`)

Tras el login, la app resuelve el host con
`GET /api/common/activity-config` y encadena:

```
{assets_host}/app/json-host/appearance_asset_host.json
  → {assets_host}/app/asset-json/appearance_asset.json?t=<epoch_s>
```

El catálogo cacheado de 1.0.6 (720 013 B) tiene seis mapas indexados por ID de
apariencia:

| Mapa | Entradas | Prefijo de `url` |
|---|---:|---|
| `character_skin` | 272 | `character/<uuid>.png?v=<ts>` |
| `accessory` | 135 | `accessory/<uuid>.png?v=<ts>` |
| `emote` | 522 | `emote/<uuid>.png?v=<ts>` |
| `character_skin_atlas` | 272 | `character_atlas/<uuid>.png?v=<ts>` |
| `accessory_atlas` | 135 | `accessory_atlas/<uuid>.png?v=<ts>` |
| `emote_atlas` | 522 | `emote_atlas/<uuid>.png?v=<ts>` |

Campos reales:

- `character_skin`: `url`, `game_role_id`, `offset_x`, `offset_y`,
  `my_offset_x`, `my_offset_y`, y **siempre** las cinco capas `body1`,
  `body2`, `body3`, `head1`, `head2`, cada una con sus propios
  `url`/`offset_*`/`my_offset_*` (las 272 entradas tienen las 5 capas).
- `accessory` y `emote`: `url`, `game_role_id`, `offset_*`, `my_offset_*`
  (los 135 accesorios traen `game_role_id: 0`; son universales).
- `*_atlas`: `url`, `height_light_id`, `game_role_id`, `offset_*`,
  `my_offset_*`. **La clave del mapa de atlas no es la clave de la skin**; el
  vínculo es `height_light_id` = ID de la skin. `getAppearanceAtlasById`
  devuelve la entrada por su propia clave, y
  `findAppearanceAtlasByHeightLightId` la busca por `height_light_id`.
- Todos los `height_light_id` de los 272 atlas de personaje coinciden con una
  skin existente; los 135 de accesorio también existen en `accessory`.
- Las URLs de assets son públicas (sin token, cookie ni firma); solo llevan
  `?v=<ts>` para caché.

## 3. Cómo resolvía la imagen la UI original

Cadena principal (`resolveBagAppearanceImageUrl`, `index-0FdLwWnc.js`):

1. Normaliza el tipo (`character_skin`/`accessory`/`emote`).
2. Intenta el **atlas** por `asset_id` (`getAppearanceAtlasById`), luego por el
   `atlas.url` embebido en la skin y, en último término, por
   `height_light_id`; también puede buscar por `fileKey` (nombre sin `.png`).
3. Si no hay atlas, cae a la imagen base con `appearanceAssetPath`, que mapea
   el tipo a la carpeta de atlas:
   `character_skin→character_atlas`, `accessory→accessory_atlas`,
   `emote→emote_atlas`.
4. La URL final se construye contra `assets_host` si no es absoluta.

Consecuencia: **el nombre lógico no es la ruta del CDN**. En el CDN las
imágenes son UUID; los nombres `role_*`/`accessory_*`/`emote_*` solo existen en
el paquete local y en el campo `asset_name` del atlas (que se usa para buscar
en el diccionario y para derivar rol/serie, no como URL).

Para el pet, en cambio, se usan las capas de `character_skin` con
`getCharacterSkinLayer` (`body1..3`, `head1..2`) y la acción normalizada
(`body` 1/2/3; `head` 1/2).

## 4. Nombres visibles (inglés y español)

### 4.1 Diccionario

El host del diccionario se obtiene de
`{assets_host}/app/json-host/dict_host.json`, que devuelve un mapa
`{"url": {"en": ".../app/dict/en.json?t=...", "es": ".../app/dict/es.json?t=...", ...}}`
para `de, en, es, fr, jp, kr, pt_br, th, tw, zh`. El JSON de cada idioma
contiene las secciones `character`, `series`, `accessory`, `emote`, `default`
(códigos de error) y `web` (textos largos). El diccionario ES/EN de 1.0.6
trae 68 entradas de personaje, 6 de serie, 135 de accesorio y 18 de emote.

### 4.2 Reglas de resolución

`resolveAssetDisplayName(type, assetName)` decide por tipo:

- **Skin de personaje** (`resolveCharacterSkinDisplayName`):
  1. busca `asset_name` exacto o con `.png` en `character` (así se resuelven
     los nombres propios de skins especiales);
  2. si no existe, parsea `role_<roleId>_<seriesId>` y compone
     `character[roleId] + "・" + series[seriesId]`.
- **Accesorio** (`resolveAccessoryDisplayName`): busca el nombre exacto y, si
  falla, parsea `accessory_<id>` y usa `accessory[id]`.
- **Emote** (`resolveEmoteDisplayName`): nombre exacto (incluye las entradas
  precompuestas de Abby) o `role[roleId] + "・" + emote[code]`.
- **Rol suelto**: `character[roleId]` o la clave i18n `select_role_<roleId>`.

El separador visual es **`・`** (U+30FB), no un guion ni un punto medio
tipográfico. Los nombres se muestran en la rejilla (`BagAtlasItemName`) y en
los avisos de recompensa (`reward_item_new_character`,
`reward_item_new_accessory`, `reward_item_new_emote`, `reward_item_duplicate`).

### 4.3 Ejemplos reales 1.0.6 (EN / ES)

| `asset_name` | Inglés | Español |
|---|---|---|
| `role_1501_1001.png` | `Rover (Male)・Classic` | `Errante (Masculino)・Clásico` |
| `role_1502_1001.png` | `Rover (Female)・Classic` | `Errante (Femenino)・Clásico` |
| `role_1107_1001.png` | `Carlotta・Classic` | `Carlotta・Clásico` |
| `role_1501_1007.png` | `Perpetual Spark (Male)` | `Fuego estelar perpetuo (M)` |
| `role_1502_1007.png` | `Perpetual Spark (Female)` | `Fuego estelar perpetuo (F)` |
| `accessory_1001.png` | `Iceglint Dancer` | `Bailarina Geliófila` |
| `accessory_1003.png` | `Mining Drone` | `Dron Minero` |
| `emote_angry.png` | `Abby · Angry` | `Abby · Enojarse` |
| `emote_1501_angry.png` (composición) | `Rover (Male)・Angry` | `Errante (Masculino)・Enojarse` |

Ojo: las entradas precompuestas del diccionario usan ` · ` (punto medio con
espacios), mientras que la composición de rol + serie/emote usa `・` (U+30FB,
sin espacios).

Cobertura comprobada: los 57 `role_id` del catálogo y los 135
`accessory_id` tienen entrada en `character`/`accessory`; los 10 nombres
propios de skin especial (`role_*_1007`) están en `character` como claves
`role_<id>_1007.png` y por eso tienen prioridad sobre la composición
personaje + serie.

### 4.4 Etiquetas de UI (EN / ES)

| Clave | Inglés | Español |
|---|---|---|
| `tab_character` | Character | Personaje |
| `tab_accessory` | Accessory | Accesorio |
| `tab_emote` | Emote | Emoji |
| `select_type_character` | Character | Personaje |
| `select_type_accessory` | Accessory | Accesorio |
| `select_type_emote` | Emote | Emoji |
| `select_role` | Character | Personaje |
| `select_series` | Series | Serie |
| `select_rarity` | Rarity | Rareza |
| `select_rarity_common` | Common | Común |
| `select_rarity_uncommon` | Uncommon | Poco común |
| `select_rarity_rare` | Rare | Raro |
| `select_rarity_epic` | Epic | Épico |

## 5. Rarezas

### 5.1 Origen y normalización

`appearance_asset.json` **no** incluye rareza. La rareza llega de:

- `GET /api/common/atlas` (sin auth) para la galería: 929 entradas
  `{asset_id, asset_name, asset_code, asset_type, star_level, region_code,
  series_name, rarity}`;
- `POST /api/frontend/bags/list` (auth) para la bolsa;
- `POST /api/frontend/chests/open` como `rarity_type` en la recompensa.

La API mezcla mayúsculas y minúsculas (`common` en unas entradas y `Uncommon`,
`Rare`, `Epic` en otras). El cliente aplica `normalizeBagRarity` (trim +
`toLowerCase`) antes de comparar, agrupar o pintar. `star_level` viaja en el
contrato pero en la muestra de 1.0.6 es **0 en las 929 entradas**; la rareza
útil para la UI es `rarity`.

### 5.2 Recuentos reales 1.0.6

| Tipo de atlas | `common` | `uncommon` | `rare` | `epic` | Total |
|---|---:|---:|---:|---:|---:|
| `character_skin_atlas` | 148 | 76 | 38 | 10 | 272 |
| `accessory_atlas` | 63 | 45 | 27 | 0 | 135 |
| `emote_atlas` | 294 | 171 | 57 | 0 | 522 |
| **Total** | **505** | **292** | **122** | **10** | **929** |

Desglose de skins por serie (`asset_code` del atlas):

| Serie | Rarezas | Total |
|---|---|---:|
| `1001` (Classic / Clásico) | 57 `common` | 57 |
| `1002` | 7 `common`, 38 `rare` | 45 |
| `1003` | 2 `common`, 38 `uncommon` | 40 |
| `1004` | 40 `common` | 40 |
| `1005` | 40 `common` | 40 |
| `1006` | 2 `common`, 38 `uncommon` | 40 |
| `1007` | 10 `epic` (las 10 skins con nombre propio) | 10 |

Accesorios: `common` = IDs 1000–1062, `uncommon` = 1063–1107, `rare` =
1108–1134 (27). No hay accesorios `epic` en 1.0.6.

### 5.3 Rareza → nivel → PNG y efectos

La app original usa la rareza como nivel 1–4 en tres sitios:

1. **Marco de la miniatura de galería** (`atlas-thumb--<rarity>`):

   | Rareza | Nivel | Archivo (bundle) | Dim. |
   |---|---|---:|---|---:|
   | `common` | 1 | `assets/atlas-thumb-1-BLGUkvwT.png` | 110×97 |
   | `uncommon` | 2 | `assets/atlas-thumb-2-CSkXBHLD.png` | 110×97 |
   | `rare` | 3 | `assets/atlas-thumb-3-Cf7ixdnU.png` | 110×97 |
   | `epic` | 4 | `assets/atlas-thumb-4-CDuzFic3.png` | 110×97 |

   El PNG es a la vez `background-image` y `mask-image` del contenedor; la
   imagen real del ítem se pinta dentro. `rare` no estaba en la copia truncada
   y se tomó del nombre referenciado por el CSS.

2. **Miniatura de síntesis** (`synthesis-thumb--<rarity>`):

   | Rareza | Archivo / origen | Dim. |
   |---|---|---:|
   | `common` | `assets/synthesis-success-1-DqKfhVZY.png` | 79×75 |
   | `uncommon` | PNG inline base64 en `index-DgN7tvXV.css` | 79×75 |
   | `rare` | PNG inline base64 en `index-DgN7tvXV.css` | 79×75 |
   | `epic` | `assets/synthesis-success-4--FpNJkXG.png` | 79×75 |

   Los dos inline pesan 4 088 B (`uncommon`, SHA-256 `008b822d…`) y 4 025 B
   (`rare`, SHA-256 `b643af95…`), por eso no aparecen como archivos emitidos.

3. **Cofres y recompensa**: `chestDropLevel` mapea
   `common→1`, `uncommon→2`, `rare→3`, `epic→4` (desconocido→1) y
   `chestDropFxUrlsForLevel` elige bases, estrellas, cintas y rayos de cada
   nivel. El inventario completo de esos PNG, el orden DOM, los colores del
   label y la animación están ya en `docs/assets-audit.md` §9.7.2.

Otros usos:

- Orden de agrupación/ordenación de bolsa:
  `["epic", "rare", "uncommon", "common"]`.
- Analítica: `resolveTrackItemRarity` envía `epic→"3"`, `rare→"2"`,
  `uncommon→"1"`, resto→`"0"`.
- La rejilla de la galería agrupa por rareza (`atlas-group`), pinta el marco
  correspondiente y, si el ítem no está poseído, lo marca como bloqueado.

## 6. Hallazgos para el port en Go

- El nombre visible **no** está en `appearance_asset.json`: la app original lo
  compone con `/app/dict/<lang>.json`. Si el port solo lee
  `name`/`title`/`label` del catálogo, no encontrará nombres y acabará usando
  los alias `Personaje N`/`Accesorio N`. Para mostrar los nombres reales hay
  que cachear el diccionario EN/ES (o los campos ya resueltos) además del
  catálogo de imágenes.
- Para miniaturas, usar el **atlas** (`*_atlas` por `asset_id` y, si hace
  falta, por `height_light_id`), no las capas del pet.
- La rareza no debe deducirse del `asset_name` ni de la serie de forma
  hardcodeada: llega de `/api/common/atlas` (y de `bags/list`), con
  normalización a minúsculas.
- Los cuatro marcos `atlas-thumb-1..4` y los `synthesis-success` son assets
  pequeños y estables del paquete; conviene extraerlos del BYO-EXE, no
  pedirlos al CDN.

## 7. Checklist para validar otra versión

1. Confirmar `assets_json_ts` y el SHA-256 del instalador; no asumir 1.0.6.
2. Recontar mapas de `appearance_asset.json` (se esperan 272/135/522 y sus
   atlas) y comprobar que todas las skins traen las 5 capas.
3. Volver a pedir `GET /api/common/atlas` y recalcular la tabla de rarezas;
   verificar si `star_level` empieza a usarse.
4. Descargar `dict_host.json` y los diccionarios EN/ES: comprobar cobertura de
   los `role_id`/`accessory_id` vigentes y las claves especiales
   `role_*_1007`.
5. Comparar los nombres emitidos por Vite en el `.exe` completo (los 14
   `role_*`, 9 `emote_*`, `atlas-thumb-3` y variantes `*_atlas` que faltan en
   la copia truncada) y actualizar esta tabla si cambian los hashes.
