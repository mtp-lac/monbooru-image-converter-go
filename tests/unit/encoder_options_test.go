package main

import (
	"bytes"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestEncoderOptions(t *testing.T) {
	dir := t.TempDir()
	installFakeTools(t, dir)
	path := filepath.Join(dir, "encoder-options.toml")
	var logs bytes.Buffer
	old := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(old)
	check := func(want EncoderOptions, warn bool) {
		t.Helper()
		logs.Reset()
		if got := loadEncoderOptions(); got != want {
			t.Errorf("options %+v, want %+v", got, want)
		}
		if !warn && logs.Len() != 0 {
			t.Errorf("unexpected log: %q", logs.String())
		}
		if warn && (strings.Count(logs.String(), "\n") != 1 || !strings.Contains(logs.String(), "encoder-options.toml") || strings.Contains(logs.String(), "PRIVATE")) {
			t.Errorf("warning=%v, log=%q", warn, logs.String())
		}
	}
	check(EncoderOptions{}, false)
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("")
	check(EncoderOptions{}, false)
	write("[cjxl]\nnum_threads=1\n[jixel]\nnum_threads=64\n[avifenc]\njobs=2\n[cjpegli]\naq_mode=0")
	check(EncoderOptions{CJXLThreads: 1, JixelThreads: 64, AVIFJobs: 2, JPEGliAQMode: "0"}, false)
	write("cjpegli.aq_mode=2")
	check(EncoderOptions{JPEGliAQMode: "2"}, false)
	for _, bad := range []string{"[PRIVATE", "[PRIVATE]", "cjxl.PRIVATE=2", "cjxl.num_threads=0", "jixel.num_threads=-1", "cjxl.num_threads=65",
		"avifenc.jobs=65", "avifenc.jobs=0", "avifenc.jobs=1.0", "cjpegli.aq_mode=-1", "cjpegli.aq_mode=3", "cjpegli.aq_mode=true",
		"avifenc.jobs='2'", "cjpegli.aq_mode=[1]", "cjxl=7", "[[cjxl]]", "[CJXL]", "avifenc.JOBS=2",
		"avifenc.jobs=1\navifenc.jobs=2", "[jixel]\nnum_threads=2\n[jixel]", "'cjxl.num_threads'=1"} {
		t.Run(bad, func(t *testing.T) {
			valid := "[cjpegli]\naq_mode=1"
			if strings.Contains(bad, "cjpegli") {
				valid = "[cjxl]\nnum_threads=3"
			}
			write("# PRIVATE\n" + bad + "\n" + valid)
			check(EncoderOptions{}, true)
		})
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	check(EncoderOptions{}, true)
	executableFolder = func() (string, error) { return "", errors.New("PRIVATE") }
	check(EncoderOptions{}, true)
}

func TestEncoderOptionsAtStartup(t *testing.T) {
	dir := t.TempDir()
	installFakeTools(t, dir)
	t.Setenv("MONPLUG_ADDR", "invalid-address")
	path := filepath.Join(dir, "encoder-options.toml")
	write := func(s string) {
		if err := os.WriteFile(path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("cjxl.num_threads=1\njixel.num_threads=2\navifenc.jobs=3\ncjpegli.aq_mode=0")
	p := newPlugin()
	defer p.Run()
	write("avifenc.jobs=4")
	p.applySettings(map[string]any{"cjxl_effort": 4.0, "jixel_effort": 6.0, "avif_speed": "0", "jpegli_progressive_level": "0", "avifenc.jobs": 9.0, "encoder_options": "ignored"})
	c, _ := p.converter()
	check := func(got []string, want ...string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	check(c.jxlArgs(JXLEncoderLibJXL, "a", "b", 80, "", "", ""), "a", "b", "-q", "80", "-e", "4", "--num_threads=1", "--container=1", "--compress_boxes=0", "--quiet")
	check(c.jxlArgs(JXLEncoderJixel, "a", "b", 80, "", "", ""), "a", "b", "-q", "80", "-e", "6", "--num_threads=2", "--quiet")
	check(c.jxlLosslessJPEGArgs(JXLEncoderLibJXL, "a", "b"), "a", "b", "-e", "4", "--num_threads=1", "-j", "1", "--container=1", "--compress_boxes=0", "--quiet")
	check(c.jxlLosslessJPEGArgs(JXLEncoderJixel, "a", "b"), "a", "b", "-e", "6", "--num_threads=2", "-j", "1", "--quiet")
	check(c.avifArgs("a", "b", 100, "", "", ""), "--lossless", "-y", "444", "--speed", "0", "--jobs", "3", "a", "b")
	check(c.jpegliArgs("a", "b", 90), "a", "b", "-q", "90", "--yuv", "--quiet", "-p", "0", "--aq_mode", "0")
	restarted := newPlugin()
	defer restarted.Run()
	c, _ = restarted.converter()
	check(c.avifArgs("a", "b", 90, "", "", ""), "-q", "90", "-y", "444", "--jobs", "4", "a", "b")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	clean := newPlugin()
	defer clean.Run()
	clean.applySettings(map[string]any{"avif_speed": "10"})
	c, _ = clean.converter()
	check(c.avifArgs("a", "b", 90, "", "", ""), "-q", "90", "-y", "444", "--speed", "10", "a", "b")
}
