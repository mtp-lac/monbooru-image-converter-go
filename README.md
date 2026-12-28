# image-converter-go

Convert images in [Monbooru](https://github.com/monbooru/monbooru) between **PNG, JPEG, WebP, JPEG XL, and AVIF** without losing your tags, collections, sources, favorites, or annotations.

This plugin replaces files in place using Monbooru's plugin contract 2, so every image keeps its existing ID (only the bytes and file extension change, and Monbooru scales annotations automatically if dimensions change). It is a Go rewrite of [monbooru-image-converter](https://github.com/GideonLovecraft/monbooru-image-converter) with a native UI and metadata-preserving conversions.

## Features

- **5 supported formats:** PNG, JPEG, WebP, JPEG XL, and AVIF *(static images only — animated files are rejected)*.
- **Your library data stays intact:** Tags, sources, collections, relations, favorites, and annotations survive conversion.
- **Metadata preservation (best effort):** Keeps EXIF, ICC color profiles, XMP packets, AI generation prompts (A1111 & ComfyUI), extra PNG text chunks (PNG targets), and IPTC/Photoshop data (JPEG targets).
- **Lossless JPEG ↔ JXL by default:** With `lossless_jpeg` enabled and no resize requested, JPEG → JPEG XL losslessly transcodes the original JPEG (quality is ignored), and JPEG XL → JPEG restores the exact original bytes when the JXL carries JPEG reconstruction data (`jbrd`). Unsupported JPEGs (e.g. CMYK) and failed reconstructions fall back to pixel re-encoding with a warning.
- **Optional jpegli JPEG encoder:** Pixel-encoded JPEG output can use `cjpegli` from jpegli-redux when installed, or the built-in Go encoder. The `jpeg_encoder` setting chooses `auto` (prefer `cjpegli`, fall back to Go), `jpegli` (require `cjpegli`), or `go` (built-in only).
- **Native UI:** **Convert** opens a popup on the image page. In the selection bar it gives you a link to the same controls for one or more images. One-click `→ Format` buttons sit beside it, in the gallery viewer bar, and in the selection bar, and a footer status shows whether external encoders are ready.
- **Smart background jobs:** Small single-image conversions finish immediately; batches, large images, and JXL/AVIF jobs run as background Monbooru tasks with progress, cancellation, and a completion summary.
- **Safety guard for prompts:** Warns and blocks conversions that would hide stored A1111/ComfyUI prompts from Monbooru unless you explicitly allow it.

## Requirements

- **Monbooru with plugin contract 2** (the `dev` branch / upcoming release). Contract 1 builds will not load this plugin.
- **No extra tools needed for PNG, JPEG, or WebP.** Those formats run completely in-process, and the built-in Go JPEG encoder is always available.
- **Optional external tools for JPEG XL, AVIF and jpegli JPEG** (the plugin does not download them for you):
  - **JPEG XL:** `djxl` and `jxlinfo` from reference `libjxl`, plus an encoder — either reference `cjxl` (`libjxl`) or `jixel-cli`.
  - **AVIF:** `avifenc` and `avifdec` from `libavif`.
  - **JPEG (jpegli):** `cjpegli` from [jpegli-redux](https://github.com/Galaxy4594/jpegli-redux) (0.2.0). Windows users should pick the official **static** package (`jpegli-redux-x64-windows-static.zip` or the x86 equivalent): the non-static Windows release packages omit the CLI tools. `cjpegli` is self-contained; `djpegli` is not needed and not supported. Leave `jpeg_encoder` at its default `auto` to use `cjpegli` when present and the built-in Go encoder otherwise.

## Installation

### Registry builds

The plugin builds with `CGO_ENABLED=0` and Go 1.27.5 (no newer than Monbooru's `go.mod`) using `github.com/monbooru/registry/sdk/go` (pinned to the contract-2 dev commit pseudo-version), so the Monbooru registry can produce Linux and Windows binaries automatically.

### Build and install manually

1. Build the binary:

   ```sh
   cd image-converter-go
   CGO_ENABLED=0 go build -o image-converter-go .

   # Windows
   CGO_ENABLED=0 go build -o image-converter-go.exe .
   ```

2. Copy the plugin folder (or just the binary, `plugin.toml`, `README.md`, and `LICENSE`) to:

   ```text
   <configdir>/plugins/image-converter-go/
   ```

3. *(Optional)* If you want JPEG XL, AVIF or jpegli JPEG support, place the encoder binaries in that same folder (or inside `libjxl/`, `libavif/` and `jpegli/` subfolders, e.g. `jpegli/cjpegli.exe`).
4. Enable the plugin in Monbooru under **Settings → Plugins** and restart Monbooru after rebuilding.

You can validate the manifest at any time with:

```sh
monbooru plugin check path/to/image-converter-go
```

### Upgrading to 1.8.1

1. Stop Monbooru and replace the plugin executable, `plugin.toml` and README together. Keep trusted tools and their libraries in place. If you already have a file named `encoder-options.toml` beside the executable, review it before starting.
2. **From 1.7.0**, keep your eight saved settings. With no administrator file and the five new encoder controls at their defaults, encoder arguments stay the same, including effort 7 for both JPEG XL encoders.
3. **From 1.6.2**, move any tools previously selected with `tools_dir` into the plugin folder, its `bin/` subfolder or the service's `PATH`. The plugin ignores that key and `cjxl_extra_args`, `jixel_extra_args`, `avifenc_extra_args` and `cjpegli_extra_args`. It never imports old switches into the new controls or the administrator file. Reapply supported tuning manually.
4. Start Monbooru, check **Encoders** in the Convert popup and review **Settings → Plugins**. Save the supported settings to clear any remaining obsolete entries. The popup's **Arguments** row still lists stored image prompts.

## Usage

### Convert popup (image page)

Click **Convert** on the image page to open a popup showing the current format, dimensions, file size, an **Arguments** row listing the stored prompt families, and encoder status, along with:

- **Format:** Target output format.
- **Quality:** `1–100` (see [Quality behavior](#quality-behavior) below). Ignored for lossless JPEG ↔ JXL without resizing.
- **Width / Height:** Leave at `0` to keep the source dimension. With **Lock aspect ratio** enabled, entering one side calculates the other automatically; when off, both values are used as entered (clamped to `1–65535`).
- **Allow recipe loss:** Required when converting to a format where Monbooru cannot read the image's stored prompts.

The popup fits itself to the form instead of leaving empty space below it. A note in the form explains prompt retention and that extra PNG text chunks are kept only in PNG, so that loss is visible before starting the conversion.

Resizing uses Catmull-Rom filtering. Transparency is preserved for PNG, WebP, JPEG XL, and AVIF, and flattened onto white for JPEG.

### Convert a selection

Select one or more images, click **Convert** before the five format buttons, then follow the link in the gallery message. Monbooru opens the form in a new tab. The selection bar supports relay messages only, so the link takes one extra click. You can review the settings before any files change.

- The form uses the images selected when you clicked **Convert**. Links expire after 15 minutes, after a successful submission, or when the plugin restarts. The plugin keeps up to 32 pending selections.
- For multiple images, set one dimension with **Lock aspect ratio** checked to preserve each image’s proportions. Width takes priority if both dimensions are set. Each image gets its own prompt and size checks. The job runs in the background.
- If the link points to a different address than the one you use to sign in, set **Monbooru URL for selection links** in **Settings → Plugins** to your browser’s Monbooru address, including the scheme and port. This is useful for remote access and reverse proxies.

### Quick and batch buttons

One-click `→ WebP`, `→ JPEG`, `→ PNG`, `→ JPEG XL`, and `→ AVIF` buttons appear on the image page, in the gallery viewer's bar, and in the multi-select bar. In the viewer they convert the image on screen. They use your configured default `quality`, `skip_same`, `allow_recipe_loss`, `jxl_encoder`, `jpeg_encoder`, and `lossless_jpeg` settings, along with the global [encoder tuning](#settings).

### Quality behavior

| Format | Quality `1–99` | Quality `100` |
|---|---|---|
| **JPEG (Go)** | Go `image/jpeg` (4:2:0 baseline) | Quality 100 (4:2:0 baseline) |
| **JPEG (jpegli)** | `cjpegli -q Q --yuv --quiet` with optional sampling and progressive settings | High quality, still lossy. Auto uses progressive 4:4:4 with jpegli-redux 0.2.0. |
| **WebP** | Lossy (`libwebp` via `gen2brain/webp`) | Lossless (Exact RGB) |
| **JPEG XL** | `cjxl -q Q -e N` or `jixel-cli -q Q -e N` (default `N = 7`). Eligible JPEGs use `-j 1` with no quality flag. | Lossless pixels with `-q 100`. Eligible JPEGs still use lossless transcoding by default. |
| **AVIF** | `avifenc -q Q -y 444` | `avifenc --lossless -y 444` |
| **PNG** | Ignored (always lossless) | Ignored (always lossless) |

With `lossless_jpeg` enabled (default), a JPEG source with no resize is losslessly transcoded (`cjxl -j 1` / `jixel-cli -j 1`, no quality flag) and its original bitstream and metadata are preserved in the JXL. The quality setting applies only when resizing, when the JPEG cannot be transcoded losslessly (e.g. CMYK), or when `lossless_jpeg` is disabled. Converting JXL → JPEG with no resize reconstructs the original JPEG byte-for-byte when the JXL carries JPEG reconstruction data (`jbrd`); otherwise (or when `lossless_jpeg` is disabled) pixels are re-encoded at the selected quality. Resizing always re-encodes pixels at the selected quality.

#### JPEG encoder selection (`jpeg_encoder`)

`jpeg_encoder` picks the backend for pixel-encoded JPEG output only. Lossless JPEG → JXL transcoding and lossless JXL → JPEG reconstruction are unchanged and take precedence; `jpeg_encoder` applies when pixels are actually encoded (resizing, non-JPEG sources, JXL/AVIF files without `jbrd` reconstruction data, or `lossless_jpeg` disabled).

- **`auto` (default):** use validated jpegli-redux `cjpegli` when found; otherwise the built-in Go encoder. If `cjpegli` is present but its run fails, the plugin retries with Go and prepends the warning `jpegli encoding failed; used the built-in JPEG encoder.`
- **`jpegli`:** require `cjpegli`. A missing binary or a failed run is a conversion error, never a silent fallback. `cjpegli` availability is then required for the footer status to be green and keeps background tool rescans active until it is installed.
- **`go`:** always use the built-in Go encoder (baseline 4:2:0), ignoring any `cjpegli` on disk.

The plugin flattens transparency onto white and gives jpegli a PNG. It always passes `--yuv` to keep YCbCr at quality 100. With both JPEG choices on `auto`, jpegli-redux 0.2.0 uses progressive level 2 and chooses 4:4:4 at quality 81 and above or 4:2:0 at 80 and below. Explicit sampling overrides that heuristic. Use `444` for full color resolution, `440` for half vertical resolution, `422` for half horizontal resolution or `420` to halve both. These settings affect chroma only. Level `0` writes a sequential JPEG. Levels `1` and `2` use progressive scans. The plugin embeds metadata once after encoding.

## Prompt / Recipe-Loss Protection

After a file is replaced, Monbooru re-reads generation metadata from the new format. Not every format is supported by Monbooru's prompt parser:

| Target | A1111 prompt | ComfyUI prompt | Notes |
|---|---|---|---|
| **PNG** | Kept | Kept | Stored in `parameters`, `prompt`, and `workflow` text chunks. |
| **WebP** | Kept | Kept | A1111 in EXIF `UserComment`; ComfyUI in `Model` (`prompt:`) and `Make` (`workflow:`). |
| **JPEG** | Kept | Lost | A1111 in EXIF `UserComment`. ComfyUI is still written to `Make`/`Model` for round-trips, but Monbooru doesn't read it from JPEG. |
| **JPEG XL** | Lost | Lost | Prompts stay embedded in EXIF (along with XMP/ICC), so converting back with this plugin restores them, though Monbooru clears recipe rows meanwhile. Lossless JPEG → JXL keeps the original JPEG and its metadata, and lossless JXL → JPEG reconstruction restores the exact original JPEG. |
| **AVIF** | Lost | Lost | Same as JPEG XL. |

If an image's `source_type` includes `a1111` or `comfyui` and the target format drops it, conversion is skipped with a warning before any work begins unless you check **Allow recipe loss** (in the Convert form) or enable `allow_recipe_loss` (for quick format buttons).

JPEG → JPEG XL still requires **Allow recipe loss** (or `allow_recipe_loss` for quick format buttons) when Monbooru has stored prompts, because Monbooru does not parse recipes from JXL directly. The original JPEG and its metadata (including SD prompts) are preserved inside the JXL and restored by lossless JXL → JPEG reconstruction.

Because prompts are carried in EXIF across formats, round-trips like `PNG → JXL → PNG` and `WebP → AVIF → WebP` recover the prompt text.

## Settings

| Setting | Type | Default | Description |
|---|---|---|---|
| `format` | choice (`webp`, `jpeg`, `png`, `jxl`, `avif`) | `webp` | Default format preselected in the Convert popup. |
| `monbooru_url` | text | empty | Browser address for selection links. Leave blank to use the address Monbooru supplies to the plugin. |
| `quality` | int (`1–100`) | `90` | Quality for quick format buttons and default in the Convert popup. |
| `skip_same` | bool | `true` | Skip images already in the target format when no resize is requested. |
| `allow_recipe_loss` | bool | `false` | Allow quick format buttons to convert even if Monbooru will stop reading stored SD/ComfyUI prompts. |
| `jxl_encoder` | choice (`auto`, `libjxl`, `jixel`) | `auto` | `auto` prefers reference `cjxl` and falls back to `jixel-cli`; `libjxl` or `jixel` forces one. Decoding always uses `djxl`. |
| `cjxl_effort` | int (1–10) | `7` | Reference cjxl only. Higher effort can take longer for both pixel encoding and lossless JPEG transcoding. |
| `jixel_effort` | int (1–10) | `7` | Jixel only. Higher effort can take longer in both modes. |
| `jpeg_encoder` | choice (`auto`, `jpegli`, `go`) | `auto` | `auto` uses jpegli-redux `cjpegli` when found and falls back to the built-in Go encoder; `jpegli` requires `cjpegli` (missing or failing is an error); `go` always uses the built-in encoder. Lossless JPEG ↔ JXL paths are unaffected. |
| `jpegli_chroma_subsampling` | choice (`auto`, `444`, `440`, `422`, `420`) | `auto` | Set `--chroma_subsampling` for jpegli. Enter digits without colons. |
| `jpegli_progressive_level` | choice (`auto`, `0`, `1`, `2`) | `auto` | Set jpegli `-p`. Zero is sequential. Higher levels use more scans and can take longer. |
| `avif_speed` | choice (`auto` or `0` through `10`) | `auto` | Set avifenc `--speed` for both lossy and lossless output. Zero is slowest and 10 fastest. |
| `lossless_jpeg` | bool | `true` | Losslessly transcode JPEG ↔ JPEG XL when no resize is requested. JPEG → JXL uses `-j 1` (quality ignored) and preserves the original JPEG and its metadata; JXL → JPEG restores the original JPEG byte-for-byte when `jbrd` reconstruction data is present. Resizing or non-transcodable JPEGs (e.g. CMYK) fall back to pixel re-encoding with a warning. Disable to always re-encode pixels at the selected quality. |
| `max_megapixels` | int (`0–100000`) | `100` | Reject images whose source or output exceeds this megapixel limit (`0` disables it). |

Save these settings in **Settings → Plugins**. The popup keeps its per-conversion quality field. The same global tuning applies to popup, image, viewer and selection actions. A submission uses one snapshot of the settings and discovered tools for the whole job. Saving settings affects the next submission, even while a batch is running.

Higher JPEG XL effort spends more time looking for better compression. Higher AVIF speed favors faster encoding. Neither changes the selected quality or enables lossless mode. With automatic JPEG XL selection, the encoder actually used determines the effort. For example, set `cjxl_effort` to 5 and `jixel_effort` to 8 to use 5 when both are installed and 8 when only Jixel is available. JPEG reconstruction bypasses the JPEG pixel encoder entirely.

Each invalid or missing tuning value falls back independently. Efforts must be whole numbers. Choices must match their strings exactly. For AVIF and jpegli, `auto` leaves the flag out so the installed encoder decides. The choice `0` is explicit. Encoder versions may differ in their defaults and supported options.

### Optional administrator configuration

An administrator can create `encoder-options.toml` beside the **running plugin executable**. The plugin never creates this file. Restrict write access to trusted administrators and keep a copy when replacing the plugin directory. All four fields are optional. For example, to limit parallel work and select jpegli adaptive quantization mode 1, use the following file.

```toml
[cjxl]
num_threads = 2

[jixel]
num_threads = 2

[avifenc]
jobs = 2

[cjpegli]
aq_mode = 1
```

Use integer counts from 1 through 64 for `--num_threads=N` (both JPEG XL modes) and `--jobs N` (AVIF). Use 0, 1 or 2 for jpegli-redux `--aq_mode N`. Omitted fields add no flags. The file accepts only these exact names and integer values. Paths, argument arrays and web settings are unsupported.

**Restart the plugin after creating, editing or removing the file.** It is read once at startup, independently of tool discovery. A missing file is silent. An unavailable executable directory, unreadable file, malformed TOML, duplicate or unknown key, wrong type or out-of-range value causes one warning without file contents. The plugin ignores the entire file and continues with the web settings and normal encoder defaults. **Any configured thread or job limits are then inactive.** Check the startup log if you depend on them. Saving web settings never reads this file or launches a tool.

## External Tool Discovery (JPEG XL, AVIF & jpegli)

Monbooru settings are web-writable. They offer fixed backend choices and validated quality and tuning controls. They cannot supply executable paths or arbitrary command-line flags. Only administrators should have write access to the tool directories and binaries. A version or help banner identifies a tool but cannot establish that it is trustworthy.

The plugin checks these locations in order for each tool.

1. `MONBOORU_CONVERTER_TOOLS`, when a standalone or paired launcher passes it through. The managed Monbooru host filters out this variable.
2. The folder containing the running plugin binary.
3. Its `bin/` subfolder.
4. The `PATH` visible to the Monbooru service.

In each explicit folder the plugin checks for bare names and the corresponding `libjxl/`, `libavif/` or `jpegli/` subfolder. It looks up bare names on `PATH`. The supported names are `cjxl`, `jixel-cli`, `jixel`, `djxl`, `jxlinfo`, `avifenc`, `avifdec` and `cjpegli` (with `.exe` on Windows). The plugin downloads nothing.

Discovery runs once at startup and every 30 seconds while a required tool is missing. Saving settings does not start a scan. Forcing `jpeg_encoder = "jpegli"` makes `cjpegli` required on the next watcher pass. In `auto` or `go` mode it is optional. Restart the plugin to pick up a new optional tool when all required tools are present.

Each scan resolves `PATH` again. It reuses completed probes, including rejected banners, while the path, probe argument, file size and modification time match. A failed launch or timeout is retried on the next eligible scan. A removal observed during a scan clears the cached result. Restart after replacing a tool if its size and modification time are unchanged.

Probes and conversions receive only `PATH`, `HOME`, `USERPROFILE`, `TMP`, `TEMP`, `TMPDIR`, `LANG`, `LC_*` and, on Windows, `SystemRoot` and `ComSpec`. Plugin tokens and other host variables are excluded. Combined output is capped at 1 MiB per process.

If JXL or AVIF tools are missing, PNG/JPEG/WebP still work normally, and JPEG works with whichever encoder is selected — the footer status shows which toolchain is unavailable and warns when an explicitly forced `jpegli` encoder is missing. The Convert popup's **Encoders** line reports the active JPEG backend (`JPEG (jpegli) ready`, `JPEG (Go)`, or `JPEG (jpegli) missing`).

For options outside the supported settings, an administrator can install a trusted executable wrapper under the expected tool name. Forward the help or version probe unchanged and preserve the plugin's input, output, metadata and lossless reconstruction behavior. Review each option before use.

> **How encoders are identified:** Every candidate is probed with its help/version flag (`-V`, except `jxlinfo` and `cjpegli`, which use `-h`). Reference `libjxl` prints `cjxl v…` / `the JPEG XL Project`, while `jixel-cli` prints `jixel-cli …` (even if renamed to `cjxl.exe`). If both exist in the same folder, both are recorded and the `jxl_encoder` setting chooses which one encodes. `djxl` must always be reference `libjxl`. For `cjpegli`, the plugin runs `-h` and accepts the help only when it mentions both `compressed JPEG output file` and `--chroma_subsampling` (case-insensitive) and does not mention `JPEG XL` — this excludes the unrelated `cjpegli` shipped by libjxl 0.12.0, which encodes JPEG XL, not JPEG.

## How It Behaves

- **Instant vs. background:** Single PNG/JPEG/WebP → PNG/JPEG/WebP conversions run synchronously only when both source and output are **≤ 2 megapixels**. Everything else (batches, larger images, or JXL/AVIF inputs/outputs) runs as a background task with progress, cancellation, a 15-minute timeout per image, and a summary (`converted N, skipped N, failed N to FORMAT` plus the first error, skip reason, or warning).
- **Skipping & unsupported media:** When `skip_same` is on and no resize is set, matching formats are skipped before downloading. Non-image library types (GIF, video, CBZ, comics) are rejected before downloading; slots use `media = "image"`. The Convert popup can still re-encode to the same format when width/height are specified.
- **Pixel limit:** `max_megapixels` (default `100`) is checked before downloading (when Monbooru knows dimensions) and again after decoding / before encoding.
- **Duplicate detection:** If the converted output is byte-identical to another image in Monbooru, Monbooru returns `409 already_exists` and the plugin reports it for that image.
- **Upload size cap:** Monbooru's `max_file_size_mb` setting applies to the replaced file.
- **Animations:** Rejected with `animated images are not supported` (detected via PNG `acTL`, WebP `ANIM`/`ANMF`/`VP8X` flag, AVIF `avis`/`moov`, or `jxlinfo`). JPEG XL inputs require `jxlinfo` so animations aren't silently flattened.
- **Temp files:** Decoding, encoding, and `jxlinfo` checks use temporary directories under the plugin data directory and clean them up afterward.

<details>
<summary><strong>Metadata handling details (technical)</strong></summary>

Metadata parsing is deliberately tolerant: malformed chunks or boxes are skipped rather than failing the conversion.

- **EXIF:** Rebuilt as a clean TIFF payload preserving IFD0, ExifIFD, GPS, Interop, and unknown tags. Orientation is reset to `1` after normalizing pixels, `PixelXDimension`/`PixelYDimension` are updated, and the IFD1 thumbnail is dropped. `UserComment` is written as `ASCII\0\0\0` + UTF-8 for ASCII text and `UNICODE\0` + UTF-16BE otherwise.
- **ICC profiles:** Read from PNG `iCCP`, JPEG `APP2`, WebP `ICCP`, AVIF `colr/prof`, or `djxl --icc_out` for JXL. Written to PNG `iCCP`, chunked JPEG `APP2`, WebP `ICCP`, `cjxl -x icc_pathname=`, and `avifenc --icc`. Non-RGB profiles (e.g., CMYK) are dropped with a warning since output pixels are RGB.
- **AVIF color tags:** `colr/nclx` (CICP) is inspected. If an AVIF has no ICC profile and uses non-sRGB primaries/transfer (e.g., Rec.2020/PQ), conversion is skipped with a reason because `avifdec` does not convert those pixels.
- **XMP:** Read/written via PNG `iTXt` (`XML:com.adobe.xmp`), JPEG `APP1`, WebP `XMP `, JXL `xml ` boxes (plain or Brotli-compressed `brob`), AVIF XMP items, `cjxl -x xmp=`, and `avifenc --xmp`.
- **PNG text chunks:** `tEXt`, `zTXt`, and `iTXt` are read. For PNG outputs, `parameters`, `prompt`, and `workflow` are written first, followed by remaining chunks (Latin-1 as `tEXt`, Unicode as `iTXt`). Extra chunks are dropped on non-PNG targets; the Convert popup notes this in the form before starting, and conversions do not repeat it as a completion warning.
- **Lossless JPEG ↔ JXL:** When lossless transcoding is used, JPEG → JXL carries the original JPEG bitstream and its metadata (EXIF, XMP, ICC, IPTC) automatically in JPEG XL reconstruction data — no `-x` metadata flags are used. JXL → JPEG checks for a `jbrd` reconstruction box; when present, `djxl` reconstructs the original JPEG and the normal metadata rebuilding step is bypassed, restoring the exact original bytes. If reconstruction fails, the plugin falls back to pixel re-encoding with a warning. Resizing always re-encodes pixels through the normal metadata path.
- **jpegli JPEG:** `cjpegli` does not copy EXIF/XMP/IPTC from its input (and only re-emits an ICC profile if the input had a non-sRGB one). The plugin therefore runs `cjpegli` on a temporary flattened PNG and then embeds EXIF, ICC, XMP and IPTC (including A1111 `UserComment` prompts) through the same `WriteJPEGMetadata` APP1/APP2/APP13 path used by the Go encoder. Opting into jpegli does not weaken metadata preservation.
- **IPTC / Photoshop IRB:** Preserved only for `JPEG → JPEG`; dropped with a warning for other targets, except that lossless JPEG → JXL carries the original JPEG's IPTC inside the preserved JPEG bitstream and lossless JXL → JPEG restores it.
- **JPEG size limits:** Each `APP1` segment holds at most 65,533 bytes. If EXIF is oversized, `Make`/`Model` (typically large ComfyUI JSON) are dropped first; if still too large, EXIF is dropped with a warning. Oversized XMP/IPTC are dropped with a warning. ICC is split across `APP2` chunks.
- **WebP container:** Re-wrapped in an extended `VP8X` container when ICC/EXIF/XMP are present, with alpha flags set from `ALPH`/`VP8L`/source flags.
- **JXL / AVIF embedding:** Reference `cjxl` runs with `--container=1 --compress_boxes=0` and `-x exif=`/`xmp=`/`icc_pathname=`. `jixel-cli` receives `--exif`, `--xmp`, and `--icc-profile`. `avifenc` receives `--exif`, `--xmp`, and `--icc`. Reading JXL supports both plain `Exif`/`xml ` boxes and Brotli-compressed `brob` boxes. (Lossless JPEG → JXL uses `-j 1` without separate metadata flags, since the original JPEG carries its own metadata.)

</details>

## Known Limitations

- **External tools required for JXL/AVIF:** There is no pure-Go decoder or encoder for JPEG XL or AVIF in this plugin. `jixel-cli` is encoder-only, so JXL inputs still require `djxl` and `jxlinfo`. `cjpegli` is optional (JPEG encoding falls back to Go), encoder-only, and not needed for decoding.
- **JPEG output** — Go always writes baseline 4:2:0. Sampling, progressive level and adaptive quantization apply only to jpegli pixel encoding. Neither encoder makes a lossless JPEG at quality 100.
- **jpegli detection is help-based:** `cjpegli` has no `-V`/`--version` flag, so discovery probes `-h` and requires the jpegli-redux help phrases (`compressed JPEG output file` and `--chroma_subsampling`) while rejecting help that mentions `JPEG XL` (libjxl's unrelated `cjpegli`). A repackaged `cjpegli` whose help text was stripped or rewritten will not be recognised. Only the official jpegli-redux static Windows build is known to ship a working `cjpegli`; this integration was developed against jpegli-redux 0.2.0 sources, and the HTTP integration test exercises real encoding when the running plugin detects `cjpegli`.
- **Non-sRGB AVIF without ICC:** Refused rather than saved with incorrect colors. Re-encode with an embedded ICC profile first.
- **Monbooru prompt support:** Monbooru doesn't parse recipes from JXL/AVIF directly (or ComfyUI from JPEG); converting back to PNG/WebP with this plugin restores them.
- **Format-specific metadata:** IPTC/Photoshop data is only kept between JPEGs; extra PNG text chunks are only kept between PNGs.
- **EXIF MakerNote:** Kept as opaque bytes, so vendors using absolute internal offsets may show stale offsets after EXIF rebuilding.
- **Static images only:** No frame extraction for animations.
- **JPEG `APP1` cap:** Very large EXIF prompts or XMP payloads exceeding 64 KiB are dropped with a warning.
- **Lossless JXL → JPEG is JPEG-origin only:** Only JPEGs transcoded into JXL with JPEG reconstruction data (`jbrd`) can be restored byte-for-byte; JXL files from other sources (or without reconstruction data) are re-encoded from pixels at the selected quality.
- **Lossless JPEG transcoding fallback:** JPEGs that cannot be losslessly transcoded (e.g. CMYK or unsupported JPEG modes) fall back to pixel re-encoding with a warning.
- **Resizing re-encodes:** Any resize disables the lossless JPEG ↔ JXL path and re-encodes pixels at the selected quality.

## Development

```sh
export PATH=".../go/bin:$PATH"
python tests/run-unit-tests.py
go vet ./...
CGO_ENABLED=0 go build -o image-converter-go .
monbooru plugin check .
```

Run the Python runner from this repository. It overlays `tests/unit/` on the Go package. A plain `go test ./...` misses these tests. The suite covers conversion policy, pixels and metadata, AVIF parser bounds, child environments and output limits, settings changes during discovery, manifest actions and the popup.

For real encoders, point `MONBOORU_CONVERTER_TOOLS` at a prepared directory and rerun with `GOFLAGS='-count=1 -v'`. Each family runs independently. Include reference `cjxl` and Jixel with `djxl` and `jxlinfo` for lossless pixels, metadata and byte-identical JPEG reconstruction at efforts 1, 7 and 10. Include `avifenc` and `avifdec` for both quality modes at automatic and boundary speeds. Use jpegli-redux `cjpegli` for JPEG frame, sampling and metadata checks. For a parser smoke test use `GOFLAGS='-run=^$ -fuzz=FuzzAVIFAnimated -fuzztime=5s'` with the same runner, substituting `FuzzAVIFParseIloc` or `FuzzReadAVIFMetadata` for the other targets.

The HTTP integration test `tests/e2e/jpegli_e2e.py` requires the local `.dev` drivers, fixtures and a disposable development gallery. It checks Go JPEG output, then exercises real jpegli encoding if the running plugin reports it ready. Otherwise it verifies that forcing a missing encoder reports an error and leaves the source intact.

## License

MIT — see [LICENSE](LICENSE).
