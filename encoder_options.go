package main

import (
	"errors"
	"log"
	"os"
	"path/filepath"
	"strconv"

	"github.com/BurntSushi/toml"
)

// EncoderOptions is a startup-only value. Zero counts and an empty AQ mode
// leave the corresponding flags to the encoder. AQ mode "0" is explicit.
type EncoderOptions struct {
	CJXLThreads, JixelThreads, AVIFJobs int
	JPEGliAQMode                        string
}

func loadEncoderOptions() EncoderOptions {
	const name = "encoder-options.toml"
	exe, err := executableFolder()
	if err != nil || !filepath.IsAbs(exe) {
		log.Printf("warning: skipping %s (executable directory unavailable)", name)
		return EncoderOptions{}
	}
	var tables map[string]any
	_, err = toml.DecodeFile(filepath.Join(filepath.Dir(exe), name), &tables)
	if errors.Is(err, os.ErrNotExist) {
		return EncoderOptions{}
	}
	if err == nil {
		if opts, ok := validateEncoderOptions(tables); ok {
			return opts
		}
	}
	// The decoder error may quote the operator's file. Never log its contents.
	log.Printf("warning: ignoring unreadable or invalid %s (all options disabled)", name)
	return EncoderOptions{}
}

// Decode into maps to match TOML names case-sensitively and reject any
// unknown table (including an empty one), key, or non-integer value.
func validateEncoderOptions(tables map[string]any) (EncoderOptions, bool) {
	var opts EncoderOptions
	for name, raw := range tables {
		fields, ok := raw.(map[string]any)
		if !ok {
			return EncoderOptions{}, false
		}
		var count *int
		key := "num_threads"
		switch name {
		case "cjxl":
			count = &opts.CJXLThreads
		case "jixel":
			count = &opts.JixelThreads
		case "avifenc":
			key = "jobs"
			count = &opts.AVIFJobs
		case "cjpegli":
			key = "aq_mode"
		default:
			return EncoderOptions{}, false
		}
		for field, value := range fields {
			n, ok := value.(int64)
			if field != key || !ok {
				return EncoderOptions{}, false
			}
			if count != nil {
				if n < 1 || n > 64 {
					return EncoderOptions{}, false
				}
				*count = int(n)
			} else {
				if n < 0 || n > 2 {
					return EncoderOptions{}, false
				}
				opts.JPEGliAQMode = strconv.Itoa(int(n))
			}
		}
	}
	return opts, true
}
