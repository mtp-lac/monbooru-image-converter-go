package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"mime/multipart"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	monplug "github.com/monbooru/registry/sdk/go"
)

const (
	losslessJPEGFallbackWarning        = "Lossless JPEG transcode unavailable; re-encoded pixels."
	losslessReconstructFallbackWarning = "Lossless JPEG reconstruction failed; re-encoded pixels."
)

// Converter runs conversions against one Monbooru plugin instance.
type Converter struct {
	P                   *monplug.Plugin
	Tools               Toolchain
	JXLEncoder          JXLEncoder
	JPEGEncoder         JpegEncoder
	TempDir             string // base dir for temp files (plugin data dir); "" means os.TempDir
	MaxMegapixels       int    // refuse larger sources and outputs; 0 means no limit
	DisableLosslessJPEG bool   // re-encode pixels instead of lossless JPEG <-> JXL
	CJXLArgs            string // cjxl_extra_args setting
	JixelArgs           string // jixel_extra_args setting
	AVIFEncArgs         string // avifenc_extra_args setting
	JPEGLIArgs          string // cjpegli_extra_args setting
}

// ImageInfo reads the image record the conversion checks before downloading.
func (c *Converter) ImageInfo(ctx context.Context, gallery string, id int64) (ImageInfo, error) {
	var info ImageInfo
	if err := c.P.Call(ctx, "GET", fmt.Sprintf("/images/%d%s", id, monplug.In(gallery)), nil, &info); err != nil {
		return ImageInfo{}, err
	}
	return info, nil
}

// Convert downloads the original file, converts it and replaces it in place.
// A request carrying Info (the record its handler already read) skips the
// lookup; the file bytes are always inspected, since a record can be stale.
func (c *Converter) Convert(ctx context.Context, req ConvertRequest) (ConvertResult, error) {
	spec, ok := LookupFormat(req.Target)
	if !ok {
		return ConvertResult{}, fmt.Errorf("unsupported target format %q", req.Target)
	}
	quality := req.Quality
	if quality == 0 {
		quality = defaultConfig().Quality
	}
	quality = clampQuality(quality)

	info := ImageInfo{}
	if req.Info != nil {
		info = *req.Info
	} else {
		var err error
		info, err = c.ImageInfo(ctx, req.Gallery, req.ImageID)
		if err != nil {
			return ConvertResult{}, err
		}
	}
	srcFmt, _ := FormatFromFileType(info.FileType)

	// Everything that can be decided from the record is decided here, so a
	// skipped or impossible image costs no download.
	skipReason, err := PlanConversion(info, req, c.MaxMegapixels)
	if err != nil {
		return ConvertResult{}, err
	}
	if skipReason != "" {
		return ConvertResult{Skipped: true, Reason: skipReason, From: srcFmt, To: req.Target}, nil
	}

	resp, err := c.P.Send(ctx, "GET", fmt.Sprintf("/images/%d/file%s", req.ImageID, monplug.In(req.Gallery)), "", nil)
	if err != nil {
		return ConvertResult{}, err
	}
	data, err := func() ([]byte, error) {
		defer resp.Body.Close()
		return io.ReadAll(resp.Body)
	}()
	if err != nil {
		return ConvertResult{}, err
	}

	srcFmt, ok = DetectFormat(data)
	if !ok {
		return ConvertResult{}, errors.New("unsupported image format")
	}

	// The record's file_type may be stale; the bytes decide.
	if req.SkipSame && srcFmt == req.Target && req.Width == 0 && req.Height == 0 {
		return ConvertResult{
			Skipped: true,
			Reason:  "Already " + spec.Label + ".",
			From:    srcFmt,
			To:      req.Target,
		}, nil
	}

	animated, err := IsAnimated(ctx, srcFmt, data, c.Tools, c.TempDir)
	if err != nil {
		return ConvertResult{}, err
	}
	if animated {
		return ConvertResult{}, errors.New("animated images are not supported")
	}

	// Lossless JPEG <-> JXL runs before any pixel decode or metadata rewrite:
	// the original JPEG bitstream, including all of its metadata segments, is
	// carried through unchanged. Any failure falls back to the pixel pipeline.
	var losslessWarnings []string
	if !c.DisableLosslessJPEG {
		switch {
		case srcFmt == FormatJPEG && req.Target == FormatJXL && req.Width == 0 && req.Height == 0:
			cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
			if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
				// Go could not read trustworthy dimensions (for example a DNL
				// height supplied after SOS). Leave the file to the pixel path,
				// which decodes the real dimensions or reports the decode error.
				losslessWarnings = append(losslessWarnings, losslessJPEGFallbackWarning)
				break
			}
			w, h := cfg.Width, cfg.Height
			if _, ok := CheckPixelLimit(w, h, c.MaxMegapixels); !ok {
				return ConvertResult{
					Skipped: true,
					Reason:  PixelLimitMessage("source", w, h, c.MaxMegapixels),
					From:    srcFmt,
					To:      req.Target,
				}, nil
			}
			out, err := c.transcodeJPEGToJXL(ctx, data)
			if err != nil {
				losslessWarnings = append(losslessWarnings, losslessJPEGFallbackWarning)
				break
			}
			var warnings []string
			if err := c.replaceFile(ctx, req.Gallery, req.ImageID, spec, out, &warnings); err != nil {
				return ConvertResult{}, err
			}
			return ConvertResult{
				From:     FormatJPEG,
				To:       FormatJXL,
				Width:    w,
				Height:   h,
				Lossless: true,
				Warnings: warnings,
			}, nil
		case srcFmt == FormatJXL && req.Target == FormatJPEG && req.Width == 0 && req.Height == 0 && jxlHasJPEGReconstruction(data):
			out, w, h, err := c.reconstructJPEGFromJXL(ctx, data)
			if err != nil {
				losslessWarnings = append(losslessWarnings, losslessReconstructFallbackWarning)
				break
			}
			if _, ok := CheckPixelLimit(w, h, c.MaxMegapixels); !ok {
				return ConvertResult{
					Skipped: true,
					Reason:  PixelLimitMessage("source", w, h, c.MaxMegapixels),
					From:    srcFmt,
					To:      req.Target,
				}, nil
			}
			var warnings []string
			if err := c.replaceFile(ctx, req.Gallery, req.ImageID, spec, out, &warnings); err != nil {
				return ConvertResult{}, err
			}
			return ConvertResult{
				From:     FormatJXL,
				To:       FormatJPEG,
				Width:    w,
				Height:   h,
				Lossless: true,
				Warnings: warnings,
			}, nil
		}
	}

	meta := ExtractMetadata(srcFmt, data)
	if meta == nil {
		meta = &Metadata{}
	}

	// Pixels that would not come out in the right colours are refused rather
	// than converted with a silent shift.
	if ok, reason := CheckColorPolicy(srcFmt, meta); !ok {
		return ConvertResult{Skipped: true, Reason: reason, From: srcFmt, To: req.Target}, nil
	}

	var img image.Image
	switch srcFmt {
	case FormatPNG, FormatJPEG, FormatWebP:
		img, err = DecodePixels(srcFmt, data)
		if err != nil {
			return ConvertResult{}, err
		}
	case FormatJXL, FormatAVIF:
		var icc []byte
		img, icc, err = c.decodeExternal(ctx, srcFmt, data)
		if err != nil {
			return ConvertResult{}, err
		}
		if len(meta.ICC) == 0 && len(icc) > 0 {
			meta.ICC = icc
		}
	default:
		return ConvertResult{}, fmt.Errorf("unsupported image format %q", srcFmt)
	}

	// The record's dimensions may be missing or stale: the decoded ones count.
	dw, dh := img.Bounds().Dx(), img.Bounds().Dy()
	if _, ok := CheckPixelLimit(dw, dh, c.MaxMegapixels); !ok {
		return ConvertResult{
			Skipped: true,
			Reason:  PixelLimitMessage("source", dw, dh, c.MaxMegapixels),
			From:    srcFmt,
			To:      req.Target,
		}, nil
	}

	orientation := EXIFOrientation(meta.EXIF)
	img, ow, oh := OrientImage(img, orientation)

	tw, th := TargetSize(ow, oh, req.Width, req.Height, req.LockRatio)
	if _, ok := CheckPixelLimit(tw, th, c.MaxMegapixels); !ok {
		return ConvertResult{
			Skipped: true,
			Reason:  PixelLimitMessage("output", tw, th, c.MaxMegapixels),
			From:    srcFmt,
			To:      req.Target,
		}, nil
	}
	img = ResizeImage(img, tw, th)

	warnings := PrepareMetadata(meta, req.Target, tw, th)

	var out []byte
	if spec.External {
		out, err = c.encodeExternal(ctx, req.Target, img, quality, meta)
		if err != nil {
			return ConvertResult{}, err
		}
	} else if req.Target == FormatJPEG {
		var jpegWarnings []string
		out, jpegWarnings, err = c.encodeJPEG(ctx, img, quality, meta)
		if err != nil {
			return ConvertResult{}, err
		}
		warnings = append(jpegWarnings, warnings...)
	} else {
		out, err = EncodePixels(req.Target, img, quality)
		if err != nil {
			return ConvertResult{}, err
		}
		var w2 []string
		out, w2, err = WriteMetadata(req.Target, out, meta)
		if err != nil {
			return ConvertResult{}, err
		}
		warnings = append(warnings, w2...)
	}
	// The fallback reason explains why the requested lossless path did not
	// run, so it leads the warnings a task summary shows first.
	warnings = append(append([]string(nil), losslessWarnings...), warnings...)

	if err := c.replaceFile(ctx, req.Gallery, req.ImageID, spec, out, &warnings); err != nil {
		return ConvertResult{}, err
	}

	return ConvertResult{
		From:     srcFmt,
		To:       req.Target,
		Width:    tw,
		Height:   th,
		Warnings: warnings,
	}, nil
}

func (c *Converter) replaceFile(ctx context.Context, gallery string, id int64, spec FormatSpec, out []byte, warnings *[]string) error {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", fmt.Sprintf("converted-%d%s", id, spec.Ext))
	if err != nil {
		return err
	}
	if _, err := part.Write(out); err != nil {
		_ = form.Close()
		return err
	}
	if err := form.Close(); err != nil {
		return err
	}

	route := fmt.Sprintf("/images/%d/file%s", id, monplug.In(gallery))
	resp, err := c.P.Send(ctx, "POST", route, form.FormDataContentType(), &body)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	var answer struct {
		Replaced    *bool    `json:"replaced"`
		TagWarnings []string `json:"tag_warnings"`
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &answer); err != nil {
			return fmt.Errorf("read Monbooru's replace response: %w", err)
		}
	}
	// An empty/204 response or one without the field is treated as success;
	// Monbooru answers replaced=false only when the bytes were already equal.
	if answer.Replaced != nil && !*answer.Replaced {
		*warnings = append(*warnings, "Monbooru reported the file was unchanged")
	}
	if len(answer.TagWarnings) > 0 {
		*warnings = append(*warnings, answer.TagWarnings...)
	}
	return nil
}

// decodeExternal decodes JPEG XL or AVIF through djxl/avifdec into a PNG that
// Go decodes. For JPEG XL the ICC profile written by djxl is returned too.
func (c *Converter) decodeExternal(ctx context.Context, format Format, data []byte) (image.Image, []byte, error) {
	var exe, inName string
	switch format {
	case FormatJXL:
		if c.Tools.DJXL == "" {
			return nil, nil, errors.New("JPEG XL images need djxl; put it in the plugin folder or set the tools folder in the plugin settings")
		}
		exe, inName = c.Tools.DJXL, "in.jxl"
	case FormatAVIF:
		if c.Tools.AVIFDec == "" {
			return nil, nil, errors.New("AVIF images need avifdec; put it in the plugin folder or set the tools folder in the plugin settings")
		}
		exe, inName = c.Tools.AVIFDec, "in.avif"
	default:
		return nil, nil, fmt.Errorf("%s images are decoded without an external tool", format)
	}

	dir, err := os.MkdirTemp(c.TempDir, "convert-decode-*")
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	inPath := filepath.Join(dir, inName)
	outPath := filepath.Join(dir, "out.png")
	if err := os.WriteFile(inPath, data, 0o600); err != nil {
		return nil, nil, err
	}

	var iccPath string
	if format == FormatJXL {
		iccPath = filepath.Join(dir, "out.icc")
		if _, err := RunTool(ctx, exe, inPath, outPath, "--icc_out="+iccPath, "--quiet"); err != nil {
			return nil, nil, err
		}
	} else {
		if _, err := RunTool(ctx, exe, inPath, outPath); err != nil {
			return nil, nil, err
		}
	}

	pngBytes, err := os.ReadFile(outPath)
	if err != nil {
		return nil, nil, fmt.Errorf("decoder wrote no output: %w", err)
	}
	img, err := DecodePixels(FormatPNG, pngBytes)
	if err != nil {
		return nil, nil, err
	}

	var icc []byte
	if iccPath != "" {
		if b, err := os.ReadFile(iccPath); err == nil && len(b) > 0 {
			icc = b
		}
	}
	return img, icc, nil
}

// encodeExternal encodes JPEG XL or AVIF through cjxl, jixel-cli or avifenc.
// The image is handed to the tool as PNG along with the raw EXIF/XMP/ICC
// payloads.
func (c *Converter) encodeExternal(ctx context.Context, target Format, img image.Image, quality int, meta *Metadata) ([]byte, error) {
	var exe, outName string
	var jxlKind JXLEncoder
	switch target {
	case FormatJXL:
		path, kind := c.Tools.JXLEncoderPath(c.JXLEncoder)
		if path == "" {
			return nil, jxlEncoderMissingError(c.JXLEncoder)
		}
		exe, outName, jxlKind = path, "out.jxl", kind
	case FormatAVIF:
		if c.Tools.AVIFEnc == "" {
			return nil, errors.New("AVIF encoding needs avifenc; put it in the plugin folder or set the tools folder in the plugin settings")
		}
		exe, outName = c.Tools.AVIFEnc, "out.avif"
	default:
		return nil, fmt.Errorf("%s is not encoded by an external tool", target)
	}

	dir, err := os.MkdirTemp(c.TempDir, "convert-encode-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	inPath := filepath.Join(dir, "in.png")
	pngBytes, err := encodePNGTool(img)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(inPath, pngBytes, 0o600); err != nil {
		return nil, err
	}
	outPath := filepath.Join(dir, outName)

	writePayload := func(name string, payload []byte) (string, error) {
		if len(payload) == 0 {
			return "", nil
		}
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, payload, 0o600); err != nil {
			return "", err
		}
		return p, nil
	}

	exifPath, err := writePayload("exif.bin", meta.EXIF)
	if err != nil {
		return nil, err
	}
	xmpPath, err := writePayload("xmp.bin", meta.XMP)
	if err != nil {
		return nil, err
	}
	iccPath, err := writePayload("icc.bin", meta.ICC)
	if err != nil {
		return nil, err
	}

	setting, rawArgs := "avifenc_extra_args", c.AVIFEncArgs
	if target == FormatJXL {
		setting, rawArgs = "cjxl_extra_args", c.CJXLArgs
		if jxlKind == JXLEncoderJixel {
			setting, rawArgs = "jixel_extra_args", c.JixelArgs
		}
	}
	extraArgs, err := parseEncoderArgs(setting, rawArgs)
	if err != nil {
		return nil, err
	}
	var args []string
	if target == FormatJXL {
		args = jxlArgs(jxlKind, inPath, outPath, quality, exifPath, xmpPath, iccPath, extraArgs...)
	} else {
		args = avifArgs(inPath, outPath, quality, exifPath, xmpPath, iccPath, extraArgs...)
	}

	if _, err := RunTool(ctx, exe, args...); err != nil {
		return nil, err
	}
	out, err := os.ReadFile(outPath)
	if err != nil {
		return nil, fmt.Errorf("encoder wrote no output: %w", err)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("encoder produced an empty %s file", target)
	}
	return out, nil
}

// transcodeJPEGToJXL hands the raw JPEG bytes to the selected encoder, which
// stores the original JPEG bitstream (including its metadata segments) in the
// JXL container's jbrd box. The original metadata is carried automatically by
// the reconstruction data, so no metadata flags may be passed.
func (c *Converter) transcodeJPEGToJXL(ctx context.Context, data []byte) ([]byte, error) {
	path, kind := c.Tools.JXLEncoderPath(c.JXLEncoder)
	if path == "" {
		return nil, jxlEncoderMissingError(c.JXLEncoder)
	}
	dir, err := os.MkdirTemp(c.TempDir, "convert-lossless-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	inPath := filepath.Join(dir, "in.jpg")
	outPath := filepath.Join(dir, "out.jxl")
	if err := os.WriteFile(inPath, data, 0o600); err != nil {
		return nil, err
	}
	setting, rawArgs := "cjxl_extra_args", c.CJXLArgs
	if kind == JXLEncoderJixel {
		setting, rawArgs = "jixel_extra_args", c.JixelArgs
	}
	extraArgs, err := parseEncoderArgs(setting, rawArgs)
	if err != nil {
		return nil, err
	}
	if _, err := RunTool(ctx, path, jxlLosslessJPEGArgs(kind, inPath, outPath, extraArgs...)...); err != nil {
		return nil, err
	}
	out, err := os.ReadFile(outPath)
	if err != nil {
		return nil, fmt.Errorf("encoder wrote no output: %w", err)
	}
	if len(out) == 0 {
		return nil, errors.New("encoder produced an empty JPEG XL file")
	}
	if got, ok := DetectFormat(out); !ok || got != FormatJXL {
		return nil, errors.New("encoder did not produce a JPEG XL file")
	}
	if !jxlHasJPEGReconstruction(out) {
		return nil, errors.New("encoded JPEG XL has no JPEG reconstruction data")
	}
	return out, nil
}

// reconstructJPEGFromJXL restores the original JPEG bitstream from a JXL
// container's jbrd box through djxl -J. It returns the reconstructed JPEG and
// its dimensions.
func (c *Converter) reconstructJPEGFromJXL(ctx context.Context, data []byte) ([]byte, int, int, error) {
	if c.Tools.DJXL == "" {
		return nil, 0, 0, errors.New("JPEG XL images need djxl; put it in the plugin folder or set the tools folder in the plugin settings")
	}
	dir, err := os.MkdirTemp(c.TempDir, "convert-lossless-*")
	if err != nil {
		return nil, 0, 0, err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	inPath := filepath.Join(dir, "in.jxl")
	outPath := filepath.Join(dir, "out.jpg")
	if err := os.WriteFile(inPath, data, 0o600); err != nil {
		return nil, 0, 0, err
	}
	if _, err := RunTool(ctx, c.Tools.DJXL, inPath, outPath, "-J", "--quiet"); err != nil {
		return nil, 0, 0, err
	}
	out, err := os.ReadFile(outPath)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("decoder wrote no output: %w", err)
	}
	if len(out) == 0 {
		return nil, 0, 0, errors.New("decoder produced an empty JPEG file")
	}
	if got, ok := DetectFormat(out); !ok || got != FormatJPEG {
		return nil, 0, 0, errors.New("decoder did not produce a JPEG file")
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		return nil, 0, 0, fmt.Errorf("decode JPEG: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, 0, 0, errors.New("reconstructed JPEG has no dimensions")
	}
	return out, cfg.Width, cfg.Height, nil
}

// jxlLosslessJPEGArgs is the command line of the JPEG XL encoder kind for a
// lossless JPEG transcode: quality is ignored (no -q) and the original JPEG
// metadata is carried by the reconstruction data, so no metadata flags are
// passed. Reference cjxl writes a container with uncompressed boxes; jixel-cli
// writes a container on its own.
func jxlLosslessJPEGArgs(kind JXLEncoder, inPath, outPath string, extraArgs ...string) []string {
	if kind == JXLEncoderJixel {
		set := jixelOptionSet(extraArgs)
		args := []string{inPath, outPath}
		if !set["effort"] {
			args = append(args, "-e", "7")
		}
		if !set["lossless_jpeg"] {
			args = append(args, "-j", "1")
		}
		if !set["quiet"] {
			args = append(args, "--quiet")
		}
		return append(args, extraArgs...)
	}
	args := []string{inPath, outPath, "-e", "7", "-j", "1", "--container=1", "--compress_boxes=0", "--quiet"}
	return append(args, extraArgs...)
}

// jxlArgs is the command line of the JPEG XL encoder kind for an image in
// inPath. Reference cjxl is told to write a container (--container=1) with
// uncompressed boxes so the Exif box stays readable, and takes the raw EXIF/
// XMP/ICC payloads through -x. jixel-cli accepts the same -q and -e but cannot
// force a container, and takes the payloads through its own flags
// (--exif/--xmp/--icc-profile), which make it write one. An empty payload path
// adds no argument.
func jxlArgs(kind JXLEncoder, inPath, outPath string, quality int, exifPath, xmpPath, iccPath string, extraArgs ...string) []string {
	if kind == JXLEncoderJixel {
		set := jixelOptionSet(extraArgs)
		args := []string{inPath, outPath}
		if !set["quality"] {
			args = append(args, "-q", strconv.Itoa(quality))
		}
		if !set["effort"] {
			args = append(args, "-e", "7")
		}
		if !set["quiet"] {
			args = append(args, "--quiet")
		}
		if exifPath != "" && !set["exif"] {
			args = append(args, "--exif", exifPath)
		}
		if xmpPath != "" && !set["xmp"] {
			args = append(args, "--xmp", xmpPath)
		}
		if iccPath != "" && !set["icc-profile"] {
			args = append(args, "--icc-profile", iccPath)
		}
		return append(args, extraArgs...)
	}
	args := []string{inPath, outPath, "-q", strconv.Itoa(quality), "-e", "7"}
	args = append(args, "--container=1", "--compress_boxes=0", "--quiet")
	if exifPath != "" {
		args = append(args, "-x", "exif="+exifPath)
	}
	if xmpPath != "" {
		args = append(args, "-x", "xmp="+xmpPath)
	}
	if iccPath != "" {
		args = append(args, "-x", "icc_pathname="+iccPath)
	}
	return append(args, extraArgs...)
}

// jixelOptionSet returns the canonical names of options present in extraArgs.
// jixel-cli rejects repeating a single-use option, so its command builders omit
// their own default whenever the user supplies that option. Long options are
// returned without a --name=value suffix; value-taking short options are mapped
// to their long names, including attached values (-e9) and clusters ending in
// such an option (-pe9). Parsing stops at "--".
func jixelOptionSet(args []string) map[string]bool {
	present := map[string]bool{}
	shortValue := map[byte]string{
		'e': "effort",
		'q': "quality",
		'j': "lossless_jpeg",
		'd': "distance",
	}
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if strings.HasPrefix(arg, "--") {
			name := strings.TrimPrefix(arg, "--")
			if i := strings.IndexByte(name, '='); i >= 0 {
				name = name[:i]
			}
			if name != "" {
				present[name] = true
			}
			continue
		}
		if len(arg) < 2 || arg[0] != '-' {
			continue
		}
		for i := 1; i < len(arg); i++ {
			if name, ok := shortValue[arg[i]]; ok {
				present[name] = true
				break
			}
			// -p and -v are the only value-less short options in jixel-cli.
			if arg[i] != 'p' && arg[i] != 'v' {
				break
			}
		}
	}
	return present
}

// avifArgs is the avifenc command line for an image in inPath: lossless at a
// quality of 100, 4:4:4 always, then the EXIF/XMP/ICC payloads that exist.
func avifArgs(inPath, outPath string, quality int, exifPath, xmpPath, iccPath string, extraArgs ...string) []string {
	var args []string
	if quality >= 100 {
		args = append(args, "--lossless", "-y", "444")
	} else {
		args = append(args, "-q", strconv.Itoa(quality), "-y", "444")
	}
	if exifPath != "" {
		args = append(args, "--exif", exifPath)
	}
	if xmpPath != "" {
		args = append(args, "--xmp", xmpPath)
	}
	if iccPath != "" {
		args = append(args, "--icc", iccPath)
	}
	args = append(args, extraArgs...)
	return append(args, inPath, outPath)
}

// parseEncoderArgs parses one encoder's extra-arguments setting, reporting a
// malformed value before starting the encoder.
func parseEncoderArgs(setting, raw string) ([]string, error) {
	extra, err := ParseExtraArgs(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid %s setting: %w", setting, err)
	}
	return extra, nil
}

func jxlEncoderMissingError(enc JXLEncoder) error {
	switch enc {
	case JXLEncoderLibJXL:
		return errors.New("JPEG XL encoding with libjxl needs cjxl; put it in the plugin folder or set the tools folder in the plugin settings")
	case JXLEncoderJixel:
		return errors.New("JPEG XL encoding with jixel-cli needs jixel-cli; put it in the plugin folder or set the tools folder in the plugin settings")
	default:
		return errors.New("JPEG XL encoding needs cjxl or jixel-cli; put one in the plugin folder or set the tools folder in the plugin settings")
	}
}
