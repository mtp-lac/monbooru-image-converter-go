package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"mime/multipart"
	"os"
	"path/filepath"
	"strconv"

	monplug "github.com/monbooru/registry/sdk/go"
)

// Converter runs conversions against one Monbooru plugin instance.
type Converter struct {
	P          *monplug.Plugin
	Tools      Toolchain
	JXLEncoder JXLEncoder
	TempDir    string // base dir for temp files (plugin data dir); "" means os.TempDir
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
func (c *Converter) Convert(ctx context.Context, req ConvertRequest) (ConvertResult, error) {
	spec, ok := LookupFormat(req.Target)
	if !ok {
		return ConvertResult{}, fmt.Errorf("unsupported target format %q", req.Target)
	}
	quality := req.Quality
	if quality == 0 {
		quality = 90
	}
	quality = clampQuality(quality)

	info, err := c.ImageInfo(ctx, req.Gallery, req.ImageID)
	if err != nil {
		return ConvertResult{}, err
	}

	srcFmt, _ := FormatFromFileType(info.FileType)

	if ok, _ := CheckRecipePolicy(info.SourceType, req.Target, req.AllowRecipeLoss); !ok {
		return ConvertResult{
			Skipped: true,
			Reason:  PolicySkipMessage(info.SourceType, req.Target),
			From:    srcFmt,
			To:      req.Target,
		}, nil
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

	if req.SkipSame && srcFmt == req.Target && req.Width == 0 && req.Height == 0 {
		return ConvertResult{
			Skipped: true,
			Reason:  "already " + spec.Label,
			From:    srcFmt,
			To:      req.Target,
		}, nil
	}

	if IsAnimated(ctx, srcFmt, data, c.Tools) {
		return ConvertResult{}, errors.New("animated images are not supported")
	}

	meta := ExtractMetadata(srcFmt, data)
	if meta == nil {
		meta = &Metadata{}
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

	orientation := EXIFOrientation(meta.EXIF)
	img, ow, oh := OrientImage(img, orientation)

	tw, th := TargetSize(ow, oh, req.Width, req.Height, req.LockRatio)
	img = ResizeImage(img, tw, th)

	warnings := PrepareMetadata(meta, req.Target, tw, th)

	var out []byte
	if spec.External {
		out, err = c.encodeExternal(ctx, req.Target, img, quality, meta)
		if err != nil {
			return ConvertResult{}, err
		}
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
		Replaced    bool     `json:"replaced"`
		TagWarnings []string `json:"tag_warnings"`
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &answer); err != nil {
			return fmt.Errorf("read Monbooru's replace response: %w", err)
		}
	}
	if !answer.Replaced {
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
			return nil, nil, errors.New("JPEG XL images need djxl; set the tools folder in the plugin settings")
		}
		exe, inName = c.Tools.DJXL, "in.jxl"
	case FormatAVIF:
		if c.Tools.AVIFDec == "" {
			return nil, nil, errors.New("AVIF images need avifdec; set the tools folder in the plugin settings")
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
			return nil, errors.New("AVIF encoding needs avifenc; set the tools folder in the plugin settings")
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
	pngBytes, err := EncodePNG(img, 0)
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

	var args []string
	if target == FormatJXL {
		if jxlKind == JXLEncoderJixel {
			// jixel-cli accepts -q (100 = lossless) and -e 1..10, cannot
			// force a container, and takes metadata through its own flags;
			// --exif/--xmp/--icc-profile make it write a container.
			args = []string{
				inPath, outPath,
				"-q", strconv.Itoa(quality),
				"-e", "7",
				"--quiet",
			}
			if exifPath != "" {
				args = append(args, "--exif", exifPath)
			}
			if xmpPath != "" {
				args = append(args, "--xmp", xmpPath)
			}
			if iccPath != "" {
				args = append(args, "--icc-profile", iccPath)
			}
		} else {
			args = []string{
				inPath, outPath,
				"-q", strconv.Itoa(quality),
				"-e", "7",
				"--container=1",
				"--compress_boxes=0",
				"--quiet",
			}
			if exifPath != "" {
				args = append(args, "-x", "exif="+exifPath)
			}
			if xmpPath != "" {
				args = append(args, "-x", "xmp="+xmpPath)
			}
			if iccPath != "" {
				args = append(args, "-x", "icc_pathname="+iccPath)
			}
		}
	} else {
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
		args = append(args, inPath, outPath)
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

func jxlEncoderMissingError(enc JXLEncoder) error {
	switch enc {
	case JXLEncoderLibJXL:
		return errors.New("JPEG XL encoding with libjxl needs cjxl; set the tools folder in the plugin settings")
	case JXLEncoderJixel:
		return errors.New("JPEG XL encoding with jixel-cli needs jixel-cli; set the tools folder in the plugin settings")
	default:
		return errors.New("JPEG XL encoding needs cjxl or jixel-cli; set the tools folder in the plugin settings")
	}
}
