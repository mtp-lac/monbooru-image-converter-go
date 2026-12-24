package main

import (
	"fmt"
	"strings"
)

const (
	metaKeyParameters   = "parameters"
	metaKeyPrompt       = "prompt"
	metaKeyWorkflow     = "workflow"
	metaKeyXMP          = "XML:com.adobe.xmp"
	extraPNGTextWarning = "extra PNG text chunks are kept only in PNG"
)

// ExtractMetadata reads whatever metadata is available from an encoded image.
// It never returns nil and always provides a non-nil Texts map.
func ExtractMetadata(format Format, data []byte) *Metadata {
	var m *Metadata
	switch format {
	case FormatPNG:
		m = ReadPNGMetadata(data)
	case FormatJPEG:
		m = ReadJPEGMetadata(data)
	case FormatWebP:
		m = ReadWebPMetadata(data)
	case FormatJXL:
		m = ReadJXLMetadata(data)
	case FormatAVIF:
		m = ReadAVIFMetadata(data)
	default:
		m = &Metadata{}
	}
	if m == nil {
		m = &Metadata{}
	}
	if m.Texts == nil {
		m.Texts = map[string]string{}
	}
	return m
}

// A1111Text returns the A1111 parameters text from the PNG text chunk or the
// EXIF UserComment (only when it looks like an A1111 payload).
func (m *Metadata) A1111Text() string {
	if m == nil {
		return ""
	}
	if t := m.Texts[metaKeyParameters]; t != "" {
		return t
	}
	if uc := EXIFUserComment(m.EXIF); looksLikeA1111(uc) {
		return uc
	}
	return ""
}

func looksLikeA1111(s string) bool {
	if s == "" {
		return false
	}
	if strings.Contains(s, "Negative prompt:") {
		return true
	}
	for _, line := range strings.Split(s, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "Steps:") {
			return true
		}
	}
	return false
}

// ComfyPromptText returns the ComfyUI prompt from the PNG text chunk or from
// EXIF Model with the "prompt:" prefix.
func (m *Metadata) ComfyPromptText() string {
	if m == nil {
		return ""
	}
	if t := m.Texts[metaKeyPrompt]; t != "" {
		return t
	}
	s := EXIFASCII(m.EXIF, exifTagModel)
	if strings.HasPrefix(s, "prompt:") {
		return strings.TrimPrefix(s, "prompt:")
	}
	return ""
}

// ComfyWorkflowText returns the ComfyUI workflow from the PNG text chunk or from
// EXIF Make with the "workflow:" prefix.
func (m *Metadata) ComfyWorkflowText() string {
	if m == nil {
		return ""
	}
	if t := m.Texts[metaKeyWorkflow]; t != "" {
		return t
	}
	s := EXIFASCII(m.EXIF, exifTagMake)
	if strings.HasPrefix(s, "workflow:") {
		return strings.TrimPrefix(s, "workflow:")
	}
	return ""
}

// HasA1111 reports whether an A1111 prompt recipe is present.
func (m *Metadata) HasA1111() bool { return m.A1111Text() != "" }

// HasComfyUI reports whether a ComfyUI prompt or workflow is present.
func (m *Metadata) HasComfyUI() bool {
	return m.ComfyPromptText() != "" || m.ComfyWorkflowText() != ""
}

// SyncRecipesForTarget makes recipe metadata available in the forms the target
// format supports: text chunks for PNG, and EXIF UserComment/Make/Model for
// every other format.
func (m *Metadata) SyncRecipesForTarget(target Format) {
	if m == nil {
		return
	}
	if m.Texts == nil {
		m.Texts = map[string]string{}
	}
	a1111 := m.A1111Text()
	prompt := m.ComfyPromptText()
	workflow := m.ComfyWorkflowText()

	if a1111 != "" {
		m.Texts[metaKeyParameters] = a1111
	}
	if prompt != "" {
		m.Texts[metaKeyPrompt] = prompt
	}
	if workflow != "" {
		m.Texts[metaKeyWorkflow] = workflow
	}

	if target == FormatPNG {
		return
	}
	if a1111 != "" {
		m.EXIF = SetEXIFUserComment(m.EXIF, a1111)
	}
	if prompt != "" {
		m.EXIF = SetEXIFASCII(m.EXIF, exifTagModel, "prompt:"+prompt)
	}
	if workflow != "" {
		m.EXIF = SetEXIFASCII(m.EXIF, exifTagMake, "workflow:"+workflow)
	}
}

// CheckColorPolicy reports whether output pixels after conversion will keep
// the intended colors. AVIF files tagged only by CICP (no valid RGB ICC
// profile) are safe when the primaries/transfer are sRGB-compatible, since
// avifdec outputs raw values without color conversion. A valid non-RGB ICC
// profile is dropped later, and a malformed one is unusable, so neither
// excuses non-sRGB CICP tags.
func CheckColorPolicy(srcFormat Format, meta *Metadata) (ok bool, reason string) {
	if srcFormat != FormatAVIF || meta == nil || meta.CICP == nil {
		return true, ""
	}
	if len(meta.ICC) > 0 {
		if cs, valid := iccColorSpace(meta.ICC); valid && cs == "RGB" {
			return true, ""
		}
	}
	c := meta.CICP
	primariesOK := c.Primaries == 1 || c.Primaries == 2
	transferOK := c.Transfer == 1 || c.Transfer == 2 || c.Transfer == 6 || c.Transfer == 7 || c.Transfer == 13
	if primariesOK && transferOK {
		return true, ""
	}
	return false, fmt.Sprintf("AVIF color tags (primaries %d, transfer %d) are not sRGB and no ICC profile is embedded", c.Primaries, c.Transfer)
}

// iccColorSpace returns the trimmed data colour space from a valid-looking
// ICC profile header (signature "acsp" at offset 36).
func iccColorSpace(icc []byte) (string, bool) {
	if len(icc) < 128 || string(icc[36:40]) != "acsp" {
		return "", false
	}
	return strings.TrimSpace(string(icc[16:20])), true
}

// PrepareMetadata prepares a Metadata struct for writing into target at the
// given output dimensions and returns human-readable warnings about fields the
// target cannot carry.
func PrepareMetadata(meta *Metadata, target Format, width, height int) []string {
	if meta == nil {
		return nil
	}
	meta.SyncRecipesForTarget(target)
	if len(meta.EXIF) > 0 {
		meta.EXIF = NormalizeEXIF(meta.EXIF, width, height)
	}
	var warnings []string
	addWarning := func(w string) {
		for _, x := range warnings {
			if x == w {
				return
			}
		}
		warnings = append(warnings, w)
	}
	if len(meta.ICC) > 0 {
		if cs, ok := iccColorSpace(meta.ICC); ok && cs != "RGB" {
			meta.ICC = nil
			addWarning(fmt.Sprintf("%s ICC profile dropped (output is RGB)", cs))
		}
	}
	if len(meta.IPTC) > 0 && target != FormatJPEG {
		addWarning("IPTC/Photoshop metadata is kept only in JPEG")
	}
	if target != FormatPNG {
		for k := range meta.Texts {
			if k == metaKeyParameters || k == metaKeyPrompt || k == metaKeyWorkflow || k == metaKeyXMP {
				continue
			}
			addWarning(extraPNGTextWarning)
			break
		}
	}
	return warnings
}

// WriteMetadata embeds metadata into an encoded image. JXL and AVIF rely on
// their external encoders for metadata embedding, so they are returned as-is.
func WriteMetadata(format Format, data []byte, meta *Metadata) ([]byte, []string, error) {
	switch format {
	case FormatPNG:
		return WritePNGMetadata(data, meta)
	case FormatJPEG:
		return WriteJPEGMetadata(data, meta)
	case FormatWebP:
		return WriteWebPMetadata(data, meta)
	case FormatJXL, FormatAVIF:
		return data, nil, nil
	default:
		return data, nil, nil
	}
}
