package main

// Shared types and constants used by every part of the plugin. This file is
// the contract between the codec layer, the metadata layer and the UI layer;
// keep it free of implementation.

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

// Config is the resolved plugin settings (see plugin.toml [settings]).
type Config struct {
	DefaultFormat   Format
	Quality         int
	SkipSame        bool
	AllowRecipeLoss bool
	ToolsDir        string
}

// Metadata is the format-neutral metadata carried through a conversion. Every
// byte slice is a raw payload without its container header.
type Metadata struct {
	EXIF  []byte            // TIFF payload starting with "II*\x00" or "MM\x00*"
	ICC   []byte            // ICC color profile
	XMP   []byte            // XMP packet
	IPTC  []byte            // Photoshop IRB payload from JPEG APP13 (best-effort)
	Texts map[string]string // PNG text chunks: parameters, prompt, workflow and others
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
}

// ConvertResult reports what happened to one image.
type ConvertResult struct {
	Skipped  bool
	Reason   string
	From     Format
	To       Format
	Width    int
	Height   int
	Warnings []string
}

// Toolchain holds the resolved external tool paths; an empty field means the
// tool was not found or failed validation.
type Toolchain struct {
	CJXL    string
	DJXL    string
	JXLInfo string
	AVIFEnc string
	AVIFDec string
}

func (t Toolchain) HasJXL() bool  { return t.CJXL != "" && t.DJXL != "" }
func (t Toolchain) HasAVIF() bool { return t.AVIFEnc != "" && t.AVIFDec != "" }
func (t Toolchain) Ready() bool   { return t.HasJXL() && t.HasAVIF() }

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
