# Inventario de assets — Wuwa Tappo 1.0.6

Metadatos obtenidos con `internal/extractor` a partir del instalador oficial
`WuwaTappo-global_1.0.6_x64-setup.exe`
(SHA-256 `ed5ea0871b1fca6cc86d41d7fe7e1e85fc7083cb937873669d212754e65ad72c`):
131 assets Brotli extraídos de `$_21_` (app Tauri, SHA-256
`d1a05e6a37b8584ea915278e5cd82e1f8608c8abc67b81e1f18c259043d1d696`,
79 197 408 bytes), 63 055 868 bytes descomprimidos en total. Este documento no
incluye contenido de assets ni binarios.

La extracción genera además `manifest.json` en el directorio local de salida
(por defecto `<XDG_DATA_HOME>/wuwa-tappo-any/assets/`) con la ruta relativa,
tipo, SHA-256, tamaño y dimensiones nativas (`width`/`height`) de cada imagen.
Linux y Android usan ese manifiesto para conocer los tamaños base y aplicar
`ScaleFactor`.

## Resumen por tipo

| Categoría | Archivos | Bytes | % del total |
|---|---:|---:|---:|
| Fuentes `woff2` | 12 | 58 334 176 | 92,5 % |
| Código web (`js`, `css`, `ts`) | 30 | 2 088 070 | 3,3 % |
| Imágenes (`png`, `jpeg`) | 86 | 2 628 932 | 4,2 % |
| HTML/SVG | 3 | 4 690 | 0,0 % |
| **Total** | **131** | **63 055 868** | **100 %** |

Extensiones exactas: 83 `png`, 20 `js`, 12 `woff2`, 9 `css`, 3 `jpg`,
2 `svg`, 1 `ts`, 1 `html`.

## Imágenes por familia

| Familia | Archivos | Bytes | Dimensiones típicas |
|---|---:|---:|---|
| `role_*` (piezas de personaje) | 14 | 291 114 | 560×560 |
| `emote_*` | 9 | 228 291 | 560×560 |
| `chest-*` (bases/máscaras) | 11 | 222 915 | 512×512, 402×402, 359×359 |
| `slogan*` | 11 | 843 401 | ~300×252–275, 303×190 |
| `logo*` | 3 | 99 167 | 2888×289, 570×274, 300×162 |
| Fondos instalador/diálogo | 6 | 322 900 | 720×456, 684×420, 492×372, 752×112 |
| UI, iconos y efectos | 32 | 621 144 | 32×32–1100×760 |
| **Total imágenes** | **86** | **2 628 932** | máx. 2888×760 |

Detalles de metadatos relevantes:

- La mayoría de los sprites de UI son pequeños (101×110 a 512×512); destacan
  `texture` (1100×760), `logo-DXZYMNpG` (2888×289) y
  `module-content-bg` (821×744).
- Los 14 archivos `role_*` y los 9 `emote_*` son todos de 560×560, en su
  mayoría con sufijo de hash de Vite y sufijos `body_N`/`head_N` para las
  piezas de personaje.
- **Frames sueltos vs. sprite sheets:** según los metadatos y nombres, los 86
  archivos son imágenes independientes (capas/piezas de personaje, emotes,
  cofres, fondos, iconos); no se detecta ningún atlas o sprite sheet con
  cuadrícula documentada. `atlas-thumb-1..4` (110×97) son miniaturas
  individuales, no una hoja de sprites.
- Los `jpg` son solo 3 fondos (instalador/actualización/diálogo); el resto de
  imágenes son PNG.

### Estimación de RAM RGBA

Si se decodificaran las 86 imágenes a RGBA de 32 bits (4 bytes/píxel) de forma
simultánea: **65 068 460 bytes ≈ 62,1 MiB**. Las mayores contribuciones son
`role_*` (17,6 MB), UI/iconos/efectos (15,0 MB), `emote_*` (11,3 MB) y
`chest-*` (8,6 MB). Cargar solo las imágenes visibles o mantenerlas en disco y
decodificar bajo demanda reduce mucho ese pico.

## Fuentes y código web

- Las 12 fuentes `woff2` concentran el 92,5 % del tamaño descomprimido
  (58,3 MB); dos familias japonesas rondan 6–8 MB por peso y dos surcoreanas
  1,7–1,8 MB.
- Código web: 30 archivos (1 799 375 bytes de JS, 285 909 de CSS, 2 786 de
  `.d.ts`), con `assets/index-0FdLwWnc.js` (1 031 451 bytes) y
  `assets/index-DgN7tvXV.css` (224 770 bytes) como mayores exponentes.
- Raíz fuera de `/assets/`: `index.html`, `favicon.png`, `app-icon.png`,
  `tauri.svg`, `vite.svg`, `kurodata-browser/kurodata.esm.min.js` y
  `kurodata-browser/kurodata.esm.min.d.ts`.

## Compatibilidad de la app truncada

La app truncada de 66 691 072 bytes (`wuwa-app.exe`, SHA-256
`0d757ea7c80d801fb60ec6024da08c40bd40df8f6a627d91d116da35e0f35ac7`) no
incluye la tabla de punteros final y contiene 115 streams Brotli completos
(48 987 047 bytes descomprimidos); el stream final queda cortado y se omite
con advertencia. La app completa del instalador oficial aporta los 131 assets.
