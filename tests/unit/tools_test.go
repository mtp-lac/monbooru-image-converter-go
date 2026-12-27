package main

import (
	"bytes"
	"context"
	"image/color"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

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

// add creates an empty tool file at path that answers with text.
func (f *fakeBinaries) add(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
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
	if got := toolBaseDirs("  "); !reflect.DeepEqual(got, want) {
		t.Fatalf("toolBaseDirs(\"\") = %q, want the plugin folder and its bin: %q", got, want)
	}

	t.Setenv("MONBOORU_CONVERTER_TOOLS", " E ")
	want = []string{"E", "T", pluginDir, bin}
	if got := toolBaseDirs(" T "); !reflect.DeepEqual(got, want) {
		t.Fatalf("toolBaseDirs = %q, want %q (environment, tools_dir, plugin folder, bin)", got, want)
	}

	// A folder named twice is searched once.
	t.Setenv("MONBOORU_CONVERTER_TOOLS", pluginDir)
	want = []string{pluginDir, "T", bin}
	if got := toolBaseDirs("T"); !reflect.DeepEqual(got, want) {
		t.Fatalf("toolBaseDirs = %q, want %q", got, want)
	}
	t.Setenv("MONBOORU_CONVERTER_TOOLS", "")
	if got := toolBaseDirs(pluginDir); !reflect.DeepEqual(got, []string{pluginDir, bin}) {
		t.Fatalf("toolBaseDirs(plugin folder) = %q, want %q", got, []string{pluginDir, bin})
	}

	// No location specific to one machine or one install is scanned.
	for _, dir := range toolBaseDirs("") {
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

		tc := DiscoverTools("")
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

	t.Run("libjxl and libavif subfolders of tools_dir", func(t *testing.T) {
		pluginDir := t.TempDir()
		f := installFakeTools(t, pluginDir)
		dir := t.TempDir()
		f.addToolchain(t, dir, "sub")

		tc := DiscoverTools(dir)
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

		if tc := DiscoverTools(""); !tc.Ready() || tc.JXLInfo == "" || !tc.HasJPEGLI() {
			t.Errorf("DiscoverTools = %+v, want the tools of the bin subfolder", tc)
		}
		f.probedOnce(t)
	})

	// cjxl.exe is in both candidate lists: it is probed for reference cjxl,
	// found to be jixel-cli, and matched again as jixel from the cache.
	t.Run("one probe for jixel-cli named cjxl.exe", func(t *testing.T) {
		pluginDir := t.TempDir()
		f := installFakeTools(t, pluginDir)
		dir := t.TempDir()
		jixelPath := candidate(filepath.Join(dir, "libjxl"), "cjxl.exe")
		f.add(t, jixelPath, bannerJixel)

		tc := DiscoverTools(dir)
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
		pluginDir := t.TempDir()
		f := installFakeTools(t, pluginDir)
		dir := t.TempDir()
		refPath := candidate(dir, "cjxl.exe")
		f.add(t, refPath, bannerReference)

		tc := DiscoverTools(dir)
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

	// MONBOORU_CONVERTER_TOOLS is searched before tools_dir, so each folder
	// can hold what it has.
	t.Run("environment folder before tools_dir", func(t *testing.T) {
		pluginDir := t.TempDir()
		f := installFakeTools(t, pluginDir)
		envDir, dir := t.TempDir(), t.TempDir()
		t.Setenv("MONBOORU_CONVERTER_TOOLS", envDir)
		f.add(t, candidate(envDir, "cjxl.exe"), bannerReference)
		f.add(t, candidate(dir, "cjxl.exe"), bannerReference)
		f.add(t, candidate(dir, "jixel-cli.exe"), bannerJixel)

		tc := DiscoverTools(dir)
		if tc.CJXL != candidate(envDir, "cjxl.exe") {
			t.Errorf("CJXL = %q, want the one of MONBOORU_CONVERTER_TOOLS", tc.CJXL)
		}
		if tc.Jixel != candidate(dir, "jixel-cli.exe") {
			t.Errorf("Jixel = %q, want the one of tools_dir", tc.Jixel)
		}
	})

	t.Run("nothing installed", func(t *testing.T) {
		pluginDir := t.TempDir()
		f := installFakeTools(t, pluginDir)

		if tc := DiscoverTools(t.TempDir()); tc != (Toolchain{}) {
			t.Errorf("DiscoverTools without tools = %+v, want empty", tc)
		}
		if len(f.counts) != 0 {
			t.Errorf("ran %d binaries, want none", len(f.counts))
		}
	})

	// A folder that carries a tool's name is not executed.
	t.Run("folder named like a tool", func(t *testing.T) {
		pluginDir := t.TempDir()
		f := installFakeTools(t, pluginDir)
		dir := t.TempDir()
		if err := os.MkdirAll(candidate(dir, "cjxl.exe"), 0o755); err != nil {
			t.Fatalf("create folder: %v", err)
		}

		if tc := DiscoverTools(dir); tc.CJXL != "" || len(f.counts) != 0 {
			t.Errorf("DiscoverTools = %+v after %d runs, want nothing run", tc, len(f.counts))
		}
	})
}

func TestPluginToolsRescan(t *testing.T) {
	pluginDir := t.TempDir()
	f := installFakeTools(t, pluginDir)
	dir := t.TempDir()
	// A cjxl.exe that prints nothing is run once per scan and never accepted,
	// so it counts the scans.
	refPath := candidate(dir, "cjxl.exe")
	f.add(t, refPath, "")

	cfg := defaultConfig()
	cfg.ToolsDir = dir
	p := &plugin{Plugin: &monplug.Plugin{}}
	p.state.Store(&runtimeState{cfg: cfg, tc: Toolchain{}})

	// tools() is a cache read; it never scans on a request path.
	if tc := p.tools(); tc.CJXL != "" || len(f.counts) != 0 {
		t.Fatalf("tools() = %+v after %d runs, want the cached empty toolchain", tc, len(f.counts))
	}

	// The background rescan scans an incomplete toolchain.
	p.maybeRescanTools()
	scans := f.counts[refPath]
	if scans != 1 {
		t.Fatalf("maybeRescanTools scanned %d times, want 1", scans)
	}
	if tc := p.tools(); tc.CJXL != "" {
		t.Fatalf("tools() = %+v, want the incomplete cached toolchain", tc)
	}

	// Tools are installed: the next background pass finds them.
	f.banners[refPath] = bannerReference
	f.add(t, candidate(dir, "djxl.exe"), bannerReference)
	f.add(t, candidate(dir, "jxlinfo.exe"), bannerJXLInfo)
	f.add(t, candidate(dir, "avifenc.exe"), bannerAVIF)
	f.add(t, candidate(dir, "avifdec.exe"), bannerAVIF)
	p.maybeRescanTools()
	tc := p.tools()
	if !tc.HasJXLFor(JXLEncoderAuto) || !tc.HasAVIF() || tc.CJXL != refPath {
		t.Fatalf("tools() after install = %+v, want the complete toolchain", tc)
	}
	if tc.HasJPEGLI() {
		t.Fatalf("tools() after install = %+v, unexpectedly found cjpegli", tc)
	}
	scans = f.counts[refPath]

	// Auto JPEG encoding does not need cjpegli: the toolchain stays complete,
	// so the background watcher stops probing.
	p.maybeRescanTools()
	if f.counts[refPath] != scans {
		t.Fatalf("complete toolchain scanned %d times, want %d", f.counts[refPath], scans)
	}

	// Forcing jpegli without cjpegli makes the toolchain incomplete, so the
	// watcher probes again.
	p.state.Store(&runtimeState{cfg: Config{ToolsDir: dir, JXLEncoder: JXLEncoderAuto, JpegEncoder: JpegEncoderJPEGLI}, tc: tc})
	p.maybeRescanTools()
	if f.counts[refPath] != scans+1 {
		t.Fatalf("forced jpegli scan count = %d, want %d", f.counts[refPath], scans+1)
	}
	scans = f.counts[refPath]

	// Installing cjpegli completes the forced-jpegli toolchain.
	cjpegliPath := candidate(dir, "cjpegli.exe")
	f.add(t, cjpegliPath, bannerJPEGLI)
	p.maybeRescanTools()
	tc = p.tools()
	if !tc.HasJPEGLI() || tc.JPEGLI != cjpegliPath {
		t.Fatalf("tools() after installing cjpegli = %+v, want JPEGLI %q", tc, cjpegliPath)
	}
	if scans := f.counts[cjpegliPath]; scans != 1 {
		t.Fatalf("cjpegli was probed %d times, want once", scans)
	}
	scans = f.counts[refPath]
	p.maybeRescanTools()
	if f.counts[refPath] != scans {
		t.Fatalf("complete forced-jpegli toolchain scanned %d times, want %d", f.counts[refPath], scans)
	}

	// A settings save scans synchronously and stores config and tools together.
	p.applySettings(monplug.Settings{"tools_dir": dir})
	if f.counts[refPath] != scans+1 {
		t.Fatalf("applySettings scanned %d times, want %d", f.counts[refPath], scans+1)
	}
	if p.config().ToolsDir != dir || !p.tools().HasJXLFor(JXLEncoderAuto) {
		t.Fatalf("applySettings left config %+v and tools %+v", p.config(), p.tools())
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

// localTools returns the JPEG XL toolchain of the folder that
// MONBOORU_CONVERTER_TOOLS points to, or skips the test. External-tool tests
// only run against such a prepared folder, never against whatever a machine
// happens to have installed.
func localTools(t *testing.T) Toolchain {
	t.Helper()
	if strings.TrimSpace(os.Getenv("MONBOORU_CONVERTER_TOOLS")) == "" {
		t.Skip("MONBOORU_CONVERTER_TOOLS does not point to a tools folder")
	}
	tools := DiscoverTools("")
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
		out, err := RunTool(context.Background(), c.path, c.arg)
		if err != nil && len(out) == 0 {
			t.Errorf("%s at %s did not answer %s: %v", c.name, c.path, c.arg, err)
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
	} else if path, kind := tools.JXLEncoderPath(JXLEncoderAuto); path != tools.Jixel || kind != JXLEncoderJixel {
		t.Errorf("auto encoder = %q (%s), want jixel-cli %q", path, kind, tools.Jixel)
	}
	if !tools.HasJXLFor(JXLEncoderAuto) {
		t.Errorf("prepared toolchain %+v cannot convert JPEG XL", tools)
	}
}

func TestDiscoverToolsJPEGLI(t *testing.T) {
	t.Run("bare cjpegli", func(t *testing.T) {
		pluginDir := t.TempDir()
		f := installFakeTools(t, pluginDir)
		path := candidate(pluginDir, "cjpegli.exe")
		f.add(t, path, bannerJPEGLI)

		tc := DiscoverTools("")
		if tc.JPEGLI != path || !tc.HasJPEGLI() {
			t.Fatalf("JPEGLI = %q, want %q", tc.JPEGLI, path)
		}
		f.probedOnce(t)
	})

	t.Run("jpegli subfolder of tools_dir", func(t *testing.T) {
		pluginDir := t.TempDir()
		f := installFakeTools(t, pluginDir)
		dir := t.TempDir()
		path := candidate(filepath.Join(dir, "jpegli"), "cjpegli.exe")
		f.add(t, path, bannerJPEGLI)

		tc := DiscoverTools(dir)
		if tc.JPEGLI != path {
			t.Fatalf("JPEGLI = %q, want %q", tc.JPEGLI, path)
		}
		f.probedOnce(t)
	})

	t.Run("libjxl cjpegli is rejected", func(t *testing.T) {
		pluginDir := t.TempDir()
		f := installFakeTools(t, pluginDir)
		dir := t.TempDir()
		f.add(t, candidate(dir, "cjpegli.exe"), bannerLibJXLCJPEGLI)

		if tc := DiscoverTools(dir); tc.JPEGLI != "" {
			t.Fatalf("JPEGLI = %q, want empty: libjxl cjpegli encodes JPEG XL, not JPEG", tc.JPEGLI)
		}
	})

	t.Run("rejected libjxl cjpegli falls through to jpegli subfolder", func(t *testing.T) {
		pluginDir := t.TempDir()
		f := installFakeTools(t, pluginDir)
		dir := t.TempDir()
		f.add(t, candidate(dir, "cjpegli.exe"), bannerLibJXLCJPEGLI)
		want := candidate(filepath.Join(dir, "jpegli"), "cjpegli.exe")
		f.add(t, want, bannerJPEGLI)

		if tc := DiscoverTools(dir); tc.JPEGLI != want {
			t.Fatalf("JPEGLI = %q, want %q", tc.JPEGLI, want)
		}
	})

	t.Run("bare cjpegli preferred when both match", func(t *testing.T) {
		pluginDir := t.TempDir()
		f := installFakeTools(t, pluginDir)
		dir := t.TempDir()
		f.add(t, candidate(dir, "cjpegli.exe"), bannerJPEGLI)
		sub := candidate(filepath.Join(dir, "jpegli"), "cjpegli.exe")
		f.add(t, sub, bannerJPEGLI)

		// Candidates are tried in order: the bare cjpegli.exe wins.
		if tc := DiscoverTools(dir); tc.JPEGLI != candidate(dir, "cjpegli.exe") {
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
	cases := []struct {
		name string
		got  []string
		want []string
	}{
		{
			"reference cjxl with metadata",
			jxlArgs(JXLEncoderLibJXL, "in.png", "out.jxl", 90, "exif.bin", "xmp.bin", "icc.bin"),
			[]string{"in.png", "out.jxl", "-q", "90", "-e", "7", "--container=1", "--compress_boxes=0", "--quiet", "-x", "exif=exif.bin", "-x", "xmp=xmp.bin", "-x", "icc_pathname=icc.bin"},
		},
		{
			"reference cjxl without metadata",
			jxlArgs(JXLEncoderLibJXL, "in.png", "out.jxl", 100, "", "", ""),
			[]string{"in.png", "out.jxl", "-q", "100", "-e", "7", "--container=1", "--compress_boxes=0", "--quiet"},
		},
		{
			"jixel-cli with metadata",
			jxlArgs(JXLEncoderJixel, "in.png", "out.jxl", 90, "exif.bin", "xmp.bin", "icc.bin"),
			[]string{"in.png", "out.jxl", "-q", "90", "-e", "7", "--quiet", "--exif", "exif.bin", "--xmp", "xmp.bin", "--icc-profile", "icc.bin"},
		},
		{
			"jixel-cli without metadata",
			jxlArgs(JXLEncoderJixel, "in.png", "out.jxl", 90, "", "", ""),
			[]string{"in.png", "out.jxl", "-q", "90", "-e", "7", "--quiet"},
		},
		{
			"reference cjxl lossless JPEG",
			jxlLosslessJPEGArgs(JXLEncoderLibJXL, "in.jpg", "out.jxl"),
			[]string{"in.jpg", "out.jxl", "-e", "7", "-j", "1", "--container=1", "--compress_boxes=0", "--quiet"},
		},
		{
			"jixel-cli lossless JPEG",
			jxlLosslessJPEGArgs(JXLEncoderJixel, "in.jpg", "out.jxl"),
			[]string{"in.jpg", "out.jxl", "-e", "7", "-j", "1", "--quiet"},
		},
		{
			"avifenc lossy with metadata",
			avifArgs("in.png", "out.avif", 90, "exif.bin", "xmp.bin", "icc.bin"),
			[]string{"-q", "90", "-y", "444", "--exif", "exif.bin", "--xmp", "xmp.bin", "--icc", "icc.bin", "in.png", "out.avif"},
		},
		{
			"avifenc lossless without metadata",
			avifArgs("in.png", "out.avif", 100, "", "", ""),
			[]string{"--lossless", "-y", "444", "in.png", "out.avif"},
		},
		{
			"reference cjxl with extra arguments",
			jxlArgs(JXLEncoderLibJXL, "in.png", "out.jxl", 90, "", "", "", "--effort", "9", "--progressive"),
			[]string{"in.png", "out.jxl", "-q", "90", "-e", "7", "--container=1", "--compress_boxes=0", "--quiet", "--effort", "9", "--progressive"},
		},
		{
			"jixel-cli with extra arguments",
			jxlArgs(JXLEncoderJixel, "in.png", "out.jxl", 90, "", "", "", "--effort", "9"),
			[]string{"in.png", "out.jxl", "-q", "90", "--quiet", "--effort", "9"},
		},
		{
			"jixel-cli extra short effort overrides default",
			jxlArgs(JXLEncoderJixel, "in.png", "out.jxl", 90, "", "", "", "-e", "8"),
			[]string{"in.png", "out.jxl", "-q", "90", "--quiet", "-e", "8"},
		},
		{
			"jixel-cli extra equals effort overrides default",
			jxlArgs(JXLEncoderJixel, "in.png", "out.jxl", 90, "", "", "", "--effort=8"),
			[]string{"in.png", "out.jxl", "-q", "90", "--quiet", "--effort=8"},
		},
		{
			"jixel-cli extra attached effort overrides default",
			jxlArgs(JXLEncoderJixel, "in.png", "out.jxl", 90, "", "", "", "-e8"),
			[]string{"in.png", "out.jxl", "-q", "90", "--quiet", "-e8"},
		},
		{
			"jixel-cli extra quality overrides default",
			jxlArgs(JXLEncoderJixel, "in.png", "out.jxl", 90, "", "", "", "--quality", "80"),
			[]string{"in.png", "out.jxl", "-e", "7", "--quiet", "--quality", "80"},
		},
		{
			"jixel-cli extra quiet overrides default",
			jxlArgs(JXLEncoderJixel, "in.png", "out.jxl", 90, "", "", "", "--quiet"),
			[]string{"in.png", "out.jxl", "-q", "90", "-e", "7", "--quiet"},
		},
		{
			"jixel-cli extra exif overrides embedded exif",
			jxlArgs(JXLEncoderJixel, "in.png", "out.jxl", 90, "exif.bin", "", "", "--exif", "custom.bin"),
			[]string{"in.png", "out.jxl", "-q", "90", "-e", "7", "--quiet", "--exif", "custom.bin"},
		},
		{
			"reference cjxl lossless JPEG with extra arguments",
			jxlLosslessJPEGArgs(JXLEncoderLibJXL, "in.jpg", "out.jxl", "--effort", "9"),
			[]string{"in.jpg", "out.jxl", "-e", "7", "-j", "1", "--container=1", "--compress_boxes=0", "--quiet", "--effort", "9"},
		},
		{
			"jixel-cli lossless JPEG with extra arguments",
			jxlLosslessJPEGArgs(JXLEncoderJixel, "in.jpg", "out.jxl", "--effort", "9"),
			[]string{"in.jpg", "out.jxl", "-j", "1", "--quiet", "--effort", "9"},
		},
		{
			"jixel-cli lossless JPEG extra lossless_jpeg overrides default",
			jxlLosslessJPEGArgs(JXLEncoderJixel, "in.jpg", "out.jxl", "-j", "0"),
			[]string{"in.jpg", "out.jxl", "-e", "7", "--quiet", "-j", "0"},
		},
		{
			"jixel-cli lossless JPEG extra quiet overrides default",
			jxlLosslessJPEGArgs(JXLEncoderJixel, "in.jpg", "out.jxl", "--quiet"),
			[]string{"in.jpg", "out.jxl", "-e", "7", "-j", "1", "--quiet"},
		},
		{
			"avifenc with extra arguments before paths",
			avifArgs("in.png", "out.avif", 90, "", "", "", "--speed", "10"),
			[]string{"-q", "90", "-y", "444", "--speed", "10", "in.png", "out.avif"},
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

// TestExternalExtraArgsAreForwarded proves each encoder's configured extra
// arguments reach that encoder by comparing a normal encode with one given an
// unknown flag. It needs MONBOORU_CONVERTER_TOOLS to point at the prepared
// tools folder.
func TestExternalExtraArgsAreForwarded(t *testing.T) {
	tools := localTools(t)
	ctx := context.Background()
	img := metaTestImage()
	badArgs := "--monbooru-not-a-real-flag"

	check := func(name string, setBadArgs func(*Converter), encode func(*Converter) error) {
		t.Run(name, func(t *testing.T) {
			ok := &Converter{Tools: tools, TempDir: t.TempDir()}
			if err := encode(ok); err != nil {
				t.Fatalf("encode without extra args: %v", err)
			}
			bad := &Converter{Tools: tools, TempDir: t.TempDir()}
			setBadArgs(bad)
			if err := encode(bad); err == nil {
				t.Fatalf("encode with unknown extra argument %q succeeded", badArgs)
			}
		})
	}

	if tools.CJXL != "" {
		check("cjxl",
			func(c *Converter) { c.CJXLArgs = badArgs },
			func(c *Converter) error {
				c.JXLEncoder = JXLEncoderLibJXL
				_, err := c.encodeExternal(ctx, FormatJXL, img, 90, &Metadata{})
				return err
			})
	}
	if tools.Jixel != "" {
		check("jixel-cli",
			func(c *Converter) { c.JixelArgs = badArgs },
			func(c *Converter) error {
				c.JXLEncoder = JXLEncoderJixel
				_, err := c.encodeExternal(ctx, FormatJXL, img, 90, &Metadata{})
				return err
			})
	}
	if tools.AVIFEnc != "" {
		check("avifenc",
			func(c *Converter) { c.AVIFEncArgs = badArgs },
			func(c *Converter) error {
				_, err := c.encodeExternal(ctx, FormatAVIF, img, 90, &Metadata{})
				return err
			})
	}
	if tools.JPEGLI != "" {
		check("cjpegli",
			func(c *Converter) { c.JPEGLIArgs = badArgs },
			func(c *Converter) error {
				_, err := c.encodeJPEGli(ctx, img, 90)
				return err
			})
	}
}

// TestExternalJixelExtraEffortReplacesDefault drives the real jixel-cli through
// both encoder argument builders with the extra-argument form suggested by the
// plugin hint. jixel-cli rejects a second -e/--effort, so the plugin's default
// effort must be omitted when the user supplies one. It needs
// MONBOORU_CONVERTER_TOOLS to point at a prepared tools folder.
func TestExternalJixelExtraEffortReplacesDefault(t *testing.T) {
	tools := localTools(t)
	if tools.Jixel == "" {
		t.Skip("the folder of MONBOORU_CONVERTER_TOOLS has no jixel-cli")
	}
	ctx := context.Background()
	img := metaTestImage()

	for _, extra := range []string{"--effort 9", "-e 9", "--effort=9"} {
		t.Run("normal "+extra, func(t *testing.T) {
			c := &Converter{
				Tools:      tools,
				TempDir:    t.TempDir(),
				JXLEncoder: JXLEncoderJixel,
				JixelArgs:  extra,
			}
			out, err := c.encodeExternal(ctx, FormatJXL, img, 90, &Metadata{})
			if err != nil {
				t.Fatalf("encodeExternal with jixel_extra_args %q: %v", extra, err)
			}
			if got, ok := DetectFormat(out); !ok || got != FormatJXL {
				t.Fatalf("DetectFormat = %q, %v, want jxl", got, ok)
			}
		})
	}

	t.Run("lossless JPEG", func(t *testing.T) {
		rawJPEG, err := EncodePixels(FormatJPEG, img, 85)
		if err != nil {
			t.Fatalf("EncodePixels JPEG: %v", err)
		}
		c := &Converter{
			Tools:      tools,
			TempDir:    t.TempDir(),
			JXLEncoder: JXLEncoderJixel,
			JixelArgs:  "--effort 9",
		}
		jxl, err := c.transcodeJPEGToJXL(ctx, rawJPEG)
		if err != nil {
			t.Fatalf("transcodeJPEGToJXL with jixel_extra_args: %v", err)
		}
		if !jxlHasJPEGReconstruction(jxl) {
			t.Fatal("transcoded JXL has no JPEG reconstruction data")
		}
	})
}

// TestExternalLosslessJPEGTranscode exercises the lossless JPEG <-> JXL
// transcode and reconstruction with every JPEG XL encoder of the prepared tools
// folder. It needs MONBOORU_CONVERTER_TOOLS to point at that folder.
func TestExternalLosslessJPEGTranscode(t *testing.T) {
	tools := localTools(t)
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
		t.Run(enc.Label(), func(t *testing.T) {
			c := &Converter{Tools: tools, JXLEncoder: enc, TempDir: t.TempDir()}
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
	tools := localTools(t)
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
		t.Run(enc.Label(), func(t *testing.T) {
			c := &Converter{Tools: tools, JXLEncoder: enc, TempDir: t.TempDir()}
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
