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
	toolInstallHint  = ". Put it in the plugin folder, add it to PATH, or set MONBOORU_CONVERTER_TOOLS (standalone)."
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

// DiscoverTools performs a single scan without retaining probe results.
func DiscoverTools() Toolchain { return newToolProber().discover() }

// Only carry forward files seen this scan. A removed tool must be probed
// when reinstalled, even if the size and modification time are identical.
func (p *toolProber) discover() Toolchain {
	var tc Toolchain
	probes := &toolScan{
		previous: p.runs,
		runs:     make(map[probeKey]toolProbe),
		paths:    make(map[string]string),
	}
	bases := toolBaseDirs()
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
	p.runs = probes.runs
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

// toolBaseDirs returns the environment override, the plugin folder and its
// bin subfolder in order, without duplicates. PATH is searched separately.
func toolBaseDirs() []string {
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

func findInBaseDirs(def toolDefinition, bases []string, probes *toolScan) string {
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

type probeKey struct{ path, arg string }

type toolProbe struct {
	size    int64
	modTime time.Time
	out     []byte
	ok      bool
}

// The watcher serializes scans. Only completed probe results are reusable.
type toolProber struct{ runs map[probeKey]toolProbe }

func newToolProber() *toolProber { return &toolProber{} }

type toolScan struct {
	previous, runs map[probeKey]toolProbe
	paths          map[string]string
}

// runBinary runs one candidate binary with its probe argument; tests replace
// it to answer without a real executable.
var runBinary = runProcess

// Build a non-nil environment even if the parent has no allowed variables.
func toolEnvFrom(environ []string) []string {
	env := []string{}
	for _, entry := range environ {
		name, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if runtime.GOOS == "windows" {
			name = strings.ToUpper(name)
			if name == "SYSTEMROOT" || name == "COMSPEC" {
				env = append(env, entry)
				continue
			}
		}
		switch name {
		case "PATH", "HOME", "USERPROFILE", "TMP", "TEMP", "TMPDIR", "LANG":
			env = append(env, entry)
		default:
			if strings.HasPrefix(name, "LC_") {
				env = append(env, entry)
			}
		}
	}
	return env
}

func toolEnv() []string { return toolEnvFrom(os.Environ()) }

func newToolCommand(ctx context.Context, waitDelay time.Duration, exe string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Env = toolEnv()
	hideWindow(cmd)
	cmd.WaitDelay = waitDelay
	return cmd
}

// Completed probes can print useful help even with a nonzero exit status.
// Launch failures and timeouts are transient and can be retried next scan.
func runProcess(path, arg string) ([]byte, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), toolProbeTimeout)
	defer cancel()
	cmd := newToolCommand(ctx, 2*time.Second, path, arg)
	out := &limitedBuffer{}
	cmd.Stdout, cmd.Stderr = out, out
	err := cmd.Run()
	_, exitError := err.(*exec.ExitError)
	if ctx.Err() != nil || (err != nil && !exitError) {
		return nil, false
	}
	return out.Bytes(), true
}

// probeArg is the argument each tool answers with its version or usage.
func probeArg(kind toolKind) string {
	if kind == toolJXLInfo || kind == toolJPEGLI {
		return "-h"
	}
	return "-V"
}

// lookPath resolves name through PATH, once per call; "" when there is none.
func (pr *toolScan) lookPath(name string) string {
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

// A candidate can serve multiple roles. Run it at most once per scan, even
// after a transient failure. Reuse completed probes regardless of banner match.
func (pr *toolScan) validates(path string, kind toolKind) bool {
	key := probeKey{filepath.Clean(path), probeArg(kind)}
	probe, hit := pr.runs[key]
	if !hit {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			return false
		}
		probe = pr.previous[key]
		if !probe.ok || probe.size != info.Size() || !probe.modTime.Equal(info.ModTime()) {
			out, ok := runBinary(path, key.arg)
			probe = toolProbe{size: info.Size(), modTime: info.ModTime(), out: out, ok: ok}
		}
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
	cmd := newToolCommand(ctx, 5*time.Second, exe, args...)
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
