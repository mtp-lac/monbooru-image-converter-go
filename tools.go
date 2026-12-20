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
)

type toolDefinition struct {
	kind   toolKind
	cands  []string // relative to a base folder, slash separated
	lookup []string // names for PATH lookup
}

var toolDefinitions = []toolDefinition{
	{
		kind:   toolCJXL,
		cands:  []string{"libjxl-d/cjxl.exe", "libjxl/cjxl.exe_bak", "libjxl/cjxl.exe", "cjxl.exe"},
		lookup: []string{"cjxl"},
	},
	{
		kind:   toolJixel,
		cands:  []string{"libjxl/jixel-cli.exe", "libjxl/jixel.exe", "libjxl/cjxl.exe", "libjxl-d/jixel-cli.exe", "libjxl-d/jixel.exe", "libjxl-d/cjxl.exe", "jixel-cli.exe", "jixel.exe", "cjxl.exe"},
		lookup: []string{"jixel-cli", "jixel", "cjxl"},
	},
	{
		kind:   toolDJXL,
		cands:  []string{"libjxl/djxl.exe", "libjxl-d/djxl.exe", "djxl.exe"},
		lookup: []string{"djxl"},
	},
	{
		kind:   toolJXLInfo,
		cands:  []string{"libjxl/jxlinfo.exe", "libjxl-d/jxlinfo.exe", "jxlinfo.exe"},
		lookup: []string{"jxlinfo"},
	},
	{
		kind:   toolAVIFEnc,
		cands:  []string{"libavif/avifenc.exe", "avifenc.exe"},
		lookup: []string{"avifenc"},
	},
	{
		kind:   toolAVIFDec,
		cands:  []string{"libavif/avifdec.exe", "avifdec.exe"},
		lookup: []string{"avifdec"},
	},
}

// DiscoverTools resolves and validates the external encoders/decoders. It never
// returns a path that failed its version probe; missing tools stay empty.
func DiscoverTools(dataDir, toolsDir string) Toolchain {
	var tc Toolchain
	for _, def := range toolDefinitions {
		if path := findInBaseDirs(def, toolBaseDirs(dataDir, toolsDir)); path != "" {
			setTool(&tc, def.kind, path)
			continue
		}
		for _, name := range def.lookup {
			found, err := exec.LookPath(name)
			if err != nil || found == "" {
				continue
			}
			if validates(found, def.kind) {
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
	}
}

func toolBaseDirs(dataDir, toolsDir string) []string {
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
	if dataDir != "" {
		add(filepath.Join(dataDir, "bin"))
	}
	if runtime.GOOS == "windows" {
		add(`C:\Program Files (x86)\XL Converter\_internal\bin\win`)
		add(`C:\Program Files\XL Converter\_internal\bin\win`)
	}
	return dirs
}

func findInBaseDirs(def toolDefinition, bases []string) string {
	for _, base := range bases {
		for _, rel := range def.cands {
			for _, path := range candidatePaths(base, rel) {
				if validates(path, def.kind) {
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

func validates(path string, kind toolKind) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	arg := "-V"
	if kind == toolJXLInfo {
		arg = "-h"
	}
	ctx, cancel := context.WithTimeout(context.Background(), toolProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, arg)
	hideWindow(cmd)
	cmd.WaitDelay = 2 * time.Second
	out, _ := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return false
	}
	return toolOutputMatches(kind, out)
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
