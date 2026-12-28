package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"runtime"
	"slices"
	"testing"
)

const envChildArg = "-test.run=^TestToolChildEnvironment$"

func TestToolChildEnvironment(t *testing.T) {
	keys := []string{"MONBOORU_TOKEN", "MONBOORU_URL", "MONPLUG_ADDR", "MONWORKER_TOKEN", "SECRET", "MONBOORU_CONVERTER_TOOLS"}
	if len(os.Args) == 2 && os.Args[1] == envChildArg {
		for _, key := range keys {
			if _, ok := os.LookupEnv(key); ok {
				fmt.Println("unexpected", key)
			}
		}
		required := []string{"PATH", "LC_TEST"}
		if runtime.GOOS == "windows" {
			required = append(required, "SystemRoot", "ComSpec")
		}
		for _, key := range required {
			if os.Getenv(key) == "" {
				fmt.Println("missing", key)
			}
		}
		fmt.Print("done")
		os.Exit(0)
	}
	for _, key := range keys {
		t.Setenv(key, "synthetic")
	}
	t.Setenv("LC_TEST", "yes")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if out, ok := runProcess(exe, envChildArg); !ok || string(out) != "done" {
		t.Errorf("probe: %q, ok=%v", out, ok)
	}
	if out, err := RunTool(context.Background(), exe, envChildArg); err != nil || string(out) != "done" {
		t.Errorf("conversion: %q, err=%v", out, err)
	}
}

func TestToolOutputLimits(t *testing.T) {
	const arg = "-test.run=^TestToolOutputLimits$"
	if len(os.Args) == 2 && os.Args[1] == arg {
		fmt.Fprint(os.Stderr, bannerJXLInfo)
		os.Stdout.Write(bytes.Repeat([]byte{'x'}, toolOutputLimit+1))
		os.Exit(2)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out, ok := runProcess(exe, arg)
	if !ok || len(out) != toolOutputLimit || !toolOutputMatches(toolJXLInfo, out) {
		t.Errorf("probe: %d bytes, ok=%v", len(out), ok)
	}
	if _, ok := runProcess(exe+".missing", arg); ok {
		t.Error("launch failure counted as a completed probe")
	}
}

func TestToolEnvAllowlist(t *testing.T) {
	want := []string{"PATH=bin", "HOME=h", "USERPROFILE=p", "TMP=t", "TEMP=t", "TMPDIR=t", "LANG=C", "LC_ALL=C"}
	windows := []string{"Path=b", "sYstemRoot=w", "ComSpec=c", "lc_messages=C"}
	input := append(slices.Clone(want), windows...)
	input = append(input, "SECRET=no", "MONPLUG_ADDR=no", "LANGUAGE=no", "PATH_EXTRA=no", "HOME")
	if runtime.GOOS == "windows" {
		want = append(want, windows...)
	}
	if got := toolEnvFrom(input); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if toolEnvFrom(nil) == nil {
		t.Error("nil Env would inherit parent environment")
	}
}

func TestConversionOutputLimit(t *testing.T) {
	const arg = "-test.run=^TestConversionOutputLimit$"
	if len(os.Args) == 2 && os.Args[1] == arg {
		os.Stdout.Write(bytes.Repeat([]byte{'x'}, toolOutputLimit))
		fmt.Fprint(os.Stderr, "overflow")
		os.Exit(0)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out, err := RunTool(context.Background(), exe, arg)
	if err != nil || len(out) != toolOutputLimit {
		t.Fatalf("conversion: %d bytes, err=%v", len(out), err)
	}
}
