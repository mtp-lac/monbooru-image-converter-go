package main

// Shared types and constants used by every part of the plugin. This file is
// the contract between the codec layer, the metadata layer and the UI layer;
// keep it free of implementation.

import "strings"

// Format identifies one supported still image format.
type Format string

const (
	FormatPNG  Format = "png"
	FormatJPEG Format = "jpeg"
	FormatWebP Format = "webp"
	FormatJXL  Format = "jxl"
	FormatAVIF Format = "avif"
)

// FormatSpec describes one output format and what Monbooru can read back from
// a file in it.
type FormatSpec struct {
	Format           Format
	Label            string // "WebP", "JPEG", "PNG", "JPEG XL", "AVIF"
	Ext              string // ".webp"
	MonbooruFileType string // "webp", "jpeg", "png", "jxl", "avif"
	External         bool   // encoding/decoding needs cjxl/djxl or avifenc/avifdec
	KeepsA1111       bool   // Monbooru re-extracts A1111 prompts from this format
	KeepsComfy       bool   // Monbooru re-extracts ComfyUI prompts from this format
}

// JXLEncoder selects which JPEG XL encoder the plugin uses.
type JXLEncoder string

const (
	JXLEncoderAuto   JXLEncoder = "auto"   // prefer reference libjxl, fall back to jixel-cli
	JXLEncoderLibJXL JXLEncoder = "libjxl" // reference cjxl only
	JXLEncoderJixel  JXLEncoder = "jixel"  // jixel-cli only
)

// ParseJXLEncoder maps a setting value to a JXLEncoder, defaulting to auto.
func ParseJXLEncoder(s string) JXLEncoder {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "libjxl", "cjxl", "reference":
		return JXLEncoderLibJXL
	case "jixel", "jixel-cli", "jixelcli":
		return JXLEncoderJixel
	default:
		return JXLEncoderAuto
	}
}

// Label names the encoder for UI text.
func (e JXLEncoder) Label() string {
	switch e {
	case JXLEncoderLibJXL:
		return "libjxl"
	case JXLEncoderJixel:
		return "jixel-cli"
	default:
		return "auto"
	}
}

// JpegEncoder selects which encoder the plugin uses for JPEG output.
type JpegEncoder string

const (
	JpegEncoderAuto   JpegEncoder = "auto"   // prefer cjpegli, fall back to Go
	JpegEncoderJPEGLI JpegEncoder = "jpegli" // jpegli-redux cjpegli only
	JpegEncoderGo     JpegEncoder = "go"     // built-in Go encoder only
)

// ParseJpegEncoder maps a setting value to a JpegEncoder, defaulting to auto.
func ParseJpegEncoder(s string) JpegEncoder {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "jpegli", "jpegli-redux":
		return JpegEncoderJPEGLI
	case "go", "builtin":
		return JpegEncoderGo
	default:
		return JpegEncoderAuto
	}
}

// Label names the encoder for UI text.
func (e JpegEncoder) Label() string {
	switch e {
	case JpegEncoderJPEGLI:
		return "jpegli"
	case JpegEncoderGo:
		return "Go"
	default:
		return "auto"
	}
}

// EncoderTuning holds validated web settings. Empty choices mean automatic,
// distinct from an explicit "0". An unset effort uses defaultJXLEffort.
type EncoderTuning struct {
	CJXLEffort, JixelEffort int
	AVIFSpeed               string
	JPEGliChromaSubsampling string
	JPEGliProgressiveLevel  string
}

// Config is the resolved plugin settings (see plugin.toml [settings]).
type Config struct {
	MonbooruURL     string
	Tuning          EncoderTuning
	DefaultFormat   Format
	Quality         int
	SkipSame        bool
	LosslessJPEG    bool
	AllowRecipeLoss bool
	JXLEncoder      JXLEncoder
	JpegEncoder     JpegEncoder
	MaxMegapixels   int // 0 means no limit
}

// CICP is the colour information from an AVIF nclx box.
type CICP struct {
	Primaries uint16
	Transfer  uint16
	Matrix    uint16
	FullRange bool
}

// Metadata is the format-neutral metadata carried through a conversion. Every
// byte slice is a raw payload without its container header.
type Metadata struct {
	EXIF  []byte            // TIFF payload starting with "II*\x00" or "MM\x00*"
	ICC   []byte            // ICC color profile
	XMP   []byte            // XMP packet
	IPTC  []byte            // Photoshop IRB payload from JPEG APP13 (best-effort)
	Texts map[string]string // PNG text chunks: parameters, prompt, workflow and others
	CICP  *CICP             // AVIF nclx colour tags, when present
}

// ImageInfo is the subset of GET /api/v1/images/{id} the plugin uses.
type ImageInfo struct {
	ID         int64  `json:"id"`
	FileType   string `json:"file_type"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	FileSize   int64  `json:"file_size"`
	SourceType string `json:"source_type"`
}

// ConvertRequest is one image conversion. Width and Height are the requested
// output size in pixels, 0 meaning keep the source's dimension.
type ConvertRequest struct {
	Gallery         string
	ImageID         int64
	Target          Format
	Quality         int
	Width           int
	Height          int
	LockRatio       bool
	AllowRecipeLoss bool
	SkipSame        bool
	Info            *ImageInfo // optional; handlers pass the record they already read
}

// ConvertResult reports what happened to one image.
type ConvertResult struct {
	Skipped  bool
	Reason   string
	From     Format
	To       Format
	Width    int
	Height   int
	Lossless bool // original JPEG bitstream preserved or restored
	Warnings []string
}

// Toolchain holds the resolved external tool paths; an empty field means the
// tool was not found or failed validation.
type Toolchain struct {
	CJXL    string // reference libjxl cjxl
	Jixel   string // jixel-cli, a cjxl-compatible encoder
	DJXL    string
	JXLInfo string
	AVIFEnc string
	AVIFDec string
	JPEGLI  string // jpegli-redux cjpegli, an optional JPEG encoder
}

// HasJXL reports whether JPEG XL encode and decode are available with auto
// encoder selection.
func (t Toolchain) HasJXL() bool { return t.HasJXLFor(JXLEncoderAuto) }

// HasJXLFor reports whether JPEG XL encode, decode and animation inspection
// are available for enc. jxlinfo is required for JXL inputs (animation check).
func (t Toolchain) HasJXLFor(enc JXLEncoder) bool {
	path, _ := t.JXLEncoderPath(enc)
	return path != "" && t.DJXL != "" && t.JXLInfo != ""
}

// JXLEncoderPath resolves the encoder binary for enc and which kind it is. It
// returns "", "" when the requested encoder is not available.
func (t Toolchain) JXLEncoderPath(enc JXLEncoder) (string, JXLEncoder) {
	switch enc {
	case JXLEncoderLibJXL:
		if t.CJXL != "" {
			return t.CJXL, JXLEncoderLibJXL
		}
	case JXLEncoderJixel:
		if t.Jixel != "" {
			return t.Jixel, JXLEncoderJixel
		}
	default:
		if t.CJXL != "" {
			return t.CJXL, JXLEncoderLibJXL
		}
		if t.Jixel != "" {
			return t.Jixel, JXLEncoderJixel
		}
	}
	return "", ""
}

func (t Toolchain) HasAVIF() bool { return t.AVIFEnc != "" && t.AVIFDec != "" }

// HasJPEGLI reports whether the optional jpegli-redux JPEG encoder is present.
func (t Toolchain) HasJPEGLI() bool { return t.JPEGLI != "" }

func (t Toolchain) Ready() bool { return t.HasJXL() && t.HasAVIF() }

// RecipeLoss says which generation-prompt families Monbooru would stop seeing
// after a conversion.
type RecipeLoss struct {
	A1111   bool
	ComfyUI bool
}

func (l RecipeLoss) Any() bool { return l.A1111 || l.ComfyUI }

// String names the lost prompt families, e.g. "A1111 + ComfyUI prompts".
func (l RecipeLoss) String() string {
	switch {
	case l.A1111 && l.ComfyUI:
		return "A1111 + ComfyUI prompts"
	case l.A1111:
		return "the A1111 prompt"
	case l.ComfyUI:
		return "the ComfyUI prompt"
	default:
		return ""
	}
}
