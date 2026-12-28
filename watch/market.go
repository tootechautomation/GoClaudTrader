package watch

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/read"
	"trendtraderv2025/m/v2/strategy"
)

// The market read: what the hourly and 4h candles say each symbol is doing (package
// read). It is shown, sent and recorded; it places no order.

const fresh = 15 * time.Minute // a read older than this when first seen is recorded, not sent

type frame struct {
	name string
	size time.Duration
	feed market.Feed
}

// State is the latest read of one symbol on one candle size.
type State struct {
	Symbol string      `json:"symbol"`
	Frame  string      `json:"frame"`
	Closed time.Time   `json:"closed"` // when the candle read closed
	Price  float64     `json:"price"`
	Facts  read.Facts  `json:"facts"`
	Reads  []read.Read `json:"reads"`
}

// UseReads turns the market read on, from feeds of 1h and 4h candles. oi gives a
// symbol's change in open interest over four hours, percent; it may be nil or return NaN.
func (w *Watcher) UseReads(hourly, fourHour market.Feed, oi func(symbol string) float64) {
	w.frames = []frame{{"1h", time.Hour, hourly}, {"4h", 4 * time.Hour, fourHour}}
	w.oi = oi
}

// ReadPath is where the latest reads are written for other programs.
func ReadPath(journalDir string) string { return filepath.Join(journalDir, "read.json") }

func (w *Watcher) reads(ctx context.Context, sym string) error {
	for _, f := range w.frames {
		key := sym + " " + f.name
		have := w.candles[key]
		// The next candle closes two sizes after the latest closed one opened.
		if n := len(have); n > 0 && w.now().Sub(have[n-1].Time) < 2*f.size {
			continue
		}
		snap, err := f.feed.Fetch(ctx, sym)
		if err != nil {
			return err
		}
		had := len(have)
		var last time.Time
		if had > 0 {
			last = have[had-1].Time
		}
		have, _ = keep(have, snap, read.Window)
		w.candles[key] = have
		if len(have) == 0 || had > 0 && have[len(have)-1].Time.Equal(last) {
			continue // the new candle isn't published yet
		}
		w.assess(sym, f, have)
	}
	return nil
}

func (w *Watcher) assess(sym string, f frame, bars []strategy.Bar) {
	oi := math.NaN()
	if w.oi != nil {
		oi = w.oi(sym)
	}
	facts, reads := read.Assess(bars, oi)
	if len(bars) < read.Need {
		return
	}
	last := bars[len(bars)-1]
	s := State{sym, f.name, last.Time.Add(f.size), last.Close, facts, reads}
	if w.now().Sub(s.Closed) > 2*f.size {
		return // stale
	}
	w.mu.Lock()
	w.states[sym+" "+f.name] = s
	w.saveStates()
	w.mu.Unlock()
	for _, r := range reads {
		if r.Dir != 0 {
			w.recordRead(s, r)
		}
	}
}

// tested says what each read did as a trade on 2021-2026 history.
func tested(frame string, r read.Read, trend int) string {
	if r.Name == read.Climax && frame == "1h" && r.Dir > 0 && trend > 0 {
		return "In testing this was slightly ahead after fees. Not proven."
	}
	return "In testing this lost a little or broke even as a trade."
}

func (w *Watcher) recordRead(s State, r read.Read) {
	kind := s.Frame + " " + r.Name
	held := w.Positions()
	w.mu.Lock()
	for _, e := range w.events {
		if e.Symbol == s.Symbol && e.Kind == kind && e.Dir == r.Dir && e.At.Equal(s.Closed) {
			w.mu.Unlock()
			return
		}
	}
	ev := Event{At: s.Closed, Symbol: s.Symbol, Kind: kind, Dir: r.Dir, Text: r.Why, Price: s.Price}
	ev.Idea, ev.Against = concerns(held, s.Symbol, r.Dir)
	w.add(ev)
	w.mu.Unlock()
	if w.now().Sub(s.Closed) > fresh {
		return
	}
	coin, _, _ := strings.Cut(s.Symbol, "/")
	arrow := map[int]string{1: "⬆️", -1: "⬇️"}[r.Dir]
	wrong := "below"
	if r.Dir < 0 {
		wrong = "above"
	}
	text := fmt.Sprintf("🧭 %s %s %s %s\n%s\nPrice %.6g · wrong %s %.6g\n%s", coin, s.Frame, arrow, r.Name, r.Why, s.Price, wrong, r.Stop, tested(s.Frame, r, s.Facts.Trend))
	if ev.Against {
		text += fmt.Sprintf("\n⚠️ Against your #%d. Its stop is unchanged.", ev.Idea)
	}
	w.Notify(text)
}

// saveStates writes the latest reads; the caller holds the lock.
func (w *Watcher) saveStates() {
	keys := make([]string, 0, len(w.states))
	for k := range w.states {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]State, len(keys))
	for i, k := range keys {
		out[i] = w.states[k]
	}
	path := ReadPath(filepath.Dir(w.path))
	raw, err := json.MarshalIndent(out, "", " ")
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0o755)
	}
	if err == nil {
		err = os.WriteFile(path+".tmp", raw, 0o644)
	}
	if err == nil {
		err = os.Rename(path+".tmp", path)
	}
	if err != nil {
		w.problem = err.Error()
	}
}

// readLines is one screen line for each symbol; the caller holds the lock.
func (w *Watcher) readLines() []string {
	var out []string
	for _, sym := range w.symbols {
		var parts []string
		for _, f := range w.frames {
			s, ok := w.states[sym+" "+f.name]
			if !ok {
				continue
			}
			side, span, avg := "above", "24h", "10-day"
			if s.Facts.Trend < 0 {
				side = "below"
			}
			if f.size == 4*time.Hour {
				span, avg = "4 days", "40-day"
			}
			part := fmt.Sprintf("%s %+.1f%%, %s %s avg", span, s.Facts.Move, side, avg)
			if s.Facts.Extreme >= 0.95 {
				part += " stretched"
			}
			for _, r := range s.Reads {
				part += " · " + r.Name + map[int]string{1: " up", -1: " down"}[r.Dir]
			}
			parts = append(parts, part)
		}
		if len(parts) > 0 {
			coin, _, _ := strings.Cut(sym, "/")
			out = append(out, fmt.Sprintf("🧭 %-5s %s", coin, strings.Join(parts, "  |  ")))
		}
	}
	return out
}
