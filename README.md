# image-converter-go

A [Monbooru](https://github.com/monbooru/monbooru) plugin (plugin contract 2) that converts images between **PNG, JPEG, WebP, JPEG XL and AVIF** in place while keeping the image's tags, sources, collections, relations and annotations.

It is a Go rewrite of [monbooru-image-converter](https://github.com/GideonLovecraft/monbooru-image-converter) with native contract-2 UI and metadata-preserving conversions, including JPEG XL and AVIF.

## Features

- **Five formats**: PNG, JPEG, WebP, JPEG XL, AVIF. Static images only; animated WebP/PNG, AVIF sequences and JXL animations are rejected.
- **Tags and library data stay**: the plugin uses Monbooru's in-place file replacement, so tags, sources, collections, relations, favorites and annotations survive (Monbooru scales annotations when the dimensions change). The file keeps its image id; only the extension and bytes change.
- **Metadata kept** (best effort):
  - EXIF (including MakerNote bytes, GPS and other sub-IFDs; orientation normalized and pixel dimensions updated; embedded thumbnail dropped).
  - ICC color profiles.
  - XMP packets.
  - A1111 and ComfyUI prompts: PNG text chunks (`parameters`, `prompt`, `workflow`), JPEG/WebP EXIF (`UserComment`, `Make`/`Model`).
  - Other PNG text chunks for PNG targets.
  - IPTC/Photoshop IRB for JPEG targets.
- **Native UI**: a **Convert** box on the image page (format, quality, width × height with aspect-ratio lock, recipe-loss override), quick **→ WebP / → JPEG / → PNG / → JPEG XL / → AVIF** buttons on the image page and in the selection bar, and a footer status showing whether the external encoders are ready.
- **Background tasks**: batches and large conversions run as Monbooru tasks with progress, cancellation and a completion notice; small in-process single conversions finish inside the button click.
- **Recipe-loss guard**: converting to a format from which Monbooru cannot read stored prompts requires an explicit override (see the matrix below). Batch buttons use the `allow_recipe_loss` setting; the Convert box has a per-conversion checkbox.

## Requirements

- A Monbooru build with **plugin contract 2** (the `dev` branch / upcoming release). Contract 1 builds will not load this plugin.
- For **JPEG XL** conversions:
  - `djxl` and `jxlinfo` (reference libjxl) for decoding and inspection,
  - an encoder: reference `cjxl` (libjxl) or `jixel-cli` (a `cjxl`-compatible encoder). The **JPEG XL encoder** setting picks between them.
- For **AVIF** conversions: `avifenc`, `avifdec` (libavif).
- PNG/JPEG/WebP conversions need no external tools.

> **Note on JXL encoders:** Every candidate is probed with `-V`. Reference libjxl builds print `cjxl v…` / `the JPEG XL Project`; `jixel-cli` prints `jixel-cli …`. Both are accepted as encoders and the plugin records which kind each path is; `djxl` must be reference libjxl. If a folder holds both (for example a reference `cjxl` alongside a `cjxl.exe` that is really `jixel-cli`), both are discovered and the setting decides which one encodes.

### Tool discovery order

1. `MONBOORU_CONVERTER_TOOLS` environment variable (a folder holding `libjxl/`, `libavif/` or the binaries themselves).
2. The **Encoder tools folder** plugin setting (`tools_dir`).
3. `<plugin data dir>/bin`.
4. `PATH`.

`jixel-cli.exe`, `jixel.exe` and a `cjxl.exe` that identifies as jixel-cli are all recognized as the jixel encoder. If JXL/AVIF tools are missing, PNG/JPEG/WebP still work; the footer status says which toolchain is missing.

## Install

### Build and install by hand

```sh
cd image-converter-go
CGO_ENABLED=0 go build -o image-converter-go .
# Windows: CGO_ENABLED=0 go build -o image-converter-go.exe .
```

Copy this folder (or just the binary, `plugin.toml`, `README.md` and `LICENSE`) to `<configdir>/plugins/image-converter-go/`, then enable it in Monbooru's **Settings → Plugins** and restart Monbooru after rebuilding the binary.

`monbooru plugin check path/to/image-converter-go` validates the manifest.

### Registry

The plugin is written in Go with `CGO_ENABLED=0` and Go 1.27.5 (no newer than Monbooru's `go.mod`), so the Monbooru registry can build Linux and Windows binaries from it. The module uses the SDK at `github.com/monbooru/registry/sdk/go` (pinned to the contract-2 dev commit as a pseudo-version).

## Settings

| Setting | Type | Default | Meaning |
| --- | --- | --- | --- |
| `format` | choice (`webp`, `jpeg`, `png`, `jxl`, `avif`) | `webp` | Target preselected in the Convert box. |
| `quality` | int 1–100 | `90` | Quality used by quick/batch buttons and preselected in the Convert box. |
| `skip_same` | bool | `true` | Skip an image already in the target format when no resize is requested. |
| `allow_recipe_loss` | bool | `false` | Let quick/batch buttons convert even when Monbooru would stop seeing stored SD/ComfyUI prompts. |
| `jxl_encoder` | choice (`auto`, `libjxl`, `jixel`) | `auto` | JPEG XL encoder: `auto` prefers reference `cjxl` and falls back to `jixel-cli`; `libjxl` or `jixel` force one. Decoding always uses `djxl`. |
| `tools_dir` | text | empty | Folder holding `libjxl/` and/or `libavif/` (optional). |

## Convert box

The **Convert** box on the image page shows the current format, dimensions, size, stored prompt families, encoder status and a form:

- **Format** — target format.
- **Quality** — 1–100 (see quality semantics below).
- **Width / Height** — `0` keeps the source dimension. With **Lock aspect ratio** on, a given width (or, if only height is given, height) determines the other side from the source aspect ratio; with it off, each side is used as entered. Values are clamped to 1–65535.
- **Allow recipe loss** — required when the target format would drop stored prompts from Monbooru.

Resizing uses Catmull-Rom filtering; alpha is preserved for PNG/WebP/JXL/AVIF and flattened onto white for JPEG.

## Prompt / recipe-loss policy

Monbooru re-extracts generation metadata from the replaced file. The plugin mirrors what Monbooru can read from each format:

| Target | A1111 prompt | ComfyUI prompt | Notes |
| --- | --- | --- | --- |
| PNG | kept | kept | Written to `parameters`, `prompt`, `workflow` text chunks. |
| WebP | kept | kept | A1111 in EXIF `UserComment`; ComfyUI in EXIF `Model` (`prompt:`) and `Make` (`workflow:`). |
| JPEG | kept | **lost** | A1111 in EXIF `UserComment`; ComfyUI is still written to EXIF `Make`/`Model` for our own round-trips, but Monbooru does not read ComfyUI from JPEG. |
| JPEG XL | **lost** | **lost** | Prompts are still embedded in EXIF (and XMP/ICC are kept), so converting back with this plugin restores them, but Monbooru's recipe rows are cleared. |
| AVIF | **lost** | **lost** | Same as JPEG XL. |

- If the source image's stored `source_type` includes `a1111` or `comfyui`, any target that cannot carry that prompt family requires **Allow recipe loss** (Convert box) or the **Allow recipe loss (batch)** setting (quick/batch buttons). Without it, the conversion is skipped with a warning before any work starts.
- Recipes are carried across formats through EXIF `UserComment` (A1111) and `Make`/`Model` (`workflow:` / `prompt:`), so PNG → JXL → PNG and WebP → AVIF → WebP recover the prompt text even though Monbooru's rows are temporarily cleared.

## Metadata details

- **EXIF**: rebuilt as a clean TIFF payload preserving IFD0, ExifIFD, GPS, Interop and unknown tags. Orientation is set to 1 after pixels are rotated/flipped, `PixelXDimension`/`PixelYDimension` are updated, and the IFD1 thumbnail directory is dropped. `UserComment` is written as `ASCII\0\0\0` + UTF-8 for ASCII text and `UNICODE\0` + UTF-16BE otherwise.
- **ICC**: read from PNG `iCCP`, JPEG `APP2`, WebP `ICCP`, AVIF `colr`/`prof`; for JXL sources it is extracted with `djxl --icc_out`. Written to PNG `iCCP`, JPEG `APP2` (chunked), WebP `ICCP`, and passed to `cjxl -x icc_pathname=` / `avifenc --icc`.
- **XMP**: read/written as PNG `iTXt` (`XML:com.adobe.xmp`), JPEG `APP1`, WebP `XMP `, JXL `xml ` box, AVIF XMP item, and passed to `cjxl -x xmp=` / `avifenc --xmp`.
- **PNG text**: `tEXt`, `zTXt` and `iTXt` are read. For PNG targets the plugin writes `parameters`, `prompt`, `workflow` first, then other chunks (Latin-1 as `tEXt`, Unicode as `iTXt`). Extra text chunks cannot be represented in other formats and are dropped with a warning.
- **IPTC/Photoshop IRB**: kept for JPEG → JPEG. Dropped with a warning for other targets.
- **JPEG size limits**: an `APP1` segment holds at most 65533 bytes. If EXIF is too large, `Make`/`Model` (usually the bulky ComfyUI JSON) are dropped first; if it is still too large, EXIF is dropped with a warning. Oversized XMP/IPTC are dropped with a warning. ICC is split into `APP2` chunks.
- **WebP**: the encoded bitstream is re-wrapped in an extended `VP8X` container when ICC/EXIF/XMP are present; alpha flags are set from `ALPH`/`VP8L`/source flags.
- **JXL/AVIF embedding**: reference `cjxl` runs with `--container=1 --compress_boxes=0` so the Exif box stays readable and gets raw payloads via `-x exif=/xmp=/icc_pathname=`. `jixel-cli` receives `--exif`, `--xmp` and `--icc-profile`, which also force the container form. `avifenc` gets `--exif`, `--xmp`, `--icc`.
- Metadata parsing is deliberately tolerant: malformed chunks/boxes are skipped, never fatal.

## Quality semantics

| Format | `quality` 1–99 | `quality` 100 |
| --- | --- | --- |
| JPEG | libjpeg quality | libjpeg quality 100 |
| WebP | lossy (libwebp via gen2brain/webp) | lossless (`Exact` RGB) |
| JPEG XL | `cjxl -q Q -e 7` or `jixel-cli -q Q -e 7` | mathematically lossless (`-q 100`) |
| AVIF | `avifenc -q Q -y 444` | `avifenc --lossless -y 444` |
| PNG | ignored (lossless) | ignored (lossless) |

## Behavior notes

- **Sync vs background**: a single image is converted synchronously when the target is PNG/JPEG/WebP and both source and output are at most 2 megapixels. Everything else — batches, JXL/AVIF targets (always), larger images — runs as a background Monbooru task with progress, cancellation and a completion notice (`converted N, skipped N, failed N to FORMAT`).
- **Same format**: quick/batch buttons skip an image already in the target format when `skip_same` is on and no resize was requested. The Convert box can re-encode the same format when a width/height is given.
- **Duplicate bytes**: if the converted file is byte-identical to another image in the gallery, Monbooru answers `409 already_exists`; the plugin reports the error for that image.
- **Gallery upload cap**: Monbooru's `max_file_size_mb` applies to the replacement upload; oversized outputs are refused by Monbooru.
- **Animations**: rejected with `animated images are not supported` (PNG `acTL`, WebP `ANIM`/`ANMF`/`VP8X` flag, AVIF `avis`/`moov`, JXL via `jxlinfo` when available).
- **Source formats**: PNG, JPEG, WebP, JPEG XL, AVIF. Other library types (GIF, video, CBZ, comics) are not converted; the slots use `media = "image"`.
- **Temp files**: decodes/encodes use temporary folders under the plugin data directory and remove them afterwards.

## Known limitations

- JPEG XL and AVIF cannot be decoded/encoded without `djxl`/`avifdec` and a JXL encoder (`cjxl` or `jixel-cli`)/`avifenc`; there is no pure-Go fallback for those formats in this plugin.
- `jixel-cli` is encoder-only: decoding JPEG XL inputs still requires reference `djxl`.
- Monbooru itself does not extract generation recipes from JXL/AVIF (hence the override); recipe rows are recreated when converting back to PNG/WebP with this plugin.
- IPTC/Photoshop metadata is only carried between JPEG files. Extra PNG text chunks are only carried between PNG files.
- EXIF MakerNote is preserved as opaque bytes; vendors whose MakerNote uses absolute offsets may show stale internal offsets after EXIF rebuilding.
- Only static images are supported; no frame extraction for animations.
- JPEG EXIF is limited to one 64 KiB APP1 segment; very large prompts or XMP are truncated by dropping the field with a warning.

## Development

```sh
export PATH=".../go/bin:$PATH"
go test ./...
go vet ./...
CGO_ENABLED=0 go build -o image-converter-go .
monbooru plugin check .
```

Unit tests cover EXIF round-trips, PNG/JPEG/WebP/JXL/AVIF metadata parsing/writing, pixel orientation/resizing/encoding, policy/form parsing, tool discovery, encoder selection, and JXL encode/decode round-trips (the external-tool tests skip when the tools are not installed).

## License

MIT — see [LICENSE](LICENSE).
