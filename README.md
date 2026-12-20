# image-converter-go

A [Monbooru](https://github.com/monbooru/monbooru) plugin (plugin contract 2) that converts images between **PNG, JPEG, WebP, JPEG XL and AVIF** in place while keeping the image's tags, sources, collections, relations and annotations.

It is a Go rewrite of [monbooru-image-converter](https://github.com/GideonLovecraft/monbooru-image-converter) with native contract-2 UI and metadata-preserving conversions, including JPEG XL and AVIF.

## Features

- **Five formats**: PNG, JPEG, WebP, JPEG XL, AVIF. Static images only; animated WebP/PNG, AVIF sequences and JXL animations are rejected.
- **Tags and library data stay**: the plugin uses Monbooru's in-place file replacement, so tags, sources, collections, relations, favorites and annotations survive (Monbooru scales annotations when the dimensions change). The file keeps its image id; only the extension and bytes change.
- **Metadata kept** (best effort):
  - EXIF (including MakerNote bytes, GPS and other sub-IFDs; orientation normalized and pixel dimensions updated; embedded thumbnail dropped).
  - ICC color profiles (non-RGB profiles such as CMYK are dropped with a warning instead of being attached to RGB output).
  - XMP packets (JXL files written by cjxl-based tools with compressed `brob` boxes are read too).
  - A1111 and ComfyUI prompts: PNG text chunks (`parameters`, `prompt`, `workflow`), JPEG/WebP EXIF (`UserComment`, `Make`/`Model`).
  - Other PNG text chunks for PNG targets.
  - IPTC/Photoshop IRB for JPEG targets.
- **Native UI**: a **Convert** box on the image page (format, quality, width × height with aspect-ratio lock, recipe-loss override), quick **→ WebP / → JPEG / → PNG / → JPEG XL / → AVIF** buttons on the image page and in the selection bar, and a footer status showing whether the external encoders are ready.
- **Background tasks**: batches and large conversions run as Monbooru tasks with progress, cancellation and a completion notice; small in-process single conversions finish inside the button click.
- **Recipe-loss guard**: converting to a format from which Monbooru cannot read stored prompts requires an explicit override (see the matrix below). Batch buttons use the `allow_recipe_loss` setting; the Convert box has a per-conversion checkbox.

## Requirements

- A Monbooru build with **plugin contract 2** (the `dev` branch / upcoming release). Contract 1 builds will not load this plugin.
- The plugin does **not** download or auto-detect encoders on its own. Download the tools you need and put them in the plugin's own folder (the folder holding `plugin.toml` and the plugin binary), either directly or in `libjxl/` and `libavif/` subfolders:
  - For **JPEG XL**: `djxl` and `jxlinfo` from reference libjxl, plus an encoder: reference `cjxl` (libjxl) or `jixel-cli` (a `cjxl`-compatible encoder). The **JPEG XL encoder** setting picks between them.
  - For **AVIF**: `avifenc`, `avifdec` (libavif).
- PNG/JPEG/WebP conversions need no external tools.

> **Note on JXL encoders:** Every candidate is probed with `-V` (`jxlinfo` with `-h`). Reference libjxl builds print `cjxl v…` / `the JPEG XL Project`; `jixel-cli` prints `jixel-cli …`. Both are accepted as encoders and the plugin records which kind each path is; `djxl` must be reference libjxl. If a folder holds both (for example a reference `cjxl` alongside a `cjxl.exe` that is really `jixel-cli`), both are discovered and the setting decides which one encodes.

### Tool discovery order

1. `MONBOORU_CONVERTER_TOOLS` environment variable (optional override; a folder holding the binaries or `libjxl/` and `libavif/`).
2. The **Encoder tools folder** plugin setting (`tools_dir`, optional override).
3. The plugin's own folder (the directory of the running plugin binary, which is also its working directory) and its `bin/` subfolder.
4. `PATH`.

Within each folder the plugin looks for bare names (`cjxl.exe`, `jixel-cli.exe`, `jixel.exe`, `djxl.exe`, `jxlinfo.exe`, `avifenc.exe`, `avifdec.exe`) and the same names in `libjxl/` and `libavif/`. `jixel-cli.exe`, `jixel.exe` and a `cjxl.exe` that identifies as jixel-cli are recognized as the jixel encoder. Nothing else is scanned and nothing is downloaded. Tools added later are found when settings are saved or within 30 seconds when the toolchain is incomplete. If JXL/AVIF tools are missing, PNG/JPEG/WebP still work; the footer status says which toolchain is missing.

## Install

### Build and install by hand

```sh
cd image-converter-go
CGO_ENABLED=0 go build -o image-converter-go .
# Windows: CGO_ENABLED=0 go build -o image-converter-go.exe .
```

Copy this folder (or just the binary, `plugin.toml`, `README.md` and `LICENSE`) to `<configdir>/plugins/image-converter-go/`, put any downloaded encoders in that same folder (or in `libjxl/` and `libavif/` subfolders), then enable it in Monbooru's **Settings → Plugins** and restart Monbooru after rebuilding the binary.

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
| `max_megapixels` | int 0–100000 | `100` | Refuse images whose source or output exceeds this many megapixels; `0` disables the limit. |
| `tools_dir` | text | empty | Optional folder holding the encoders (or `libjxl/` and `libavif/` subfolders). Empty uses the plugin's own folder. |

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
- **ICC**: read from PNG `iCCP`, JPEG `APP2`, WebP `ICCP`, AVIF `colr`/`prof`; for JXL sources it is extracted with `djxl --icc_out`. Written to PNG `iCCP`, JPEG `APP2` (chunked), WebP `ICCP`, and passed to `cjxl -x icc_pathname=` / `avifenc --icc`. A valid non-RGB profile (for example CMYK) is dropped with a warning because the output pixels are RGB.
- **AVIF color tags**: `colr`/`nclx` (CICP) is read. If an AVIF has no ICC profile and its CICP primaries/transfer are not sRGB-compatible (for example Rec.2020/PQ), the conversion is skipped with a reason instead of writing mis-tagged colors; `avifdec` does not convert those pixels.
- **XMP**: read/written as PNG `iTXt` (`XML:com.adobe.xmp`), JPEG `APP1`, WebP `XMP `, JXL `xml ` box (plain or Brotli-compressed `brob`), AVIF XMP item, and passed to `cjxl -x xmp=` / `avifenc --xmp`.
- **PNG text**: `tEXt`, `zTXt` and `iTXt` are read. For PNG targets the plugin writes `parameters`, `prompt`, `workflow` first, then other chunks (Latin-1 as `tEXt`, Unicode as `iTXt`). Extra text chunks cannot be represented in other formats and are dropped with a warning.
- **IPTC/Photoshop IRB**: kept for JPEG → JPEG. Dropped with a warning for other targets.
- **JPEG size limits**: an `APP1` segment holds at most 65533 bytes. If EXIF is too large, `Make`/`Model` (usually the bulky ComfyUI JSON) are dropped first; if it is still too large, EXIF is dropped with a warning. Oversized XMP/IPTC are dropped with a warning. ICC is split into `APP2` chunks.
- **WebP**: the encoded bitstream is re-wrapped in an extended `VP8X` container when ICC/EXIF/XMP are present; alpha flags are set from `ALPH`/`VP8L`/source flags.
- **JXL/AVIF embedding**: reference `cjxl` runs with `--container=1 --compress_boxes=0` so the Exif box stays readable and gets raw payloads via `-x exif=/xmp=/icc_pathname=`. `jixel-cli` receives `--exif`, `--xmp` and `--icc-profile`, which also force the container form. `avifenc` gets `--exif`, `--xmp`, `--icc`. When reading JXL files, plain `Exif`/`xml ` boxes and Brotli-compressed `brob` boxes (written by cjxl with default flags) are both read.
- Metadata parsing is deliberately tolerant: malformed chunks/boxes are skipped, never fatal.

## Quality semantics

| Format | `quality` 1–99 | `quality` 100 |
| --- | --- | --- |
| JPEG | Go `image/jpeg` quality (4:2:0) | quality 100 (4:2:0) |
| WebP | lossy (libwebp via gen2brain/webp) | lossless (`Exact` RGB) |
| JPEG XL | `cjxl -q Q -e 7` or `jixel-cli -q Q -e 7` | mathematically lossless (`-q 100`) |
| AVIF | `avifenc -q Q -y 444` | `avifenc --lossless -y 444` |
| PNG | ignored (lossless) | ignored (lossless) |

## Behavior notes

- **Sync vs background**: a single image is converted synchronously only when the target is PNG/JPEG/WebP, the source is also PNG/JPEG/WebP (in-process; JXL/AVIF sources need external decoders), and both source and output are at most 2 megapixels. Everything else — batches, JXL/AVIF sources or targets, larger images — runs as a background Monbooru task with progress, cancellation and a completion notice (`converted N, skipped N, failed N to FORMAT`, followed by the first error, skip reason or warning). Cancel interrupts the running conversion; a single image conversion times out after 15 minutes.
- **Same format**: quick/batch buttons skip an image already in the target format when `skip_same` is on and no resize was requested. The decision uses Monbooru's stored file type, so skipped images are not downloaded. Unsupported source types (GIF, video, CBZ, comics) are rejected before downloading too. The Convert box can re-encode the same format when a width/height is given.
- **Pixel limit**: `max_megapixels` (default 100) refuses a conversion when the source or the requested output exceeds the limit; the check runs before downloading when Monbooru knows the dimensions and again on the decoded pixels and final output size. Set it to `0` to disable the limit.
- **Duplicate bytes**: if the converted file is byte-identical to another image in the gallery, Monbooru answers `409 already_exists`; the plugin reports the error for that image.
- **Gallery upload cap**: Monbooru's `max_file_size_mb` applies to the replacement upload; oversized outputs are refused by Monbooru.
- **Animations**: rejected with `animated images are not supported` (PNG `acTL`, WebP `ANIM`/`ANMF`/`VP8X` flag, AVIF `avis`/`moov`, JXL via `jxlinfo`). JPEG XL inputs require `jxlinfo`; without it they are refused with a message rather than risking a one-frame conversion.
- **Source formats**: PNG, JPEG, WebP, JPEG XL, AVIF. Other library types (GIF, video, CBZ, comics) are not converted; the slots use `media = "image"`.
- **Temp files**: decodes, encodes and the `jxlinfo` animation check use temporary folders under the plugin data directory and remove them afterwards.

## Known limitations

- JPEG XL and AVIF cannot be decoded/encoded without `djxl`/`avifdec` and a JXL encoder (`cjxl` or `jixel-cli`)/`avifenc`; there is no pure-Go fallback for those formats in this plugin.
- `jixel-cli` is encoder-only: decoding JPEG XL inputs still requires reference `djxl`, and JPEG XL inputs also require `jxlinfo`.
- JPEG output uses Go's encoder, which writes 4:2:0 chroma subsampling; there is no 4:4:4 option.
- AVIF files with non-sRGB CICP tags and no ICC profile are refused instead of converted with wrong colors; re-encode them with an ICC profile first.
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

Unit tests cover EXIF round-trips, PNG/JPEG/WebP/JXL/AVIF metadata parsing/writing (including Brotli `brob` boxes and AVIF CICP), pixel orientation/resizing/encoding, policy/form parsing, pixel limits, task summaries, tool discovery, encoder selection, and JXL encode/decode round-trips (the external-tool tests skip when the tools are not installed; set `MONBOORU_CONVERTER_TOOLS` to a folder with the encoders to run them).

## License

MIT — see [LICENSE](LICENSE).
