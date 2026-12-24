package main

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strconv"
)

const jpegliFallbackWarning = "jpegli encoding failed; used the built-in JPEG encoder."

// encodeJPEG encodes pixel JPEG output with the selected backend and embeds
// metadata once, after either encoder has finished.
func (c *Converter) encodeJPEG(ctx context.Context, img image.Image, quality int, meta *Metadata) ([]byte, []string, error) {
	useJPEGli := c.JPEGEncoder == JpegEncoderJPEGLI || (c.JPEGEncoder != JpegEncoderGo && c.Tools.JPEGLI != "")
	var out []byte
	var warnings []string

	if useJPEGli {
		if c.Tools.JPEGLI == "" {
			return nil, nil, errors.New("JPEG encoding with jpegli needs cjpegli; put it in the plugin folder or set the tools folder in the plugin settings")
		}
		if _, err := parseEncoderArgs("cjpegli_extra_args", c.JPEGLIArgs); err != nil {
			return nil, nil, err
		}
		var err error
		out, err = c.encodeJPEGli(ctx, img, quality)
		if err != nil {
			if c.JPEGEncoder == JpegEncoderJPEGLI || ctx.Err() != nil {
				return nil, nil, err
			}
			jpegliErr := err
			out, err = EncodeJPEG(img, quality)
			if err != nil {
				return nil, nil, fmt.Errorf("jpegli encoding failed (%v); built-in JPEG encoding failed: %w", jpegliErr, err)
			}
			warnings = append(warnings, jpegliFallbackWarning)
		}
	} else {
		var err error
		out, err = EncodeJPEG(img, quality)
		if err != nil {
			return nil, nil, err
		}
	}

	withMetadata, metadataWarnings, err := WriteMetadata(FormatJPEG, out, meta)
	if err != nil {
		return nil, nil, err
	}
	warnings = append(warnings, metadataWarnings...)
	return withMetadata, warnings, nil
}

func (c *Converter) encodeJPEGli(ctx context.Context, img image.Image, quality int) ([]byte, error) {
	dir, err := os.MkdirTemp(c.TempDir, "convert-jpegli-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	inPath := filepath.Join(dir, "in.png")
	outPath := filepath.Join(dir, "out.jpg")
	pngBytes, err := encodePNGTool(FlattenAlpha(img, color.White))
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(inPath, pngBytes, 0o600); err != nil {
		return nil, err
	}
	extraArgs, err := parseEncoderArgs("cjpegli_extra_args", c.JPEGLIArgs)
	if err != nil {
		return nil, err
	}
	if _, err := RunTool(ctx, c.Tools.JPEGLI, jpegliArgs(inPath, outPath, quality, extraArgs...)...); err != nil {
		return nil, err
	}

	out, err := os.ReadFile(outPath)
	if err != nil {
		return nil, fmt.Errorf("cjpegli wrote no output: %w", err)
	}
	if len(out) == 0 {
		return nil, errors.New("cjpegli produced an empty JPEG file")
	}
	if format, ok := DetectFormat(out); !ok || format != FormatJPEG {
		return nil, errors.New("cjpegli did not produce a JPEG file")
	}
	return out, nil
}

func jpegliArgs(inPath, outPath string, quality int, extraArgs ...string) []string {
	args := []string{inPath, outPath, "-q", strconv.Itoa(clampQuality(quality)), "--yuv", "--quiet"}
	return append(args, extraArgs...)
}
