package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	monplug "github.com/monbooru/registry/sdk/go"
)

type plugin struct {
	*monplug.Plugin
	cfg      atomic.Pointer[Config]
	tc       atomic.Pointer[Toolchain]
	toolsMu  sync.Mutex
	toolsDir string
	toolsSet bool
}

func main() {
	log.SetFlags(0)
	if err := newPlugin().Run(); err != nil {
		log.Fatal(err)
	}
}

func newPlugin() *plugin {
	base := monplug.New()
	p := &plugin{Plugin: base}
	defCfg := Config{DefaultFormat: FormatWebP, Quality: 90, SkipSame: true, JXLEncoder: JXLEncoderAuto}
	defTC := Toolchain{}
	p.cfg.Store(&defCfg)
	p.tc.Store(&defTC)

	base.OnSettings = p.applySettings
	base.Panel("/panel/{gallery}/{image_id}", p.panel)
	base.Status("/status", p.status)
	base.Relay("/convert", p.convertForm)
	for _, target := range []Format{FormatWebP, FormatJPEG, FormatPNG, FormatJXL, FormatAVIF} {
		base.Relay("/convert/"+string(target), p.quickHandler(target))
	}
	return p
}

func (p *plugin) applySettings(s monplug.Settings) {
	cfg := ConfigFromSettings(s)
	p.cfg.Store(&cfg)
	p.refreshTools(cfg.ToolsDir)
}

func (p *plugin) config() Config {
	return *p.cfg.Load()
}

func (p *plugin) tools() Toolchain {
	return *p.tc.Load()
}

func (p *plugin) converter() *Converter {
	return &Converter{P: p.Plugin, Tools: p.tools(), JXLEncoder: p.config().JXLEncoder, TempDir: p.DataDir}
}

func (p *plugin) refreshTools(dir string) {
	p.toolsMu.Lock()
	defer p.toolsMu.Unlock()
	if p.toolsSet && dir == p.toolsDir {
		return
	}
	p.toolsDir = dir
	tc := DiscoverTools(p.DataDir, dir)
	p.tc.Store(&tc)
	p.toolsSet = true
}

func (p *plugin) quickHandler(target Format) func(context.Context, monplug.Click) (monplug.Reply, error) {
	return func(ctx context.Context, click monplug.Click) (monplug.Reply, error) {
		ids := click.Scope.ImageIDs
		if len(ids) == 0 {
			return monplug.Reply{Warn: true, Message: "No images selected."}, nil
		}
		cfg := p.config()
		reqs := make([]ConvertRequest, 0, len(ids))
		for _, id := range ids {
			reqs = append(reqs, ConvertRequest{
				Gallery:         click.Gallery,
				ImageID:         id,
				Target:          target,
				Quality:         cfg.Quality,
				Width:           0,
				Height:          0,
				LockRatio:       true,
				AllowRecipeLoss: cfg.AllowRecipeLoss,
				SkipSame:        cfg.SkipSame,
			})
		}
		label := formatName(target)

		if len(ids) == 1 {
			info, err := p.converter().ImageInfo(ctx, click.Gallery, ids[0])
			if err != nil {
				return monplug.Reply{}, err
			}
			if reply, stop := preflightReply(info, reqs[0]); stop {
				return reply, nil
			}
			if ShouldRunSync(info, reqs[0]) {
				res, err := p.converter().Convert(ctx, reqs[0])
				if err != nil {
					return monplug.Reply{}, err
				}
				return replyForResult(res), nil
			}
		}

		task, err := p.Task(ctx, truncateRunes("convert to "+label, 40), len(ids))
		if err != nil {
			return monplug.Reply{}, err
		}
		p.Go(func(ctx context.Context) { p.runTask(ctx, task, click.Gallery, reqs) })
		if len(ids) == 1 {
			return monplug.Reply{Message: truncateRunes("Converting to "+label+"...", 200)}, nil
		}
		return monplug.Reply{Message: truncateRunes(fmt.Sprintf("Converting %d image(s) to %s...", len(ids), label), 200)}, nil
	}
}

func (p *plugin) convertForm(ctx context.Context, click monplug.Click) (monplug.Reply, error) {
	ids := click.Scope.ImageIDs
	if len(ids) != 1 {
		return monplug.Reply{Warn: true, Message: "Use the Convert box on a single image."}, nil
	}
	req, err := ParseForm(click.Form, p.config())
	if err != nil {
		return monplug.Reply{Warn: true, Message: truncateRunes(err.Error(), 200)}, nil
	}
	req.Gallery = click.Gallery
	req.ImageID = ids[0]

	info, err := p.converter().ImageInfo(ctx, click.Gallery, ids[0])
	if err != nil {
		return monplug.Reply{}, err
	}
	if reply, stop := preflightReply(info, req); stop {
		return reply, nil
	}
	if ShouldRunSync(info, req) {
		res, err := p.converter().Convert(ctx, req)
		if err != nil {
			return monplug.Reply{}, err
		}
		return replyForResult(res), nil
	}

	label := formatName(req.Target)
	task, err := p.Task(ctx, truncateRunes("convert to "+label, 40), 1)
	if err != nil {
		return monplug.Reply{}, err
	}
	p.Go(func(ctx context.Context) { p.runTask(ctx, task, click.Gallery, []ConvertRequest{req}) })
	return monplug.Reply{Message: truncateRunes("Converting to "+label+"...", 200)}, nil
}

func (p *plugin) runTask(ctx context.Context, task *monplug.Task, gallery string, reqs []ConvertRequest) {
	defer task.End()
	if len(reqs) == 0 {
		return
	}
	label := formatName(reqs[0].Target)
	converted, skipped, failed := 0, 0, 0
	cancelled := false
	for i, req := range reqs {
		msg := fmt.Sprintf("%d/%d image #%d → %s", i+1, len(reqs), req.ImageID, label)
		if err := task.Progress(ctx, i, msg); err != nil {
			if errors.Is(err, monplug.ErrCancelled) || ctx.Err() != nil {
				cancelled = true
				break
			}
			log.Printf("convert progress: %v", err)
		}
		res, err := p.converter().Convert(ctx, req)
		if err != nil {
			log.Printf("convert #%d: %v", req.ImageID, err)
			failed++
			continue
		}
		if res.Skipped {
			skipped++
			continue
		}
		converted++
	}

	summary := fmt.Sprintf("converted %d, skipped %d, failed %d to %s", converted, skipped, failed, label)
	if cancelled {
		summary = "cancelled: " + summary
	}
	level := monplug.Info
	if failed != 0 || skipped != 0 || cancelled {
		level = monplug.Warn
	}
	nctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = p.Notice(nctx, level, truncateRunes(summary, 200))
}

func replyForResult(res ConvertResult) monplug.Reply {
	if res.Skipped {
		return monplug.Reply{Warn: true, Message: truncateRunes(res.Reason, 200)}
	}
	label := formatName(res.To)
	msg := fmt.Sprintf("Converted to %s (%d×%d).", label, res.Width, res.Height)
	if len(res.Warnings) > 0 {
		msg += " " + strings.Join(res.Warnings, "; ")
	}
	return monplug.Reply{Message: truncateRunes(msg, 200), Refresh: true}
}

// preflightReply answers a single-image click that would be skipped, before
// any background task starts: a recipe-loss skip and a same-format skip must
// reach the user at once, including for JXL/AVIF targets that always run in
// the background.
func preflightReply(info ImageInfo, req ConvertRequest) (monplug.Reply, bool) {
	spec, ok := LookupFormat(req.Target)
	if !ok {
		return monplug.Reply{}, false
	}
	if allowed, _ := CheckRecipePolicy(info.SourceType, req.Target, req.AllowRecipeLoss); !allowed {
		return monplug.Reply{Warn: true, Message: truncateRunes(PolicySkipMessage(info.SourceType, req.Target), 200)}, true
	}
	if req.SkipSame && req.Width == 0 && req.Height == 0 {
		if src, ok := FormatFromFileType(info.FileType); ok && src == req.Target {
			return monplug.Reply{Warn: true, Message: "Already " + spec.Label + "."}, true
		}
	}
	return monplug.Reply{}, false
}

func formatName(f Format) string {
	if spec, ok := LookupFormat(f); ok && spec.Label != "" {
		return spec.Label
	}
	return strings.ToUpper(string(f))
}
