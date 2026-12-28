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

// Settings and discovery update separate parts of the same atomic snapshot.
type runtimeState struct {
	cfg Config
	tc  Toolchain
}

type plugin struct {
	*monplug.Plugin
	selections selectionStore
	options    EncoderOptions
	state      atomic.Pointer[runtimeState]
	toolsMu    sync.Mutex
	prober     *toolProber
}

func main() {
	log.SetFlags(0)
	if err := newPlugin().Run(); err != nil {
		log.Fatal(err)
	}
}

func newPlugin() *plugin {
	base := monplug.New()
	p := &plugin{Plugin: base, options: loadEncoderOptions(), prober: newToolProber()}
	p.state.Store(&runtimeState{cfg: defaultConfig(), tc: p.prober.discover()})

	base.OnSettings = p.applySettings
	base.Handle("/convert/{gallery}/{image_id}", p.convertPage)
	base.Relay("/selection", p.selectionLink)
	base.Handle("/selection/{key}", p.selectionPage)
	base.Status("/status", p.status)
	for _, target := range []Format{FormatWebP, FormatJPEG, FormatPNG, FormatJXL, FormatAVIF} {
		base.Relay("/convert/"+string(target), p.quickHandler(target))
	}
	base.Go(p.watchTools)
	return p
}

// Settings saves never wait for a running probe or launch a process.
func (p *plugin) applySettings(s monplug.Settings) {
	cfg := ConfigFromSettings(s)
	for {
		old := p.state.Load()
		next := &runtimeState{cfg: cfg}
		if old != nil {
			next.tc = old.tc
		}
		if p.state.CompareAndSwap(old, next) {
			return
		}
	}
}

func (p *plugin) config() Config {
	if st := p.state.Load(); st != nil {
		return st.cfg
	}
	return defaultConfig()
}

// tools returns the last completed scan.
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

// Capture settings and discovered tools together once per submission.
func (p *plugin) converter() (*Converter, Config) {
	cfg := defaultConfig()
	var tc Toolchain
	if st := p.state.Load(); st != nil {
		cfg, tc = st.cfg, st.tc
	}
	return &Converter{
		Options:             p.options,
		Tuning:              cfg.Tuning,
		P:                   p.Plugin,
		Tools:               tc,
		JXLEncoder:          cfg.JXLEncoder,
		JPEGEncoder:         cfg.JpegEncoder,
		MaxMegapixels:       cfg.MaxMegapixels,
		TempDir:             p.DataDir,
		DisableLosslessJPEG: !cfg.LosslessJPEG,
	}, cfg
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
	if p.prober == nil {
		p.prober = newToolProber()
	}
	tc := p.prober.discover()
	// A save may have finished while a child process was running.
	for !p.state.CompareAndSwap(st, &runtimeState{cfg: st.cfg, tc: tc}) {
		st = p.state.Load()
	}
}

func (p *plugin) quickHandler(target Format) func(context.Context, monplug.Click) (monplug.Reply, error) {
	return func(ctx context.Context, click monplug.Click) (monplug.Reply, error) {
		ids := click.Scope.ImageIDs
		if len(ids) == 0 {
			return monplug.Reply{Warn: true, Message: "No images selected."}, nil
		}
		c, cfg := p.converter()
		req := ConvertRequest{
			Gallery: click.Gallery, Target: target, Quality: cfg.Quality,
			LockRatio: true, AllowRecipeLoss: cfg.AllowRecipeLoss, SkipSame: cfg.SkipSame,
		}
		return p.submitConversion(ctx, c, ids, req)
	}
}

// Both the form and quick buttons use one settings snapshot for the whole selection.
func (p *plugin) submitConversion(ctx context.Context, c *Converter, ids []int64, req ConvertRequest) (monplug.Reply, error) {
	if len(ids) == 1 {
		req.ImageID = ids[0]
		if req.Info == nil {
			info, err := c.ImageInfo(ctx, req.Gallery, req.ImageID)
			if err != nil {
				return monplug.Reply{}, err
			}
			req.Info = &info
		}
		if reply, stop := preflightReply(*req.Info, req, c.MaxMegapixels); stop {
			return reply, nil
		}
		if ShouldRunSync(*req.Info, req) {
			res, err := c.Convert(ctx, req)
			if err != nil {
				return monplug.Reply{}, err
			}
			return replyForResult(res), nil
		}
	}

	label := formatName(req.Target)
	task, err := p.Task(ctx, truncateRunes("convert to "+label, 40), len(ids))
	if err != nil {
		return monplug.Reply{}, err
	}
	reqs := make([]ConvertRequest, len(ids))
	for i, id := range ids {
		reqs[i] = req
		reqs[i].ImageID = id
	}
	p.Go(func(ctx context.Context) { p.runTask(ctx, task, c, reqs) })
	if len(ids) == 1 {
		return monplug.Reply{Message: "Converting to " + label + "..."}, nil
	}
	return monplug.Reply{Message: fmt.Sprintf("Converting %d images to %s...", len(ids), label)}, nil
}

func (p *plugin) runTask(ctx context.Context, task *monplug.Task, c *Converter, reqs []ConvertRequest) {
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

		res, err, stopped := c.convertTracked(ctx, task, i, msg, req)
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
func (c *Converter) convertTracked(ctx context.Context, task *monplug.Task, index int, msg string, req ConvertRequest) (res ConvertResult, err error, stopped bool) {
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

	res, err = c.Convert(imgCtx, req)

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
