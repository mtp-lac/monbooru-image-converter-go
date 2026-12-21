package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	toolOutputLimit  = 1 << 20 // 1 MiB
	toolErrorTail    = 500
	toolProbeTimeout = 3 * time.Second
)

type toolKind int

const (
	toolCJXL toolKind = iota
	toolJixel
	toolDJXL
	toolJXLInfo
	toolAVIFEnc
	toolAVIFDec
	toolJPEGLI
)

type toolDefinition struct {
	kind   toolKind
	cands  []string // relative to a base folder, slash separated
	lookup []string // names for PATH lookup
}

// toolDefinitions lists each tool with the layouts it may have in a base
// folder (cands) and the names looked up on PATH (lookup). cands are tried in
// order within one base folder, and the base folders in the order of
// toolBaseDirs. Only two layouts are recognised, so the plugin behaves the same
// on every machine: bare names, and the libjxl/, libavif/ and jpegli/ subfolders.
// cjxl.exe is a candidate for both encoders because jixel-cli is also
// distributed under that name; the version probe tells them apart.
var toolDefinitions = []toolDefinition{
	{
		kind:   toolCJXL,
		cands:  []string{"cjxl.exe", "libjxl/cjxl.exe"},
		lookup: []string{"cjxl"},
	},
	{
		kind:   toolJixel,
		cands:  []string{"jixel-cli.exe", "jixel.exe", "libjxl/jixel-cli.exe", "libjxl/jixel.exe", "cjxl.exe", "libjxl/cjxl.exe"},
		lookup: []string{"jixel-cli", "jixel", "cjxl"},
	},
	{
		kind:   toolDJXL,
		cands:  []string{"djxl.exe", "libjxl/djxl.exe"},
		lookup: []string{"djxl"},
	},
	{
		kind:   toolJXLInfo,
		cands:  []string{"jxlinfo.exe", "libjxl/jxlinfo.exe"},
		lookup: []string{"jxlinfo"},
	},
	{
		kind:   toolAVIFEnc,
		cands:  []string{"avifenc.exe", "libavif/avifenc.exe"},
		lookup: []string{"avifenc"},
	},
	{
		kind:   toolAVIFDec,
		cands:  []string{"avifdec.exe", "libavif/avifdec.exe"},
		lookup: []string{"avifdec"},
	},
	{
		kind:   toolJPEGLI,
		cands:  []string{"cjpegli.exe", "jpegli/cjpegli.exe"},
		lookup: []string{"cjpegli"},
	},
}

// DiscoverTools resolves and validates the external encoders/decoders in the
// folders of toolBaseDirs(toolsDir) and on PATH. It never returns a path that
// failed its version probe; missing tools stay empty. Each binary is run at
// most once per call, even when it is a candidate for several tools or reached
// through several names.
func DiscoverTools(toolsDir string) Toolchain {
	var tc Toolchain
	probes := newToolProber()
	bases := toolBaseDirs(toolsDir)
	for _, def := range toolDefinitions {
		if path := findInBaseDirs(def, bases, probes); path != "" {
			setTool(&tc, def.kind, path)
			continue
		}
		for _, name := range def.lookup {
			found := probes.lookPath(name)
			if found == "" {
				continue
			}
			if probes.validates(found, def.kind) {
				setTool(&tc, def.kind, found)
				break
			}
		}
	}
	return tc
}

func setTool(tc *Toolchain, kind toolKind, path string) {
	switch kind {
	case toolCJXL:
		tc.CJXL = path
	case toolJixel:
		tc.Jixel = path
	case toolDJXL:
		tc.DJXL = path
	case toolJXLInfo:
		tc.JXLInfo = path
	case toolAVIFEnc:
		tc.AVIFEnc = path
	case toolAVIFDec:
		tc.AVIFDec = path
	case toolJPEGLI:
		tc.JPEGLI = path
	}
}

// toolBaseDirs lists the folders searched for the tools, in order and without
// duplicates: MONBOORU_CONVERTER_TOOLS, the tools_dir setting, then the
// plugin's own folder and its bin subfolder. PATH is searched after them, by
// binary name. Nothing else is assumed: no other location is scanned and
// nothing is downloaded.
func toolBaseDirs(toolsDir string) []string {
	var dirs []string
	add := func(d string) {
		d = strings.TrimSpace(d)
		if d == "" {
			return
		}
		for _, existing := range dirs {
			if strings.EqualFold(existing, d) {
				return
			}
		}
		dirs = append(dirs, d)
	}
	add(os.Getenv("MONBOORU_CONVERTER_TOOLS"))
	add(toolsDir)
	if folder := pluginFolder(); folder != "" {
		add(folder)
		add(filepath.Join(folder, "bin"))
	}
	return dirs
}

// executableFolder gives the path of the running binary; tests replace it.
var executableFolder = os.Executable

// pluginFolder is the plugin's own folder, the one holding plugin.toml and the
// binary, where users are told to put the encoders: the directory of the
// running executable, or the working directory when that is unknown. Monbooru
// starts a plugin in its folder.
func pluginFolder() string {
	if exe, err := executableFolder(); err == nil && exe != "" {
		if dir := filepath.Dir(exe); dir != "." && dir != "" {
			return dir
		}
	}
	wd, err := os.Getwd()
	if err != nil {
		return ""
	}
	return wd
}

func findInBaseDirs(def toolDefinition, bases []string, probes *toolProber) string {
	for _, base := range bases {
		for _, rel := range def.cands {
			for _, path := range candidatePaths(base, rel) {
				if probes.validates(path, def.kind) {
					return path
				}
			}
		}
	}
	return ""
}

func candidatePaths(base, rel string) []string {
	rel = filepath.FromSlash(rel)
	if runtime.GOOS == "windows" {
		return []string{filepath.Join(base, rel)}
	}
	bare := strings.TrimSuffix(rel, ".exe")
	if bare == rel {
		return []string{filepath.Join(base, rel)}
	}
	return []string{filepath.Join(base, bare), filepath.Join(base, rel)}
}

// toolProbe is the outcome of running one candidate binary with its probe
// argument. ok is false when the file is missing, is not a regular file or did
// not answer in time; out is then meaningless.
type toolProbe struct {
	out []byte
	ok  bool
}

// toolProber caches the probes of one DiscoverTools call, so a binary that is
// a candidate for several tools (cjxl.exe is tried as reference cjxl and as
// jixel-cli, and again as "cjxl" from PATH) is run only once and its output is
// matched against each expectation. It also remembers PATH lookups. A
// toolProber belongs to one discovery and is not shared between goroutines.
type toolProber struct {
	runs  map[string]toolProbe
	paths map[string]string
}

func newToolProber() *toolProber {
	return &toolProber{
		runs:  map[string]toolProbe{},
		paths: map[string]string{},
	}
}

// runBinary runs one candidate binary with its probe argument; tests replace
// it to answer without a real executable.
var runBinary = runProcess

// runProcess runs path with arg and returns its combined output. ok is false
// when it did not answer within toolProbeTimeout; the exit status is not
// consulted, only the output is.
func runProcess(path, arg string) ([]byte, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), toolProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, arg)
	hideWindow(cmd)
	cmd.WaitDelay = 2 * time.Second
	out, _ := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return nil, false
	}
	return out, true
}

// probeArg is the argument each tool answers with its version or usage.
func probeArg(kind toolKind) string {
	if kind == toolJXLInfo || kind == toolJPEGLI {
		return "-h"
	}
	return "-V"
}

// probeTool runs path with arg once it is known to be a file, never a folder.
func probeTool(path, arg string) toolProbe {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return toolProbe{}
	}
	out, ok := runBinary(path, arg)
	return toolProbe{out: out, ok: ok}
}

// lookPath resolves name through PATH, once per call; "" when there is none.
func (pr *toolProber) lookPath(name string) string {
	if found, hit := pr.paths[name]; hit {
		return found
	}
	found, err := exec.LookPath(name)
	if err != nil {
		found = ""
	}
	pr.paths[name] = found
	return found
}

// validates reports whether path is a file that answers its probe argument in
// time and prints what kind is expected to print. A miss is cached as well.
func (pr *toolProber) validates(path string, kind toolKind) bool {
	key := probeArg(kind) + "\x00" + filepath.Clean(path)
	probe, hit := pr.runs[key]
	if !hit {
		probe = probeTool(path, probeArg(kind))
		pr.runs[key] = probe
	}
	return probe.ok && toolOutputMatches(kind, probe.out)
}

func toolOutputMatches(kind toolKind, out []byte) bool {
	text := string(out)
	lower := strings.ToLower(text)
	switch kind {
	case toolCJXL, toolDJXL:
		// Reference builds print "cjxl v0.12.0 ..." / "the JPEG XL Project".
		// jixel-cli prints "jixel-cli 0.5.16" and is accepted only as the
		// jixel encoder.
		return strings.Contains(lower, "jpeg xl") && !strings.Contains(lower, "jixel")
	case toolJixel:
		return strings.Contains(lower, "jixel")
	case toolAVIFEnc, toolAVIFDec:
		return strings.Contains(text, "Version:")
	case toolJXLInfo:
		return strings.Contains(lower, "jxlinfo")
	case toolJPEGLI:
		// jpegli-redux cjpegli prints its help for -h. libjxl also ships an
		// unrelated cjpegli that encodes JPEG XL, so its help is rejected.
		return strings.Contains(lower, "compressed jpeg output file") &&
			strings.Contains(lower, "--chroma_subsampling") &&
			!strings.Contains(lower, "jpeg xl")
	default:
		return false
	}
}

// RunTool runs an external tool and returns its combined stdout/stderr, keeping
// output bounded and never showing a console window on Windows.
func RunTool(ctx context.Context, exe string, args ...string) ([]byte, error) {
	name := filepath.Base(exe)
	cmd := exec.CommandContext(ctx, exe, args...)
	hideWindow(cmd)
	cmd.WaitDelay = 5 * time.Second
	out := &limitedBuffer{}
	cmd.Stdout = out
	cmd.Stderr = out
	err := cmd.Run()
	if err == nil {
		return out.Bytes(), nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, fmt.Errorf("%s: %w", name, ctxErr)
	}
	tail := out.Bytes()
	if len(tail) > toolErrorTail {
		tail = tail[len(tail)-toolErrorTail:]
	}
	if msg := strings.TrimSpace(string(tail)); msg != "" {
		return nil, fmt.Errorf("%s failed: %w: %s", name, err, msg)
	}
	return nil, fmt.Errorf("%s failed: %w", name, err)
}

// limitedBuffer keeps at most toolOutputLimit bytes while accepting all writes.
type limitedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	if room := toolOutputLimit - b.buf.Len(); room > 0 {
		if len(p) > room {
			p = p[:room]
		}
		_, _ = b.buf.Write(p)
	}
	return n, nil
}

func (b *limitedBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.buf.Bytes()...)
}
