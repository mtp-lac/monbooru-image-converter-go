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

const (
	// toolsRescanInterval is how long the plugin waits before looking for
	// tools again when the toolchain is incomplete.
	toolsRescanInterval = 30 * time.Second
	// conversionTimeout bounds the conversion of one image in a task.
	conversionTimeout = 15 * time.Minute
	// progressInterval is how often a running conversion asks its task whether
	// it was cancelled.
	progressInterval = 500 * time.Millisecond
)

// errConversionTimeout marks a conversion that ran past conversionTimeout.
var errConversionTimeout = fmt.Errorf("timed out after %dm", int(conversionTimeout/time.Minute))

// runtimeState is replaced atomically as a whole, so a reader never sees a
// config from one settings save with a toolchain scanned for another.
type runtimeState struct {
	cfg Config
	tc  Toolchain
}

type plugin struct {
	*monplug.Plugin
	state   atomic.Pointer[runtimeState]
	toolsMu sync.Mutex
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
	init := runtimeState{cfg: defaultConfig()}
	p.state.Store(&init)

	base.OnSettings = p.applySettings
	base.Panel("/panel/{gallery}/{image_id}", p.panel)
	base.Status("/status", p.status)
	base.Relay("/convert", p.convertForm)
	for _, target := range []Format{FormatWebP, FormatJPEG, FormatPNG, FormatJXL, FormatAVIF} {
		base.Relay("/convert/"+string(target), p.quickHandler(target))
	}
	base.Go(p.watchTools)
	return p
}

// applySettings stores the new config together with a toolchain scanned for
// its tools_dir. Concurrent saves are serialised, so the last save leaves a
// matching config and toolchain.
func (p *plugin) applySettings(s monplug.Settings) {
	cfg := ConfigFromSettings(s)
	p.toolsMu.Lock()
	defer p.toolsMu.Unlock()
	tc := DiscoverTools(cfg.ToolsDir)
	p.state.Store(&runtimeState{cfg: cfg, tc: tc})
}

func (p *plugin) config() Config {
	if st := p.state.Load(); st != nil {
		return st.cfg
	}
	return defaultConfig()
}

// tools returns the cached toolchain. It never scans on a request path: a
// settings save scans synchronously, and watchTools rescans an incomplete
// toolchain in the background every toolsRescanInterval.
func (p *plugin) tools() Toolchain {
	if st := p.state.Load(); st != nil {
		return st.tc
	}
	return Toolchain{}
}

// toolsIncomplete reports whether tc lacks a tool the plugin needs: a JPEG XL
// encoder of the selected kind with djxl and jxlinfo, and both AVIF tools.
// cjpegli is optional under auto (Go encodes when it is absent) and go; only an
// explicitly forced jpegli encoder that is missing makes it incomplete.
func toolsIncomplete(tc Toolchain, enc JXLEncoder, jpegEnc JpegEncoder) bool {
	if !tc.HasJXLFor(enc) || !tc.HasAVIF() {
		return true
	}
	return jpegEnc == JpegEncoderJPEGLI && !tc.HasJPEGLI()
}

func (p *plugin) converter() *Converter {
	cfg := defaultConfig()
	var tc Toolchain
	if st := p.state.Load(); st != nil {
		cfg, tc = st.cfg, st.tc
	}
	return &Converter{
		P:                   p.Plugin,
		Tools:               tc,
		JXLEncoder:          cfg.JXLEncoder,
		JPEGEncoder:         cfg.JpegEncoder,
		MaxMegapixels:       cfg.MaxMegapixels,
		TempDir:             p.DataDir,
		DisableLosslessJPEG: !cfg.LosslessJPEG,
	}
}

// watchTools rescans an incomplete toolchain every toolsRescanInterval, so
// encoders added to the plugin folder while it runs are picked up without a
// restart. A complete toolchain costs no probes.
func (p *plugin) watchTools(ctx context.Context) {
	ticker := time.NewTicker(toolsRescanInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.maybeRescanTools()
		}
	}
}

// maybeRescanTools scans again when the cached toolchain is incomplete. The
// caller is the background watcher; tests call it directly.
func (p *plugin) maybeRescanTools() {
	st := p.state.Load()
	if st == nil || !toolsIncomplete(st.tc, st.cfg.JXLEncoder, st.cfg.JpegEncoder) {
		return
	}
	p.toolsMu.Lock()
	defer p.toolsMu.Unlock()
	st = p.state.Load()
	if st == nil || !toolsIncomplete(st.tc, st.cfg.JXLEncoder, st.cfg.JpegEncoder) {
		return
	}
	tc := DiscoverTools(st.cfg.ToolsDir)
	p.state.Store(&runtimeState{cfg: st.cfg, tc: tc})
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
			reqs[0].Info = &info
			if reply, stop := preflightReply(info, reqs[0], cfg.MaxMegapixels); stop {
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
	cfg := p.config()
	req, err := ParseForm(click.Form, cfg)
	if err != nil {
		return monplug.Reply{Warn: true, Message: truncateRunes(err.Error(), 200)}, nil
	}
	req.Gallery = click.Gallery
	req.ImageID = ids[0]

	info, err := p.converter().ImageInfo(ctx, click.Gallery, ids[0])
	if err != nil {
		return monplug.Reply{}, err
	}
	req.Info = &info
	if reply, stop := preflightReply(info, req, cfg.MaxMegapixels); stop {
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
	firstErr, firstSkip, firstWarning := "", "", ""
	for i, req := range reqs {
		msg := fmt.Sprintf("%d/%d image #%d → %s", i+1, len(reqs), req.ImageID, label)
		if err := task.Progress(ctx, i, msg); err != nil {
			if errors.Is(err, monplug.ErrCancelled) || ctx.Err() != nil {
				cancelled = true
				break
			}
			log.Printf("convert progress: %v", err)
		}

		res, err, stopped := p.convertTracked(ctx, task, i, msg, req)
		if stopped {
			cancelled = true
			break
		}
		if err != nil {
			log.Printf("convert #%d: %v", req.ImageID, err)
			failed++
			if firstErr == "" {
				firstErr = fmt.Sprintf("#%d: %v", req.ImageID, err)
			}
			continue
		}
		if res.Skipped {
			skipped++
			if firstSkip == "" && res.Reason != "" {
				firstSkip = fmt.Sprintf("#%d: %s", req.ImageID, res.Reason)
			}
			continue
		}
		converted++
		if firstWarning == "" && len(res.Warnings) > 0 {
			firstWarning = fmt.Sprintf("#%d: %s", req.ImageID, res.Warnings[0])
		}
	}

	summary := taskSummary(converted, skipped, failed, label, cancelled, firstErr, firstSkip, firstWarning)
	level := monplug.Info
	if failed != 0 || skipped != 0 || cancelled {
		level = monplug.Warn
	}
	nctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = p.Notice(nctx, level, summary)
}

// convertTracked converts one image of a task while watching the task for a
// cancellation. Convert only hears of one through its context, and a long
// encode would otherwise run to the end: a goroutine polls the task every
// progressInterval and cancels the conversion when the user did. stopped
// reports that the task was cancelled or ended, in which case err is not a
// failure to count.
func (p *plugin) convertTracked(ctx context.Context, task *monplug.Task, index int, msg string, req ConvertRequest) (res ConvertResult, err error, stopped bool) {
	imgCtx, cancel := context.WithTimeout(ctx, conversionTimeout)
	defer cancel()

	var aborted atomic.Bool
	pollCtx, endPoll := context.WithCancel(ctx)
	pollDone := make(chan struct{})
	go func() {
		defer close(pollDone)
		ticker := time.NewTicker(progressInterval)
		defer ticker.Stop()
		logged := false
		for {
			select {
			case <-pollCtx.Done():
				return
			case <-ticker.C:
			}
			if err := task.Progress(pollCtx, index, msg); err != nil {
				if errors.Is(err, monplug.ErrCancelled) || ctx.Err() != nil {
					aborted.Store(true)
					cancel()
					return
				}
				// A monbooru that does not answer just now is no reason to
				// stop watching; say it once and keep polling.
				if !logged {
					log.Printf("convert progress: %v", err)
					logged = true
				}
			}
		}
	}()

	res, err = p.converter().Convert(imgCtx, req)

	// Task.Progress is not documented as safe for concurrent use: the poller
	// is gone before the caller makes its next Progress call.
	endPoll()
	<-pollDone

	if aborted.Load() || ctx.Err() != nil {
		return res, err, true
	}
	if err != nil && errors.Is(imgCtx.Err(), context.DeadlineExceeded) {
		return res, fmt.Errorf("%w: %v", errConversionTimeout, err), false
	}
	return res, err, false
}

// taskSummary is the completion notice of a background conversion: the counts,
// then the first failure, else the first skip reason, else the first warning,
// so the user sees why the counts are what they are. A cancelled task says so.
func taskSummary(converted, skipped, failed int, label string, cancelled bool, firstErr, firstSkip, firstWarning string) string {
	summary := fmt.Sprintf("converted %d, skipped %d, failed %d to %s", converted, skipped, failed, label)
	detail := firstErr
	if detail == "" {
		detail = firstSkip
	}
	if detail == "" {
		detail = firstWarning
	}
	if detail != "" {
		summary += "; " + detail
	}
	if cancelled {
		summary = "cancelled: " + summary
	}
	return truncateRunes(summary, 200)
}

func replyForResult(res ConvertResult) monplug.Reply {
	if res.Skipped {
		return monplug.Reply{Warn: true, Message: truncateRunes(res.Reason, 200)}
	}
	label := formatName(res.To)
	var msg string
	if res.Lossless {
		msg = fmt.Sprintf("Losslessly converted to %s (%d×%d).", label, res.Width, res.Height)
	} else {
		msg = fmt.Sprintf("Converted to %s (%d×%d).", label, res.Width, res.Height)
	}
	if len(res.Warnings) > 0 {
		msg += " " + strings.Join(res.Warnings, "; ")
	}
	return monplug.Reply{Message: truncateRunes(msg, 200), Refresh: true}
}

// preflightReply answers a single-image click that would be skipped or cannot
// run, before any download or background task starts: the reason reaches the
// user at once, including for JXL/AVIF targets that always run in the
// background. The second value says whether the click was answered.
func preflightReply(info ImageInfo, req ConvertRequest, maxMegapixels int) (monplug.Reply, bool) {
	skipReason, err := PlanConversion(info, req, maxMegapixels)
	if err != nil {
		return monplug.Reply{Warn: true, Message: truncateRunes(err.Error(), 200)}, true
	}
	if skipReason != "" {
		return monplug.Reply{Warn: true, Message: truncateRunes(skipReason, 200)}, true
	}
	return monplug.Reply{}, false
}

func formatName(f Format) string {
	if spec, ok := LookupFormat(f); ok && spec.Label != "" {
		return spec.Label
	}
	return strings.ToUpper(string(f))
}
