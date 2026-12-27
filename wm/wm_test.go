package wm

import (
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"trendtraderv2025/m/v2/strategy"
)

// candles draws a price path as 15m candles, one point per candle.
func candles(start time.Time, step time.Duration, prices ...float64) []strategy.Bar {
	var out []strategy.Bar
	for i, p := range prices {
		out = append(out, strategy.Bar{Time: start.Add(time.Duration(i) * step), Open: p, High: p + 0.5, Low: p - 0.5, Close: p, Volume: 10})
	}
	return out
}

func line(from, to float64, n int) []float64 {
	var out []float64
	for i := 1; i <= n; i++ {
		out = append(out, from+(to-from)*float64(i)/float64(n))
	}
	return out
}

// wShape is quiet trading, a fall to 100, a bounce to 108, a second low at 100 and a turn up.
func wShape() []float64 {
	var p []float64
	for i := range 100 {
		p = append(p, 112+math.Mod(float64(i), 2))
	}
	p = append(p, line(112, 100, 8)...)
	p = append(p, line(100, 108, 6)...)
	p = append(p, line(108, 100.2, 6)...)
	return append(p, line(100.2, 103, 3)...)
}

var start = time.Date(2027, 1, 4, 0, 0, 0, 0, time.UTC)

func TestFindW(t *testing.T) {
	ws := find(candles(start, entryTF, wShape()...), entryTF)
	if len(ws) != 1 {
		t.Fatalf("found %d formations, want 1", len(ws))
	}
	w := ws[0]
	if w.Base != 99.5 || w.Neckline != 108.5 || w.Price != 103 {
		t.Fatalf("base %v neckline %v price %v", w.Base, w.Neckline, w.Price)
	}
	if got := find(candles(start, entryTF, wShape()[:len(wShape())-1]...), entryTF); len(got) != 0 {
		t.Fatal("reported before the second low was three candles old")
	}
}

func TestSetupAlertedFollowedAndReported(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wm_test.json")
	var sent []string
	w := &Watcher{opts: Options{Symbol: "ETH/USD", Path: path}, Notify: func(m string) { sent = append(sent, m) }}
	prices := wShape()
	w.entry.bars = candles(start, entryTF, prices...)
	at := start.Add(time.Duration(len(prices)) * entryTF)
	w.now = func() time.Time { return at.Add(time.Minute) }
	for range 2 { // the second look must not alert it again
		if err := w.update(); err != nil {
			t.Fatal(err)
		}
	}
	if len(sent) != 1 || !strings.Contains(sent[0], "ETH W on 15m (#1)") {
		t.Fatalf("alerts: %q", sent)
	}

	// Up through the neckline and the target, then down through the base.
	prices = append(prices, line(103, 110, 5)...)
	prices = append(prices, line(110, 96, 10)...)
	w.entry.bars = candles(start, entryTF, prices...)
	if err := w.update(); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(sent, "\n")
	if !strings.Contains(all, "confirmed") || !strings.Contains(all, "failed") {
		t.Fatalf("follow-ups missing: %q", sent)
	}
	s := w.setups[0]
	if !s.Done || !s.Broke || math.Abs(s.ResultPct-(target-costPct)) > 1e-9 {
		t.Fatalf("setup %+v", s)
	}

	if err := MarkTaken(path, 9); err == nil {
		t.Fatal("marked a setup that doesn't exist")
	}
	if err := MarkTaken(path, 1); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := Report(&out, path); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Taken      1") || !strings.Contains(out.String(), "Skipped  none yet") {
		t.Fatal(out.String())
	}
}

func TestOldAndQuietFormationsAreNotNews(t *testing.T) {
	prices := wShape()
	at := start.Add(time.Duration(len(prices)) * entryTF)
	for name, c := range map[string]struct {
		opts Options
		late time.Duration
	}{"old": {late: time.Hour}, "quiet": {opts: Options{MinVolume: 1.5}}, "no 4h bottom": {opts: Options{Require4h: true}}} {
		c.opts.Path = filepath.Join(t.TempDir(), "s.json")
		w := &Watcher{opts: c.opts, Notify: func(m string) { t.Errorf("%s: alerted %s", name, m) }, now: func() time.Time { return at.Add(c.late) }}
		w.entry.bars = candles(start, entryTF, prices...)
		if err := w.update(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBuildingNeedsAnEarlierLowAndBounce(t *testing.T) {
	h4 := 4 * time.Hour
	var p []float64
	p = append(p, line(130, 100, 15)...)
	p = append(p, line(100, 120, 10)...)
	p = append(p, line(120, 101, 8)...)
	bars := candles(start, h4, p...)
	at := start.Add(time.Duration(len(p)) * h4)
	if !building(bars, h4, 100, at) {
		t.Error("price back at an earlier low after a bounce should count")
	}
	if building(bars, h4, 85, at) {
		t.Error("far below the earlier low is not the same bottom")
	}
}
