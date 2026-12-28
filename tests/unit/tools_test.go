package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	monplug "github.com/monbooru/registry/sdk/go"
)

func TestToolsRunToolNonexistent(t *testing.T) {
	_, err := RunTool(context.Background(), "definitely-not-a-real-tool-monbooru-xyz")
	if err == nil {
		t.Fatal("RunTool with a nonexistent executable returned nil error")
	}
	if !strings.Contains(err.Error(), "definitely-not-a-real-tool-monbooru-xyz") {
		t.Errorf("error does not name the tool: %v", err)
	}
}

const (
	bannerReference = "cjxl v0.12.0 a7a9c78\nCopyright (c) the JPEG XL Project"
	bannerJixel     = "jixel-cli 0.5.16"
	bannerJXLInfo   = "Usage: jxlinfo.exe [-v] [-h] INPUT"
	bannerAVIF      = "Version: 1.4.2 (aom [enc/dec]:3.14.1)"
	// bannerJPEGLI is the default help jpegli-redux's cjpegli prints for -h,
	// derived from its tools/cjpegli.cc option table (verbosity 0 options) and
	// CommandLineParser::PrintHelp.
	bannerJPEGLI = `Usage: cjpegli INPUT OUTPUT [OPTIONS...]
 INPUT
    the input can be PPM, PNM, PFM, PAM, PGX, PNG, APNG, GIF, JPEG, EXR
 OUTPUT
    the compressed JPEG output file
 -d maxError, --distance=maxError
    Max. butteraugli distance, lower = higher quality.
    1.0 = visually lossless (default).
    Recommended range: 0.5 .. 3.0. Allowed range: 0.0 ... 25.0.
    Mutually exclusive with --quality and --target_size.
 -q QUALITY, --quality=QUALITY
    Quality setting (is remapped to --distance).    Default is quality 90.
    Quality values roughly match libjpeg quality.
    Recommended range: 68 .. 96. Allowed range: 1 .. 100.
    Mutually exclusive with --distance and --target_size.
 --chroma_subsampling=444|440|422|420
    Chroma subsampling setting.
 -p N, --progressive_level=N
    Progressive level setting. Range: 0 .. 2.
    Default: 2. Higher number is more scans, 0 means sequential.
 -v, --verbose
    Verbose output; can be repeated, also applies to help (!).

 -h, --help
    Prints this help message. Add -v (up to a total of 2 times) to see more options.
`
	// bannerLibJXLCJPEGLI is the help of the unrelated cjpegli shipped with
	// libjxl, which encodes JPEG XL rather than JPEG.
	bannerLibJXLCJPEGLI = `cjpegli v0.12.0 a7a9c78
Copyright (c) the JPEG XL Project
Usage: cjpegli [OPTIONS...] INPUT OUTPUT
  INPUT
     input image file
  OUTPUT
     the compressed JPEG XL output file
  -d maxError, --distance=maxError
     Max. butteraugli distance
  --chroma_subsampling=444|440|422|420
     Chroma subsampling setting.
`
)

// fakeBinaries stands in for the encoders during one test. Discovery is
// isolated: no MONBOORU_CONVERTER_TOOLS, an empty PATH and pluginDir as the
// plugin folder. Each file added with add exists and answers its probe with
// the given text; counts holds how often each path was run.
type fakeBinaries struct {
	banners map[string]string
	counts  map[string]int
}

func installFakeTools(t *testing.T, pluginDir string) *fakeBinaries {
	t.Helper()
	t.Setenv("MONBOORU_CONVERTER_TOOLS", "")
	t.Setenv("PATH", "")
	f := &fakeBinaries{banners: map[string]string{}, counts: map[string]int{}}
	oldRun, oldExe := runBinary, executableFolder
	runBinary = func(path, arg string) ([]byte, bool) {
		f.counts[path]++
		return []byte(f.banners[filepath.Clean(path)]), true
	}
	executableFolder = func() (string, error) {
		return filepath.Join(pluginDir, "image-converter-go"), nil
	}
	t.Cleanup(func() { runBinary, executableFolder = oldRun, oldExe })
	return f
}

// candidate is the first path probed for a tool placed as rel in base.
func candidate(base, rel string) string {
	return candidatePaths(base, rel)[0]
}

// add creates a tool file at path that answers with text.
func (f *fakeBinaries) add(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
		t.Fatalf("create %s: %v", path, err)
	}
	f.banners[path] = text
}

// probedOnce fails when any existing tool file was run more than once.
func (f *fakeBinaries) probedOnce(t *testing.T) {
	t.Helper()
	for path, n := range f.counts {
		if n != 1 {
			t.Errorf("%s was run %d times, want once", path, n)
		}
	}
}

// addToolchain adds a complete toolchain to dir with the given layouts: bare
// names when sub is "", the libjxl/, libavif/ and jpegli/ subfolders when sub
// is "sub".
func (f *fakeBinaries) addToolchain(t *testing.T, dir, layout string) {
	t.Helper()
	jxl, avif, jpegli := dir, dir, dir
	if layout == "sub" {
		jxl, avif, jpegli = filepath.Join(dir, "libjxl"), filepath.Join(dir, "libavif"), filepath.Join(dir, "jpegli")
	}
	f.add(t, candidate(jxl, "cjxl.exe"), bannerReference)
	f.add(t, candidate(jxl, "djxl.exe"), bannerReference)
	f.add(t, candidate(jxl, "jxlinfo.exe"), bannerJXLInfo)
	f.add(t, candidate(avif, "avifenc.exe"), bannerAVIF)
	f.add(t, candidate(avif, "avifdec.exe"), bannerAVIF)
	f.add(t, candidate(jpegli, "cjpegli.exe"), bannerJPEGLI)
}

func TestToolBaseDirs(t *testing.T) {
	pluginDir := t.TempDir()
	installFakeTools(t, pluginDir)
	bin := filepath.Join(pluginDir, "bin")

	t.Setenv("MONBOORU_CONVERTER_TOOLS", "")
	want := []string{pluginDir, bin}
	if got := toolBaseDirs(); !reflect.DeepEqual(got, want) {
		t.Fatalf("toolBaseDirs() = %q, want the plugin folder and its bin: %q", got, want)
	}

	t.Setenv("MONBOORU_CONVERTER_TOOLS", " E ")
	want = []string{"E", pluginDir, bin}
	if got := toolBaseDirs(); !reflect.DeepEqual(got, want) {
		t.Fatalf("toolBaseDirs = %q, want %q (environment, plugin folder, bin)", got, want)
	}

	// A folder named twice is searched once.
	t.Setenv("MONBOORU_CONVERTER_TOOLS", pluginDir)
	if got := toolBaseDirs(); !reflect.DeepEqual(got, []string{pluginDir, bin}) {
		t.Fatalf("duplicate base directories: %q", got)
	}
	t.Setenv("MONBOORU_CONVERTER_TOOLS", "")
	// No location specific to one machine or one install is scanned.
	for _, dir := range toolBaseDirs() {
		if strings.Contains(dir, "XL Converter") {
			t.Fatalf("toolBaseDirs hardcodes an install folder: %q", dir)
		}
	}
}

func TestPluginFolder(t *testing.T) {
	pluginDir := t.TempDir()
	installFakeTools(t, pluginDir)
	if got := pluginFolder(); got != pluginDir {
		t.Fatalf("pluginFolder() = %q, want the executable's folder %q", got, pluginDir)
	}

	// Without a usable executable path the working directory stands in.
	old := executableFolder
	t.Cleanup(func() { executableFolder = old })
	executableFolder = func() (string, error) { return "", context.Canceled }
	if got, want := pluginFolder(), mustWd(t); got != want {
		t.Fatalf("pluginFolder() without an executable = %q, want the working directory %q", got, want)
	}
	executableFolder = func() (string, error) { return "plugin", nil }
	if got, want := pluginFolder(), mustWd(t); got != want {
		t.Fatalf("pluginFolder() with a bare name = %q, want the working directory %q", got, want)
	}
}

func mustWd(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	return wd
}

// TestToolDefinitionsGenericLayouts keeps discovery free of install-specific
// layouts: only bare names and the libjxl/, libavif/ and jpegli/ subfolders.
func TestToolDefinitionsGenericLayouts(t *testing.T) {
	for _, def := range toolDefinitions {
		for _, rel := range def.cands {
			bare := !strings.Contains(rel, "/")
			sub := strings.HasPrefix(rel, "libjxl/") || strings.HasPrefix(rel, "libavif/") || strings.HasPrefix(rel, "jpegli/")
			if !bare && !sub {
				t.Errorf("%v candidate %q is neither a bare name nor in libjxl/, libavif/ or jpegli/", def.kind, rel)
			}
			if strings.Contains(rel, "libjxl-d") || strings.Contains(rel, "_bak") || !strings.HasSuffix(rel, ".exe") {
				t.Errorf("%v candidate %q is install-specific", def.kind, rel)
			}
		}
	}
	if len(toolDefinitions) != 7 {
		t.Errorf("toolDefinitions has %d tools, want 7", len(toolDefinitions))
	}
}

func TestDiscoverToolsLayouts(t *testing.T) {
	t.Run("bare names in the plugin folder", func(t *testing.T) {
		pluginDir := t.TempDir()
		f := installFakeTools(t, pluginDir)
		f.add(t, candidate(pluginDir, "cjxl.exe"), bannerReference)
		f.add(t, candidate(pluginDir, "jixel-cli.exe"), bannerJixel)
		f.add(t, candidate(pluginDir, "djxl.exe"), bannerReference)
		f.add(t, candidate(pluginDir, "jxlinfo.exe"), bannerJXLInfo)
		f.add(t, candidate(pluginDir, "avifenc.exe"), bannerAVIF)
		f.add(t, candidate(pluginDir, "avifdec.exe"), bannerAVIF)
		f.add(t, candidate(pluginDir, "cjpegli.exe"), bannerJPEGLI)

		tc := DiscoverTools()
		want := Toolchain{
			CJXL:    candidate(pluginDir, "cjxl.exe"),
			Jixel:   candidate(pluginDir, "jixel-cli.exe"),
			DJXL:    candidate(pluginDir, "djxl.exe"),
			JXLInfo: candidate(pluginDir, "jxlinfo.exe"),
			AVIFEnc: candidate(pluginDir, "avifenc.exe"),
			AVIFDec: candidate(pluginDir, "avifdec.exe"),
			JPEGLI:  candidate(pluginDir, "cjpegli.exe"),
		}
		if tc != want {
			t.Fatalf("DiscoverTools = %+v, want %+v", tc, want)
		}
		if !tc.Ready() {
			t.Errorf("toolchain %+v is not ready", tc)
		}
		if path, kind := tc.JXLEncoderPath(JXLEncoderAuto); path != tc.CJXL || kind != JXLEncoderLibJXL {
			t.Errorf("auto encoder = %q (%s), want reference %q", path, kind, tc.CJXL)
		}
		f.probedOnce(t)
	})

	t.Run("libjxl and libavif subfolders of plugin folder", func(t *testing.T) {
		dir := t.TempDir()
		f := installFakeTools(t, dir)
		f.addToolchain(t, dir, "sub")

		tc := DiscoverTools()
		if tc.CJXL != candidate(filepath.Join(dir, "libjxl"), "cjxl.exe") ||
			tc.DJXL != candidate(filepath.Join(dir, "libjxl"), "djxl.exe") ||
			tc.JXLInfo != candidate(filepath.Join(dir, "libjxl"), "jxlinfo.exe") {
			t.Errorf("JXL tools = %+v, want the libjxl subfolder of %s", tc, dir)
		}
		if tc.AVIFEnc != candidate(filepath.Join(dir, "libavif"), "avifenc.exe") ||
			tc.AVIFDec != candidate(filepath.Join(dir, "libavif"), "avifdec.exe") {
			t.Errorf("AVIF tools = %+v, want the libavif subfolder of %s", tc, dir)
		}
		if tc.JPEGLI != candidate(filepath.Join(dir, "jpegli"), "cjpegli.exe") {
			t.Errorf("JPEGLI = %q, want cjpegli in the jpegli subfolder of %s", tc.JPEGLI, dir)
		}
		if !tc.HasJPEGLI() {
			t.Errorf("toolchain %+v does not report HasJPEGLI", tc)
		}
		if tc.Jixel != "" {
			t.Errorf("Jixel = %q, want empty: there is no jixel-cli", tc.Jixel)
		}
		if !tc.Ready() {
			t.Errorf("toolchain %+v is not ready", tc)
		}
		f.probedOnce(t)
	})

	t.Run("bin subfolder of the plugin folder", func(t *testing.T) {
		pluginDir := t.TempDir()
		f := installFakeTools(t, pluginDir)
		f.addToolchain(t, filepath.Join(pluginDir, "bin"), "bare")

		if tc := DiscoverTools(); !tc.Ready() || tc.JXLInfo == "" || !tc.HasJPEGLI() {
			t.Errorf("DiscoverTools = %+v, want the tools of the bin subfolder", tc)
		}
		f.probedOnce(t)
	})

	// cjxl.exe is in both candidate lists: it is probed for reference cjxl,
	// found to be jixel-cli, and matched again as jixel from the cache.
	t.Run("one probe for jixel-cli named cjxl.exe", func(t *testing.T) {
		dir := t.TempDir()
		f := installFakeTools(t, dir)
		jixelPath := candidate(filepath.Join(dir, "libjxl"), "cjxl.exe")
		f.add(t, jixelPath, bannerJixel)

		tc := DiscoverTools()
		if tc.CJXL != "" {
			t.Errorf("CJXL = %q, want empty: jixel-cli is not reference libjxl", tc.CJXL)
		}
		if tc.Jixel != jixelPath {
			t.Errorf("Jixel = %q, want %q", tc.Jixel, jixelPath)
		}
		if n := f.counts[jixelPath]; n != 1 {
			t.Errorf("%s was run %d times, want once", jixelPath, n)
		}
	})

	// A reference cjxl is found as cjxl, then rejected as jixel without being
	// run again.
	t.Run("reference cjxl is not jixel", func(t *testing.T) {
		dir := t.TempDir()
		f := installFakeTools(t, dir)
		refPath := candidate(dir, "cjxl.exe")
		f.add(t, refPath, bannerReference)

		tc := DiscoverTools()
		if tc.CJXL != refPath {
			t.Errorf("CJXL = %q, want %q", tc.CJXL, refPath)
		}
		if tc.Jixel != "" {
			t.Errorf("Jixel = %q, want empty", tc.Jixel)
		}
		if n := f.counts[refPath]; n != 1 {
			t.Errorf("%s was run %d times, want once", refPath, n)
		}
	})

	// A partial environment override still allows tools from the plugin folder.
	t.Run("environment folder before plugin folder", func(t *testing.T) {
		pluginDir := t.TempDir()
		f := installFakeTools(t, pluginDir)
		envDir, dir := t.TempDir(), pluginDir
		t.Setenv("MONBOORU_CONVERTER_TOOLS", envDir)
		f.add(t, candidate(envDir, "cjxl.exe"), bannerReference)
		f.add(t, candidate(dir, "cjxl.exe"), bannerReference)
		f.add(t, candidate(dir, "jixel-cli.exe"), bannerJixel)

		tc := DiscoverTools()
		if tc.CJXL != candidate(envDir, "cjxl.exe") {
			t.Errorf("CJXL = %q, want the one of MONBOORU_CONVERTER_TOOLS", tc.CJXL)
		}
		if tc.Jixel != candidate(dir, "jixel-cli.exe") {
			t.Errorf("Jixel = %q, want the one in the plugin folder", tc.Jixel)
		}
	})

	t.Run("nothing installed", func(t *testing.T) {
		pluginDir := t.TempDir()
		f := installFakeTools(t, pluginDir)

		if tc := DiscoverTools(); tc != (Toolchain{}) {
			t.Errorf("DiscoverTools without tools = %+v, want empty", tc)
		}
		if len(f.counts) != 0 {
			t.Errorf("ran %d binaries, want none", len(f.counts))
		}
	})

	// A folder that carries a tool's name is not executed.
	t.Run("folder named like a tool", func(t *testing.T) {
		dir := t.TempDir()
		f := installFakeTools(t, dir)
		if err := os.MkdirAll(candidate(dir, "cjxl.exe"), 0o755); err != nil {
			t.Fatalf("create folder: %v", err)
		}

		if tc := DiscoverTools(); tc.CJXL != "" || len(f.counts) != 0 {
			t.Errorf("DiscoverTools = %+v after %d runs, want nothing run", tc, len(f.counts))
		}
	})
}

func TestPluginToolsRescan(t *testing.T) {
	dir := t.TempDir()
	f := installFakeTools(t, dir)
	ref, dec := candidate(dir, "cjxl.exe"), candidate(dir, "djxl.exe")
	f.add(t, ref, "unrecognized")
	f.add(t, dec, bannerReference)
	p := &plugin{Plugin: &monplug.Plugin{}}
	p.applySettings(monplug.Settings{"quality": float64(72), "tools_dir": t.TempDir(), "cjxl_effort": 1.0, "jixel_effort": 10.0, "avif_speed": "0", "jpegli_chroma_subsampling": "440", "jpegli_progressive_level": "0"})
	if len(f.counts) != 0 || p.tools() != (Toolchain{}) {
		t.Errorf("settings or tools() ran probes: %v", f.counts)
	}
	p.maybeRescanTools()
	p.maybeRescanTools()
	if tc := p.tools(); tc.CJXL != "" || tc.DJXL != dec || f.counts[ref] != 1 || f.counts[dec] != 1 {
		t.Errorf("unchanged tools: %+v, probes %v", tc, f.counts)
	}

	// Change size as well as the banner, even on coarse timestamp filesystems.
	f.addToolchain(t, dir, "bare")
	jpeg := candidate(dir, "cjpegli.exe")
	if err := os.Remove(jpeg); err != nil {
		t.Fatal(err)
	}
	p.maybeRescanTools()
	if tc := p.tools(); !tc.Ready() || tc.CJXL != ref || f.counts[ref] != 2 {
		t.Fatalf("after install: %+v, probes %v", tc, f.counts)
	}
	f.add(t, jpeg, bannerJPEGLI)
	p.maybeRescanTools()
	if f.counts[jpeg] != 0 {
		t.Fatal("complete auto toolchain rescanned")
	}
	p.applySettings(monplug.Settings{"jpeg_encoder": "jpegli", "quality": float64(85)})
	if f.counts[jpeg] != 0 || p.tools().JPEGLI != "" || p.tools().CJXL != ref {
		t.Fatal("settings changed toolchain or ran a probe")
	}
	p.maybeRescanTools()
	if p.tools().JPEGLI != jpeg || f.counts[jpeg] != 1 || f.counts[ref] != 2 || p.config().Quality != 85 {
		t.Errorf("forced jpegli: %+v, probes %v", p.tools(), f.counts)
	}
}

func TestToolsIncomplete(t *testing.T) {
	base := Toolchain{CJXL: "cjxl", DJXL: "djxl", JXLInfo: "jxlinfo", AVIFEnc: "avifenc", AVIFDec: "avifdec"}
	withJPEGLI := base
	withJPEGLI.JPEGLI = "cjpegli"

	cases := []struct {
		name    string
		tc      Toolchain
		jxl     JXLEncoder
		jpegEnc JpegEncoder
		want    bool
	}{
		{"complete auto without cjpegli", base, JXLEncoderAuto, JpegEncoderAuto, false},
		{"complete go without cjpegli", base, JXLEncoderAuto, JpegEncoderGo, false},
		{"forced jpegli missing", base, JXLEncoderAuto, JpegEncoderJPEGLI, true},
		{"forced jpegli present", withJPEGLI, JXLEncoderAuto, JpegEncoderJPEGLI, false},
		{"auto with cjpegli present", withJPEGLI, JXLEncoderAuto, JpegEncoderAuto, false},
		{"missing JXL still incomplete", Toolchain{AVIFEnc: "avifenc", AVIFDec: "avifdec", JPEGLI: "cjpegli"}, JXLEncoderAuto, JpegEncoderAuto, true},
		{"missing AVIF still incomplete", Toolchain{CJXL: "cjxl", DJXL: "djxl", JXLInfo: "jxlinfo", JPEGLI: "cjpegli"}, JXLEncoderAuto, JpegEncoderAuto, true},
		{"wrong JXL encoder still incomplete", base, JXLEncoderJixel, JpegEncoderAuto, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := toolsIncomplete(tc.tc, tc.jxl, tc.jpegEnc); got != tc.want {
				t.Fatalf("toolsIncomplete(%+v, %q, %q) = %v, want %v", tc.tc, tc.jxl, tc.jpegEnc, got, tc.want)
			}
		})
	}
}

// localTools requires an explicit opt-in before running external encoders.
// Discovery uses the same fallback locations as the plugin.
func localTools(t *testing.T) Toolchain {
	t.Helper()
	if strings.TrimSpace(os.Getenv("MONBOORU_CONVERTER_TOOLS")) == "" {
		t.Skip("MONBOORU_CONVERTER_TOOLS does not point to a tools folder")
	}
	return DiscoverTools()
}

func localJXLTools(t *testing.T) Toolchain {
	t.Helper()
	tools := localTools(t)
	path, _ := tools.JXLEncoderPath(JXLEncoderAuto)
	if path == "" || tools.DJXL == "" {
		t.Skip("the folder of MONBOORU_CONVERTER_TOOLS has no JPEG XL encoder or no djxl")
	}
	return tools
}

func TestToolsDiscoverPreparedFolder(t *testing.T) {
	tools := localTools(t)

	// Every tool that was found answers its probe as expected.
	checks := []struct {
		name, path, arg, want string
	}{
		{"cjxl", tools.CJXL, "-V", "jpeg xl"},
		{"jixel-cli", tools.Jixel, "-V", "jixel"},
		{"djxl", tools.DJXL, "-V", "jpeg xl"},
		{"jxlinfo", tools.JXLInfo, "-h", "jxlinfo"},
		{"avifenc", tools.AVIFEnc, "-V", "Version:"},
		{"avifdec", tools.AVIFDec, "-V", "Version:"},
		{"cjpegli", tools.JPEGLI, "-h", "the compressed JPEG output file"},
	}
	for _, c := range checks {
		if c.path == "" {
			continue
		}
		out, ok := runProcess(c.path, c.arg)
		if !ok {
			t.Errorf("%s at %s did not answer %s", c.name, c.path, c.arg)
			continue
		}
		if !strings.Contains(strings.ToLower(string(out)), strings.ToLower(c.want)) {
			t.Errorf("%s at %s did not print %q: %q", c.name, c.path, c.want, out)
		}
	}
	// The reference encoder is never jixel-cli.
	if strings.Contains(strings.ToLower(tools.CJXL), "jixel") {
		t.Errorf("CJXL = %q, a jixel-cli path", tools.CJXL)
	}
	if tools.CJXL != "" {
		if path, kind := tools.JXLEncoderPath(JXLEncoderAuto); path != tools.CJXL || kind != JXLEncoderLibJXL {
			t.Errorf("auto encoder = %q (%s), want reference %q", path, kind, tools.CJXL)
		}
	} else if path, kind := tools.JXLEncoderPath(JXLEncoderAuto); tools.Jixel != "" && (path != tools.Jixel || kind != JXLEncoderJixel) {
		t.Errorf("auto encoder = %q (%s), want jixel-cli %q", path, kind, tools.Jixel)
	}
	if (tools.CJXL != "" || tools.Jixel != "") && !tools.HasJXL() {
		t.Errorf("incomplete prepared JXL toolchain %+v", tools)
	}
	if tools == (Toolchain{}) {
		t.Fatal("no prepared tools detected")
	}
}

func TestDiscoverToolsJPEGLI(t *testing.T) {
	t.Run("bare cjpegli", func(t *testing.T) {
		pluginDir := t.TempDir()
		f := installFakeTools(t, pluginDir)
		path := candidate(pluginDir, "cjpegli.exe")
		f.add(t, path, bannerJPEGLI)

		tc := DiscoverTools()
		if tc.JPEGLI != path || !tc.HasJPEGLI() {
			t.Fatalf("JPEGLI = %q, want %q", tc.JPEGLI, path)
		}
		f.probedOnce(t)
	})

	t.Run("jpegli subfolder of plugin folder", func(t *testing.T) {
		dir := t.TempDir()
		f := installFakeTools(t, dir)
		path := candidate(filepath.Join(dir, "jpegli"), "cjpegli.exe")
		f.add(t, path, bannerJPEGLI)

		tc := DiscoverTools()
		if tc.JPEGLI != path {
			t.Fatalf("JPEGLI = %q, want %q", tc.JPEGLI, path)
		}
		f.probedOnce(t)
	})

	t.Run("libjxl cjpegli is rejected", func(t *testing.T) {
		dir := t.TempDir()
		f := installFakeTools(t, dir)
		f.add(t, candidate(dir, "cjpegli.exe"), bannerLibJXLCJPEGLI)

		if tc := DiscoverTools(); tc.JPEGLI != "" {
			t.Fatalf("JPEGLI = %q, want empty: libjxl cjpegli encodes JPEG XL, not JPEG", tc.JPEGLI)
		}
	})

	t.Run("rejected libjxl cjpegli falls through to jpegli subfolder", func(t *testing.T) {
		dir := t.TempDir()
		f := installFakeTools(t, dir)
		f.add(t, candidate(dir, "cjpegli.exe"), bannerLibJXLCJPEGLI)
		want := candidate(filepath.Join(dir, "jpegli"), "cjpegli.exe")
		f.add(t, want, bannerJPEGLI)

		if tc := DiscoverTools(); tc.JPEGLI != want {
			t.Fatalf("JPEGLI = %q, want %q", tc.JPEGLI, want)
		}
	})

	t.Run("bare cjpegli preferred when both match", func(t *testing.T) {
		dir := t.TempDir()
		f := installFakeTools(t, dir)
		f.add(t, candidate(dir, "cjpegli.exe"), bannerJPEGLI)
		sub := candidate(filepath.Join(dir, "jpegli"), "cjpegli.exe")
		f.add(t, sub, bannerJPEGLI)

		// Candidates are tried in order: the bare cjpegli.exe wins.
		if tc := DiscoverTools(); tc.JPEGLI != candidate(dir, "cjpegli.exe") {
			t.Fatalf("JPEGLI = %q, want the bare cjpegli.exe", tc.JPEGLI)
		}
	})
}

func TestToolOutputMatches(t *testing.T) {
	cases := []struct {
		name string
		kind toolKind
		out  string
		want bool
	}{
		{"reference cjxl", toolCJXL, "cjxl v0.12.0 a7a9c78\nCopyright (c) the JPEG XL Project", true},
		{"jixel as cjxl", toolCJXL, "jixel-cli 0.5.16", false},
		{"reference djxl", toolDJXL, "djxl v0.12.0 a7a9c78\nCopyright (c) the JPEG XL Project", true},
		{"jixel as djxl", toolDJXL, "jixel-cli 0.5.16", false},
		{"jixel", toolJixel, "jixel-cli 0.5.16", true},
		{"reference as jixel", toolJixel, "cjxl v0.12.0 a7a9c78\nCopyright (c) the JPEG XL Project", false},
		{"avifenc", toolAVIFEnc, "Version: 1.4.2 (aom [enc/dec]:3.14.1)", true},
		{"avifdec", toolAVIFDec, "Version: 1.4.2 (aom [enc/dec]:3.14.1)", true},
		{"jxlinfo", toolJXLInfo, "Usage: jxlinfo.exe [-v] [-h] INPUT", true},
		{"jpegli-redux cjpegli help", toolJPEGLI, bannerJPEGLI, true},
		{"libjxl cjpegli help", toolJPEGLI, bannerLibJXLCJPEGLI, false},
		{"libjxl cjpegli even with both phrases", toolJPEGLI, "the compressed JPEG output file\n--chroma_subsampling\nJPEG XL", false},
		{"cjpegli missing chroma option", toolJPEGLI, "Usage: cjpegli INPUT OUTPUT\nthe compressed JPEG output file", false},
		{"cjpegli missing output phrase", toolJPEGLI, "Usage: cjpegli INPUT OUTPUT\n--chroma_subsampling", false},
		{"reference cjxl as cjpegli", toolJPEGLI, bannerReference, false},
		{"empty cjpegli", toolJPEGLI, "", false},
		{"empty", toolJixel, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := toolOutputMatches(tc.kind, []byte(tc.out)); got != tc.want {
				t.Fatalf("toolOutputMatches(%v, %q) = %v, want %v", tc.kind, tc.out, got, tc.want)
			}
		})
	}
}

func TestJXLEncoderPathResolution(t *testing.T) {
	onlyRef := Toolchain{CJXL: "ref-cjxl", DJXL: "djxl"}
	if path, kind := onlyRef.JXLEncoderPath(JXLEncoderAuto); path != "ref-cjxl" || kind != JXLEncoderLibJXL {
		t.Errorf("onlyRef auto = %q (%s), want ref-cjxl (libjxl)", path, kind)
	}
	if path, kind := onlyRef.JXLEncoderPath(JXLEncoderJixel); path != "" || kind != "" {
		t.Errorf("onlyRef jixel = %q (%s), want unavailable", path, kind)
	}
	if onlyRef.HasJXLFor(JXLEncoderJixel) {
		t.Error("onlyRef.HasJXLFor(jixel) = true, want false")
	}

	onlyJixel := Toolchain{Jixel: "jixel-cli", DJXL: "djxl", JXLInfo: "jxlinfo"}
	if path, kind := onlyJixel.JXLEncoderPath(JXLEncoderAuto); path != "jixel-cli" || kind != JXLEncoderJixel {
		t.Errorf("onlyJixel auto = %q (%s), want jixel-cli (jixel)", path, kind)
	}
	if path, kind := onlyJixel.JXLEncoderPath(JXLEncoderLibJXL); path != "" || kind != "" {
		t.Errorf("onlyJixel libjxl = %q (%s), want unavailable", path, kind)
	}
	if !onlyJixel.HasJXLFor(JXLEncoderJixel) || !onlyJixel.HasJXLFor(JXLEncoderAuto) {
		t.Error("onlyJixel should be ready for auto and jixel")
	}
	if (Toolchain{Jixel: "jixel-cli", DJXL: "djxl"}).HasJXLFor(JXLEncoderJixel) {
		t.Error("JXL without jxlinfo must not report HasJXLFor")
	}

	both := Toolchain{CJXL: "ref-cjxl", Jixel: "jixel-cli", DJXL: "djxl"}
	if path, kind := both.JXLEncoderPath(JXLEncoderAuto); path != "ref-cjxl" || kind != JXLEncoderLibJXL {
		t.Errorf("both auto = %q (%s), want reference cjxl", path, kind)
	}
	if path, kind := both.JXLEncoderPath(JXLEncoderJixel); path != "jixel-cli" || kind != JXLEncoderJixel {
		t.Errorf("both jixel = %q (%s), want jixel-cli", path, kind)
	}
	if path, kind := both.JXLEncoderPath(JXLEncoderLibJXL); path != "ref-cjxl" || kind != JXLEncoderLibJXL {
		t.Errorf("both libjxl = %q (%s), want ref-cjxl", path, kind)
	}

	noDec := Toolchain{Jixel: "jixel-cli"}
	if noDec.HasJXL() || noDec.HasJXLFor(JXLEncoderJixel) {
		t.Error("encoder without djxl must not report HasJXL")
	}
	if path, kind := noDec.JXLEncoderPath(JXLEncoderJixel); path != "jixel-cli" || kind != JXLEncoderJixel {
		t.Errorf("noDec jixel encoder path = %q (%s), want jixel-cli", path, kind)
	}
}

func TestJXLEncoderParse(t *testing.T) {
	cases := []struct {
		in   string
		want JXLEncoder
	}{
		{"", JXLEncoderAuto},
		{"auto", JXLEncoderAuto},
		{"libjxl", JXLEncoderLibJXL},
		{"LIBJXL", JXLEncoderLibJXL},
		{"jixel", JXLEncoderJixel},
		{"jixel-cli", JXLEncoderJixel},
		{" jixel ", JXLEncoderJixel},
		{"nope", JXLEncoderAuto},
	}
	for _, tc := range cases {
		if got := ParseJXLEncoder(tc.in); got != tc.want {
			t.Errorf("ParseJXLEncoder(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestEncoderArgs(t *testing.T) {
	defaults := Converter{}
	for _, speed := range []string{"0", "10"} {
		c := Converter{Tuning: EncoderTuning{AVIFSpeed: speed, CJXLEffort: 2, JPEGliProgressiveLevel: "1"}}
		want := []string{"-q", "90", "-y", "444", "--exif", "e", "--xmp", "x", "--icc", "i", "--speed", speed, "in", "out"}
		if got := c.avifArgs("in", "out", 90, "e", "x", "i"); !reflect.DeepEqual(got, want) {
			t.Errorf("lossy %q, want %q", got, want)
		}
		want = []string{"--lossless", "-y", "444", "--xmp", "x", "--speed", speed, "in", "out"}
		if got := c.avifArgs("in", "out", 100, "", "x", ""); !reflect.DeepEqual(got, want) {
			t.Errorf("lossless %q, want %q", got, want)
		}
	}
	both := Toolchain{CJXL: "ref", Jixel: "jixel"}
	for _, tc := range []struct {
		tools           Toolchain
		pref            JXLEncoder
		pixel, lossless []string
	}{
		{both, JXLEncoderAuto, []string{"in", "out", "-q", "88", "-e", "1", "--container=1", "--compress_boxes=0", "--quiet", "-x", "exif=e"}, []string{"in", "out", "-e", "1", "-j", "1", "--container=1", "--compress_boxes=0", "--quiet"}},
		{both, JXLEncoderLibJXL, []string{"in", "out", "-q", "88", "-e", "1", "--container=1", "--compress_boxes=0", "--quiet", "-x", "exif=e"}, []string{"in", "out", "-e", "1", "-j", "1", "--container=1", "--compress_boxes=0", "--quiet"}},
		{both, JXLEncoderJixel, []string{"in", "out", "-q", "88", "-e", "10", "--quiet", "--exif", "e"}, []string{"in", "out", "-e", "10", "-j", "1", "--quiet"}},
		{Toolchain{Jixel: "only"}, JXLEncoderAuto, []string{"in", "out", "-q", "88", "-e", "10", "--quiet", "--exif", "e"}, []string{"in", "out", "-e", "10", "-j", "1", "--quiet"}},
	} {
		p := &plugin{Plugin: &monplug.Plugin{}}
		p.state.Store(&runtimeState{tc: tc.tools})
		p.applySettings(monplug.Settings{"jxl_encoder": string(tc.pref), "cjxl_effort": 1.0, "jixel_effort": 10.0, "avif_speed": "0", "jpegli_progressive_level": "2"})
		c, _ := p.converter()
		_, kind := c.Tools.JXLEncoderPath(c.JXLEncoder)
		if got := c.jxlArgs(kind, "in", "out", 88, "e", "", ""); !reflect.DeepEqual(got, tc.pixel) {
			t.Errorf("%s pixel %q, want %q", tc.pref, got, tc.pixel)
		}
		if got := c.jxlLosslessJPEGArgs(kind, "in", "out"); !reflect.DeepEqual(got, tc.lossless) {
			t.Errorf("%s JPEG %q, want %q", tc.pref, got, tc.lossless)
		}
	}

	cases := []struct {
		name string
		got  []string
		want []string
	}{
		{
			"reference cjxl with metadata",
			defaults.jxlArgs(JXLEncoderLibJXL, "in.png", "out.jxl", 90, "exif.bin", "xmp.bin", "icc.bin"),
			[]string{"in.png", "out.jxl", "-q", "90", "-e", "7", "--container=1", "--compress_boxes=0", "--quiet", "-x", "exif=exif.bin", "-x", "xmp=xmp.bin", "-x", "icc_pathname=icc.bin"},
		},
		{
			"reference cjxl without metadata",
			defaults.jxlArgs(JXLEncoderLibJXL, "in.png", "out.jxl", 100, "", "", ""),
			[]string{"in.png", "out.jxl", "-q", "100", "-e", "7", "--container=1", "--compress_boxes=0", "--quiet"},
		},
		{
			"jixel-cli with metadata",
			defaults.jxlArgs(JXLEncoderJixel, "in.png", "out.jxl", 90, "exif.bin", "xmp.bin", "icc.bin"),
			[]string{"in.png", "out.jxl", "-q", "90", "-e", "7", "--quiet", "--exif", "exif.bin", "--xmp", "xmp.bin", "--icc-profile", "icc.bin"},
		},
		{
			"jixel-cli without metadata",
			defaults.jxlArgs(JXLEncoderJixel, "in.png", "out.jxl", 90, "", "", ""),
			[]string{"in.png", "out.jxl", "-q", "90", "-e", "7", "--quiet"},
		},
		{
			"reference cjxl lossless JPEG",
			defaults.jxlLosslessJPEGArgs(JXLEncoderLibJXL, "in.jpg", "out.jxl"),
			[]string{"in.jpg", "out.jxl", "-e", "7", "-j", "1", "--container=1", "--compress_boxes=0", "--quiet"},
		},
		{
			"jixel-cli lossless JPEG",
			defaults.jxlLosslessJPEGArgs(JXLEncoderJixel, "in.jpg", "out.jxl"),
			[]string{"in.jpg", "out.jxl", "-e", "7", "-j", "1", "--quiet"},
		},
		{
			"avifenc lossy with metadata",
			defaults.avifArgs("in.png", "out.avif", 90, "exif.bin", "xmp.bin", "icc.bin"),
			[]string{"-q", "90", "-y", "444", "--exif", "exif.bin", "--xmp", "xmp.bin", "--icc", "icc.bin", "in.png", "out.avif"},
		},
		{
			"avifenc lossless without metadata",
			defaults.avifArgs("in.png", "out.avif", 100, "", "", ""),
			[]string{"--lossless", "-y", "444", "in.png", "out.avif"},
		},
		{
			"jixel-cli with XMP only",
			defaults.jxlArgs(JXLEncoderJixel, "in.png", "out.jxl", 80, "", "xmp.bin", ""),
			[]string{"in.png", "out.jxl", "-q", "80", "-e", "7", "--quiet", "--xmp", "xmp.bin"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !reflect.DeepEqual(tc.got, tc.want) {
				t.Fatalf("args = %q, want %q", tc.got, tc.want)
			}
		})
	}
}

func TestExternalAVIFRoundTrip(t *testing.T) {
	tools := localTools(t)
	if !tools.HasAVIF() {
		t.Skip("prepared folder lacks AVIF tools")
	}
	icc, err := os.ReadFile(filepath.Join("tests", "unit", "testdata", "srgb.icc"))
	if err != nil {
		t.Fatal(err)
	}
	meta := &Metadata{EXIF: SetEXIFUserComment(nil, "AVIF test"), ICC: icc, XMP: []byte("<xmpmeta>test</xmpmeta>")}
	img := metaTestImage()
	for _, speed := range []string{"auto", "0", "10"} {
		for _, quality := range []int{90, 100} {
			t.Run(fmt.Sprintf("speed-%s/q%d", speed, quality), func(t *testing.T) {
				c := &Converter{Tools: tools, TempDir: t.TempDir(), Tuning: ConfigFromSettings(monplug.Settings{"avif_speed": speed}).Tuning}
				if speed != "auto" {
					c.Options.AVIFJobs = 2
				}
				out, err := c.encodeExternal(context.Background(), FormatAVIF, img, quality, meta)
				if err != nil {
					t.Fatal(err)
				}
				if avifAnimated(out) {
					t.Fatal("encoded still detected as animation")
				}
				back := ReadAVIFMetadata(out)
				if !bytes.Equal(back.EXIF, meta.EXIF) || !bytes.Equal(back.XMP, meta.XMP) || !bytes.Equal(back.ICC, icc) {
					t.Fatal("AVIF metadata changed")
				}
				decoded, _, err := c.decodeExternal(context.Background(), FormatAVIF, out)
				if err != nil {
					t.Fatal(err)
				}
				if decoded.Bounds() != img.Bounds() {
					t.Fatal("AVIF dimensions changed")
				}
			})
		}
	}
}

// TestExternalLosslessJPEGTranscode exercises the lossless JPEG <-> JXL
// transcode and reconstruction with every JPEG XL encoder of the prepared tools
// folder. It needs MONBOORU_CONVERTER_TOOLS to point at that folder.
func TestExternalLosslessJPEGTranscode(t *testing.T) {
	tools := localJXLTools(t)
	var encoders []JXLEncoder
	if tools.CJXL != "" {
		encoders = append(encoders, JXLEncoderLibJXL)
	}
	if tools.Jixel != "" {
		encoders = append(encoders, JXLEncoderJixel)
	}

	exif := SetEXIFUserComment(nil, "masterpiece\nNegative prompt: lowres\nSteps: 20")
	exif = SetEXIFASCII(exif, exifTagMake, "TestCam")
	icc, err := os.ReadFile(filepath.Join("tests", "unit", "testdata", "srgb.icc"))
	if err != nil {
		t.Fatalf("read testdata/srgb.icc: %v", err)
	}
	xmp := []byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/">lossless jpeg test 日本語</x:xmpmeta>`)
	iptc := []byte("8BIM\x04\x04\x00\x00\x00\x00\x00\x00\x00\x00")
	img := metaTestImage()

	rawJPEG, err := EncodePixels(FormatJPEG, img, 85)
	if err != nil {
		t.Fatalf("EncodePixels JPEG: %v", err)
	}
	originalJPEG, _, err := WriteJPEGMetadata(rawJPEG, &Metadata{EXIF: exif, ICC: icc, XMP: xmp, IPTC: iptc})
	if err != nil {
		t.Fatalf("WriteJPEGMetadata: %v", err)
	}
	if got, ok := DetectFormat(originalJPEG); !ok || got != FormatJPEG {
		t.Fatalf("original DetectFormat = %q, %v, want jpeg", got, ok)
	}

	for _, enc := range encoders {
		for _, effort := range []int{1, 7, 10} {
			t.Run(fmt.Sprintf("%s/effort-%d", enc.Label(), effort), func(t *testing.T) {
				c := &Converter{Tools: tools, JXLEncoder: enc, TempDir: t.TempDir(), Tuning: EncoderTuning{CJXLEffort: effort, JixelEffort: effort}}
				if effort != 7 {
					c.Options = EncoderOptions{CJXLThreads: 2, JixelThreads: 2}
				}
				jxl, err := c.transcodeJPEGToJXL(context.Background(), originalJPEG)
				if err != nil {
					t.Fatalf("transcodeJPEGToJXL: %v", err)
				}
				if got, ok := DetectFormat(jxl); !ok || got != FormatJXL {
					t.Fatalf("DetectFormat = %q, %v, want jxl", got, ok)
				}
				if !jxlHasJPEGReconstruction(jxl) {
					t.Fatal("transcoded JXL has no JPEG reconstruction data")
				}
				back := ReadJXLMetadata(jxl)
				if !bytes.Equal(back.EXIF, exif) {
					t.Errorf("EXIF round-trip mismatch: got %d bytes, want %d", len(back.EXIF), len(exif))
				}
				if !bytes.Equal(back.XMP, xmp) {
					t.Errorf("XMP round-trip mismatch: got %q, want %q", back.XMP, xmp)
				}

				reconstructed, w, h, err := c.reconstructJPEGFromJXL(context.Background(), jxl)
				if err != nil {
					t.Fatalf("reconstructJPEGFromJXL: %v", err)
				}
				if got, ok := DetectFormat(reconstructed); !ok || got != FormatJPEG {
					t.Fatalf("reconstructed DetectFormat = %q, %v, want jpeg", got, ok)
				}
				if !bytes.Equal(originalJPEG, reconstructed) {
					t.Errorf("reconstructed JPEG differs from original: got %d bytes, want %d", len(reconstructed), len(originalJPEG))
				}
				if w != 8 || h != 6 {
					t.Errorf("reconstructed dimensions = %dx%d, want 8x6", w, h)
				}
			})
		}
	}

	// A normal PNG -> JXL encode carries no JPEG reconstruction data.
	for _, enc := range encoders {
		t.Run("png "+enc.Label(), func(t *testing.T) {
			c := &Converter{Tools: tools, JXLEncoder: enc, TempDir: t.TempDir()}
			out, err := c.encodeExternal(context.Background(), FormatJXL, img, 100, &Metadata{EXIF: exif, ICC: icc, XMP: xmp})
			if err != nil {
				t.Fatalf("encodeExternal: %v", err)
			}
			if jxlHasJPEGReconstruction(out) {
				t.Fatal("PNG -> JXL output unexpectedly has JPEG reconstruction data")
			}
		})
	}
}

// TestExternalJXLEncodeRoundTrip exercises every JPEG XL encoder of the
// prepared tools folder against djxl, checking metadata and lossless pixels at
// quality 100. It needs MONBOORU_CONVERTER_TOOLS to point at that folder.
func TestExternalJXLEncodeRoundTrip(t *testing.T) {
	tools := localJXLTools(t)
	var encoders []JXLEncoder
	if tools.CJXL != "" {
		encoders = append(encoders, JXLEncoderLibJXL)
	}
	if tools.Jixel != "" {
		encoders = append(encoders, JXLEncoderJixel)
	}

	exif := SetEXIFUserComment(nil, "masterpiece\nNegative prompt: lowres\nSteps: 20")
	exif = SetEXIFASCII(exif, exifTagMake, "TestCam")
	icc, err := os.ReadFile(filepath.Join("tests", "unit", "testdata", "srgb.icc"))
	if err != nil {
		t.Fatalf("read testdata/srgb.icc: %v", err)
	}
	xmp := []byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/">jxl test 日本語</x:xmpmeta>`)
	img := metaTestImage()

	for _, enc := range encoders {
		for _, effort := range []int{1, 7, 10} {
			t.Run(fmt.Sprintf("%s/effort-%d", enc.Label(), effort), func(t *testing.T) {
				c := &Converter{Tools: tools, JXLEncoder: enc, TempDir: t.TempDir(), Tuning: EncoderTuning{CJXLEffort: effort, JixelEffort: effort}}
				if effort != 7 {
					c.Options = EncoderOptions{CJXLThreads: 2, JixelThreads: 2}
				}
				meta := &Metadata{EXIF: exif, ICC: icc, XMP: xmp}
				out, err := c.encodeExternal(context.Background(), FormatJXL, img, 100, meta)
				if err != nil {
					t.Fatalf("encodeExternal: %v", err)
				}
				if got, ok := DetectFormat(out); !ok || got != FormatJXL {
					t.Fatalf("DetectFormat = %q, %v, want jxl", got, ok)
				}
				back := ReadJXLMetadata(out)
				if !bytes.Equal(back.EXIF, exif) {
					t.Errorf("EXIF round-trip mismatch: got %d bytes, want %d", len(back.EXIF), len(exif))
				}
				if !bytes.Equal(back.XMP, xmp) {
					t.Errorf("XMP round-trip mismatch: got %q, want %q", back.XMP, xmp)
				}

				decoded, gotICC, err := c.decodeExternal(context.Background(), FormatJXL, out)
				if err != nil {
					t.Fatalf("decodeExternal: %v", err)
				}
				if !bytes.Equal(gotICC, icc) {
					t.Errorf("ICC round-trip mismatch: got %d bytes, want %d", len(gotICC), len(icc))
				}
				b := img.Bounds()
				for y := b.Min.Y; y < b.Max.Y; y++ {
					for x := b.Min.X; x < b.Max.X; x++ {
						want := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
						got := color.NRGBAModel.Convert(decoded.At(x, y)).(color.NRGBA)
						if want != got {
							t.Fatalf("pixel (%d,%d) = %+v, want %+v (quality 100 should be lossless)", x, y, got, want)
						}
					}
				}
			})
		}
	}
}

func TestDiscoveryRefreshesPATHAndForgetsRemovedTools(t *testing.T) {
	f := installFakeTools(t, t.TempDir())
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	p := newToolProber()
	if tc := p.discover(); tc.DJXL != "" {
		t.Fatal("unexpected PATH match")
	}
	path := candidate(dir, "djxl.exe")
	f.add(t, path, bannerReference)
	for range 2 {
		if tc := p.discover(); tc.DJXL != path {
			t.Fatalf("PATH install: %+v", tc)
		}
	}
	f.probedOnce(t)
	// Rename back to restore the exact fingerprint.
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if tc := p.discover(); tc.DJXL != "" {
		t.Fatal("removed tool still available")
	}
	if err := os.Rename(path+".old", path); err != nil {
		t.Fatal(err)
	}
	if tc := p.discover(); tc.DJXL != path || f.counts[path] != 2 {
		t.Fatalf("reinstall: %+v, probes %v", tc, f.counts)
	}
}

func TestDiscoveryRetriesTransientFailureOncePerScan(t *testing.T) {
	dir := t.TempDir()
	f := installFakeTools(t, dir)
	path := candidate(dir, "cjxl.exe")
	f.add(t, path, bannerReference)
	probe := runBinary
	runBinary = func(path, arg string) ([]byte, bool) {
		out, ok := probe(path, arg)
		if f.counts[path] == 1 {
			return nil, false
		}
		return out, ok
	}
	p := newToolProber()
	if tc := p.discover(); tc.CJXL != "" || f.counts[path] != 1 {
		t.Fatalf("failed launch: %+v, probes %v", tc, f.counts)
	}
	for range 2 {
		if tc := p.discover(); tc.CJXL != path || f.counts[path] != 2 {
			t.Fatalf("retry: %+v, probes %v", tc, f.counts)
		}
	}
}

func TestSettingsDuringRescan(t *testing.T) {
	dir := t.TempDir()
	f := installFakeTools(t, dir)
	path := candidate(dir, "avifdec.exe")
	f.add(t, path, bannerAVIF)
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	probe := runBinary
	runBinary = func(path, arg string) ([]byte, bool) {
		close(started)
		<-release
		return probe(path, arg)
	}
	p := &plugin{}
	p.state.Store(&runtimeState{cfg: defaultConfig()})
	go func() { defer close(done); p.maybeRescanTools() }()
	select {
	case <-started:
	case <-done:
		t.Fatal("rescan skipped new tool")
	}
	saved := make(chan struct{})
	go func() {
		defer close(saved)
		p.applySettings(monplug.Settings{"quality": float64(71), "avif_speed": "0"})
	}()
	select {
	case <-saved:
	case <-time.After(3 * time.Second):
		t.Error("save blocked behind probe")
	}
	close(release)
	<-done
	<-saved
	if p.config().Quality != 71 || p.config().Tuning.AVIFSpeed != "0" || f.counts[path] != 1 || p.tools().AVIFDec != path {
		t.Fatalf("lost update: %+v", p.state.Load())
	}
}

func TestStartupProbesOnceAndSharesResultsWithWatcher(t *testing.T) {
	dir := t.TempDir()
	f := installFakeTools(t, dir)
	path := candidate(dir, "djxl.exe")
	f.add(t, path, bannerReference)
	// Run cancels the SDK watcher on return. An invalid address prevents
	// registration or contact with any host in this test.
	t.Setenv("MONPLUG_ADDR", "invalid-address")
	p := newPlugin()
	defer p.Run()
	if p.tools().DJXL != path || f.counts[path] != 1 {
		t.Fatalf("startup: %+v, probes %v", p.tools(), f.counts)
	}
	p.applySettings(monplug.Settings{"quality": float64(70)})
	p.maybeRescanTools()
	f.probedOnce(t)
}

func TestExternalJPEGliEncode(t *testing.T) {
	tools := localTools(t)
	if !tools.HasJPEGLI() {
		t.Skip("prepared folder lacks jpegli-redux cjpegli")
	}
	img := jpegliTestImage()
	meta := ReadJPEGMetadata(losslessRoundTripJPEG(t))
	meta.IPTC = []byte("8BIM test")
	for _, tc := range []struct {
		quality           int
		chroma, level, aq string
		sampling, sof     byte
	}{
		{80, "auto", "auto", "", 0x22, 0xc2}, {81, "auto", "auto", "", 0x11, 0xc2}, {100, "auto", "auto", "", 0x11, 0xc2},
		{50, "444", "0", "0", 0x11, 0xc0}, {90, "440", "1", "1", 0x12, 0xc2}, {90, "422", "2", "2", 0x21, 0xc2}, {100, "420", "0", "", 0x22, 0xc0},
	} {
		t.Run(fmt.Sprintf("q%d/%s/p%s/aq%s", tc.quality, tc.chroma, tc.level, tc.aq), func(t *testing.T) {
			cfg := ConfigFromSettings(monplug.Settings{"jpegli_chroma_subsampling": tc.chroma, "jpegli_progressive_level": tc.level})
			c := &Converter{Tools: tools, TempDir: t.TempDir(), JPEGEncoder: JpegEncoderJPEGLI, Tuning: cfg.Tuning, Options: EncoderOptions{JPEGliAQMode: tc.aq}}
			data, warnings, err := c.encodeJPEG(t.Context(), img, tc.quality, meta)
			if err != nil || len(warnings) > 0 {
				t.Fatalf("jpegli: %v %v", err, warnings)
			}
			decoded, err := DecodePixels(FormatJPEG, data)
			if err != nil || decoded.Bounds() != img.Bounds() {
				t.Fatalf("invalid JPEG or dimensions: %v", err)
			}
			back := ReadJPEGMetadata(data)
			for _, pair := range [][2][]byte{{back.EXIF, meta.EXIF}, {back.XMP, meta.XMP}, {back.ICC, meta.ICC}, {back.IPTC, meta.IPTC}} {
				if !bytes.Equal(pair[0], pair[1]) || bytes.Count(data, pair[1]) != 1 {
					t.Fatal("metadata missing, changed or duplicated")
				}
			}
			// Read SOF before the first scan, skipping APP payloads by segment length.
			for pos := 2; pos+4 <= len(data) && data[pos] == 0xff; {
				marker := data[pos+1]
				size := int(binary.BigEndian.Uint16(data[pos+2:]))
				if size < 2 || pos+2+size > len(data) || marker == 0xda {
					break
				}
				if marker == 0xc0 || marker == 0xc1 || marker == 0xc2 {
					if size != 17 || data[pos+9] != 3 || data[pos+10] != 1 || marker != tc.sof || data[pos+11] != tc.sampling {
						t.Fatalf("SOF %x, want marker %x and Y sampling %x", data[pos:pos+2+size], tc.sof, tc.sampling)
					}
					return
				}
				pos += 2 + size
			}
			t.Fatal("missing JPEG frame header")
		})
	}
}
