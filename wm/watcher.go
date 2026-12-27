package wm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/strategy"
)

const (
	entryTF  = 15 * time.Minute
	fresh    = 30 * time.Minute // older formations are history, not news
	watchFor = 72 * time.Hour
	carryFor = 30   // higher-timeframe candles in which a W may carry up
	target   = 1.5  // percent: the yardstick result takes profit here
	costPct  = 0.2  // round-trip fees in the yardstick result
	keepBars = 2000 // of each timeframe
)

// Setup is one W that was alerted, and what happened to it.
type Setup struct {
	ID          int       `json:"id"`
	Time        time.Time `json:"time"`
	Price       float64   `json:"price"`
	Base        float64   `json:"base"`
	Neckline    float64   `json:"neckline"`
	Stop        float64   `json:"stop"` // the base has broken below this
	ATR         float64   `json:"atr"`
	VolumeRatio float64   `json:"volumeRatio"`
	Divergence  bool      `json:"divergence"`
	DropPct     float64   `json:"dropPct"`
	AboveEMA    bool      `json:"aboveEMA"`
	Building    bool      `json:"building4h"`

	NecklineBroke bool      `json:"necklineBroke"`
	Hour          time.Time `json:"w1h,omitzero"`
	HourBase      float64   `json:"w1hBase,omitempty"`
	FourHour      time.Time `json:"w4h,omitzero"`
	BestPct       float64   `json:"bestPct"`   // furthest price ran before the base broke
	Broke         bool      `json:"baseBroke"` // price fell through the base
	Done          bool      `json:"done"`
	Settled       bool      `json:"settled"`   // the yardstick result is in
	ResultPct     float64   `json:"resultPct"` // +1.5% target, the base, or the close after 3 days
	Incomplete    bool      `json:"incomplete,omitempty"`
}

// Options are the watcher's settings.
type Options struct {
	Symbol    string
	MinVolume float64 // volume at the second low against normal; 0 = any
	Require4h bool    // only alert while a 4h bottom is building
	Path      string  // where setups are kept
}

type chart struct {
	feed     market.Feed
	interval time.Duration
	bars     []strategy.Bar
}

// Watcher follows one symbol.
type Watcher struct {
	Notify func(string)

	opts                 Options
	entry, hour, quarter chart // 15m, 1h, 4h
	now                  func() time.Time

	mu     sync.Mutex
	setups []Setup
	err    string
}

// Path is where the setups for a price source are kept.
func Path(journalDir, source string) string {
	return filepath.Join(journalDir, "wm_"+source+".json")
}

// Load reads saved setups. A missing file means there are none.
func Load(path string) ([]Setup, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Setup
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return out, nil
}

// New makes a watcher with its own feeds.
func New(opts Options, feeds market.Set) (*Watcher, error) {
	w := &Watcher{opts: opts, now: time.Now, Notify: func(string) {}}
	for _, c := range []struct {
		to       *chart
		tf       string
		interval time.Duration
	}{{&w.entry, "15m", entryTF}, {&w.hour, "1h", time.Hour}, {&w.quarter, "4h", 4 * time.Hour}} {
		feed, err := feeds.Build(c.tf, time.Minute)
		if err != nil {
			return nil, err
		}
		c.to.feed, c.to.interval = feed, c.interval
	}
	var err error
	w.setups, err = Load(opts.Path)
	return w, err
}

// Run checks once a minute until ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	for {
		err := w.check(ctx)
		if ctx.Err() != nil {
			return
		}
		w.mu.Lock()
		w.err = ""
		if err != nil {
			w.err = err.Error()
		}
		w.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}

func (w *Watcher) check(ctx context.Context) error {
	for _, c := range []*chart{&w.entry, &w.hour, &w.quarter} {
		fetchCtx, cancel := context.WithTimeout(ctx, 90*time.Second) // includes waiting behind the charts
		snap, err := c.feed.Fetch(fetchCtx, w.opts.Symbol)
		cancel()
		if err != nil {
			return err
		}
		// A feed may hand over only its newest candles, so they are collected here.
		for _, b := range snap.Closed {
			if n := len(c.bars); n == 0 || b.Time.After(c.bars[n-1].Time) {
				c.bars = append(c.bars, b)
			}
		}
		if n := len(c.bars); n > keepBars {
			c.bars = c.bars[n-keepBars:]
		}
	}
	return w.update()
}

// update follows the open setups and looks for a new one, then saves and sends the news.
func (w *Watcher) update() error {
	w.mu.Lock()
	var msgs []string
	changed := false
	hourWs, fourWs := find(w.hour.bars, time.Hour), find(w.quarter.bars, 4*time.Hour)
	for i := range w.setups {
		s := &w.setups[i]
		if s.Done {
			continue
		}
		before := *s
		msgs = append(msgs, w.follow(s, hourWs, fourWs)...)
		changed = changed || *s != before
	}
	if ws := find(w.entry.bars, entryTF); len(ws) > 0 {
		if s, ok := w.accept(ws[len(ws)-1]); ok {
			w.setups = append(w.setups, s)
			msgs, changed = append(msgs, w.alert(s)), true
		}
	}
	var err error
	if changed {
		err = w.save()
	}
	w.mu.Unlock()
	for _, m := range msgs {
		w.Notify(m)
	}
	return err
}

// accept turns a formation into a setup to alert, unless it is old, quiet, against the
// higher chart, or the same bottom as one already being watched.
func (w *Watcher) accept(f W) (Setup, bool) {
	if w.now().Sub(f.Time) > fresh || (w.opts.MinVolume > 0 && f.VolumeRatio < w.opts.MinVolume) {
		return Setup{}, false
	}
	id := 1
	for _, s := range w.setups {
		id = max(id, s.ID+1)
		if s.Time.Equal(f.Time) || (!s.Done && math.Abs(s.Base-f.Base) <= f.ATR) {
			return Setup{}, false
		}
	}
	b := building(w.quarter.bars, 4*time.Hour, f.Base, f.Time)
	if w.opts.Require4h && !b {
		return Setup{}, false
	}
	return Setup{ID: id, Time: f.Time, Price: f.Price, Base: f.Base, Neckline: f.Neckline, Stop: f.Base - 0.25*f.ATR,
		ATR: f.ATR, VolumeRatio: f.VolumeRatio, Divergence: f.Divergence, DropPct: f.DropPct, AboveEMA: f.AboveEMA, Building: b}, true
}

// follow brings one setup up to date and returns anything worth saying.
func (w *Watcher) follow(s *Setup, hourWs, fourWs []W) []string {
	bars := w.entry.bars
	if len(bars) == 0 {
		return nil
	}
	if bars[0].Time.After(s.Time) { // the app was off too long to know what happened
		s.Done, s.Incomplete = true, true
		return nil
	}
	name := coin(w.opts.Symbol)
	var msgs []string
	for _, b := range bars {
		if b.Time.Before(s.Time) {
			continue
		}
		if !b.Time.Before(s.Time.Add(watchFor)) {
			s.Done = true
			break
		}
		if b.Low <= s.Stop {
			s.Broke, s.Done = true, true
			if !s.Settled {
				s.Settled, s.ResultPct = true, pct(math.Min(s.Stop, b.Open), s.Price)-costPct
			}
			msgs = append(msgs, fmt.Sprintf("🔴 %s W #%d failed: broke the base at %.2f (%.2f%%)\nIt ran %+.2f%% first.",
				name, s.ID, s.Stop, pct(s.Stop, s.Price), s.BestPct))
			return msgs // nothing else about a broken base is news
		}
		s.BestPct = math.Max(s.BestPct, pct(b.High, s.Price))
		if !s.Settled && pct(b.High, s.Price) >= target {
			s.Settled, s.ResultPct = true, target-costPct
		}
		if !s.NecklineBroke && b.Close > s.Neckline {
			s.NecklineBroke = true
			msgs = append(msgs, fmt.Sprintf("✅ %s W #%d confirmed: closed above the neckline %.2f\nNow %.2f · base %.2f",
				name, s.ID, s.Neckline, b.Close, s.Base))
		}
	}
	if s.Done && !s.Settled {
		last := s.Price
		for _, b := range bars {
			if b.Time.Before(s.Time.Add(watchFor)) {
				last = b.Close
			}
		}
		s.Settled, s.ResultPct = true, pct(last, s.Price)-costPct
	}
	if s.Hour.IsZero() {
		if h, ok := carried(hourWs, time.Hour, s.Time, s.Base, bars, s.Stop); ok {
			s.Hour, s.HourBase = h.Time, h.Base
			msgs = append(msgs, fmt.Sprintf("⬆️ %s W #%d carried up to 1h\nNeckline on 1h: %.2f · base %.2f", name, s.ID, h.Neckline, h.Base))
		}
	}
	if !s.Hour.IsZero() && s.FourHour.IsZero() {
		if h, ok := carried(fourWs, 4*time.Hour, s.Hour, s.HourBase, bars, s.Stop); ok {
			s.FourHour = h.Time
			msgs = append(msgs, fmt.Sprintf("⬆️ %s W #%d carried up to 4h\nNeckline on 4h: %.2f · base %.2f", name, s.ID, h.Neckline, h.Base))
		}
	}
	return msgs
}

// carried finds the first W on a higher chart at the same base, formed after from, with
// the base unbroken in between.
func carried(ws []W, interval time.Duration, from time.Time, base float64, entry []strategy.Bar, stop float64) (W, bool) {
	for _, h := range ws {
		if h.Time.Before(from) || h.Time.After(from.Add(carryFor*interval)) || math.Abs(h.Base-base) > h.ATR {
			continue
		}
		for _, b := range entry {
			if !b.Time.Before(from) && b.Time.Before(h.Time) && b.Low < stop {
				return W{}, false
			}
		}
		return h, true
	}
	return W{}, false
}

func (w *Watcher) alert(s Setup) string {
	tick := func(ok bool) string {
		if ok {
			return "yes"
		}
		return "no"
	}
	higher := "no 4h bottom"
	if s.Building {
		higher = "4h bottom building"
	}
	return fmt.Sprintf("🟢 %s W on 15m (#%d) · %s\nPrice %.2f · base %.2f · neckline %.2f\n"+
		"Momentum: RSI higher at 2nd low %s · above 9 EMA %s · fell %.1f%% into it · volume %.1fx\n"+
		"Marks: +0.75%% %.2f · +1.5%% %.2f · +3%% %.2f\nWrong below %.2f (%.2f%%)\n"+
		"Idea only. Took it? go run . setups took %d",
		coin(w.opts.Symbol), s.ID, higher, s.Price, s.Base, s.Neckline,
		tick(s.Divergence), tick(s.AboveEMA), s.DropPct, s.VolumeRatio,
		s.Price*1.0075, s.Price*1.015, s.Price*1.03, s.Stop, pct(s.Stop, s.Price), s.ID)
}

// Lines are what the dashboard shows.
func (w *Watcher) Lines() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	name := coin(w.opts.Symbol)
	if w.err != "" {
		return []string{name + " W watch: " + w.err}
	}
	var out []string
	for _, s := range w.setups {
		if s.Done {
			continue
		}
		state := "forming"
		switch {
		case !s.FourHour.IsZero():
			state = "carried to 4h"
		case !s.Hour.IsZero():
			state = "carried to 1h"
		case s.NecklineBroke:
			state = "confirmed"
		}
		out = append(out, fmt.Sprintf("%s W #%d: %s · base %.2f · neckline %.2f · best %+.2f%%", name, s.ID, state, s.Base, s.Neckline, s.BestPct))
	}
	if len(out) == 0 {
		return []string{name + " W watch: nothing forming"}
	}
	return out[max(len(out)-3, 0):]
}

func (w *Watcher) save() error {
	data, err := json.MarshalIndent(w.setups, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(w.opts.Path), 0o755); err != nil {
		return err
	}
	tmp := w.opts.Path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, w.opts.Path)
}

func pct(price, from float64) float64 { return (price/from - 1) * 100 }

func coin(symbol string) string {
	base, _, _ := strings.Cut(symbol, "/")
	return base
}
