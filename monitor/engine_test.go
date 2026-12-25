package monitor

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/strategy"
)

var t0 = time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC)

func testEngine(test bool, resume *Idea) *Engine {
	id := 100
	return NewEngine(EngineConfig{
		Symbol: "BTC/USD", Source: "kraken", Test: test, Interval: time.Minute,
		Params:      strategy.Params{Horizon: 5, RegLookback: 30, ATRPeriod: 14, PivotLeft: 3, PivotRight: 2, EMAFast: 10, EMASlow: 34, ClampATR: 2, BandTouchATR: 0.55, MidlineFlipConfidence: 0.6},
		StopATRMult: 3.2, MinRR: 1.5, MaxRR: 4, CooldownBars: 3,
		NextID: func() int { id++; return id }, Now: func() time.Time { return t0.Add(24 * time.Hour) },
	}, resume)
}

func bar(min int, o, h, l, c float64) strategy.Bar {
	return strategy.Bar{Time: t0.Add(time.Duration(min) * time.Minute), Open: o, High: h, Low: l, Close: c, Volume: 10}
}

func openLong() *Idea {
	return &Idea{ID: 7, Symbol: "BTC/USD", Side: "long", Source: "kraken", Status: StatusOpen, OpenedAt: t0, SignalBar: t0, Entry: 100, Stop: 98, Target: 104, RiskReward: 2}
}

func openShort() *Idea {
	return &Idea{ID: 8, Symbol: "BTC/USD", Side: "short", Source: "kraken", Status: StatusOpen, OpenedAt: t0, SignalBar: t0, Entry: 100, Stop: 102, Target: 96, RiskReward: 2}
}

func TestExits(t *testing.T) {
	tests := []struct {
		name     string
		idea     *Idea
		b        strategy.Bar
		wantKind string
		wantExit float64
		wantR    float64
	}{
		{"long stop", openLong(), bar(1, 99, 100, 97.5, 99), ExitStop, 98, -1},
		{"long target", openLong(), bar(1, 101, 104.5, 100, 104), ExitTarget, 104, 2},
		{"long both hit assumes stop", openLong(), bar(1, 100, 105, 97, 101), ExitStop, 98, -1},
		{"long gap below stop fills at open", openLong(), bar(1, 96, 97, 95, 96), ExitStop, 96, -2},
		{"short stop", openShort(), bar(1, 101, 102.5, 100, 101), ExitStop, 102, -1},
		{"short target", openShort(), bar(1, 99, 100, 95.5, 96), ExitTarget, 96, 2},
		{"short both hit assumes stop", openShort(), bar(1, 100, 103, 95, 99), ExitStop, 102, -1},
		{"short gap above stop fills at open", openShort(), bar(1, 104, 105, 103, 104), ExitStop, 104, -2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := testEngine(false, tt.idea)
			e.Update(market.Snapshot{Closed: []strategy.Bar{bar(0, 100, 100, 100, 100)}})
			evs := e.Update(market.Snapshot{Closed: []strategy.Bar{tt.b}})
			if len(evs) != 1 || evs[0].Type != EventClose {
				t.Fatalf("events = %+v", evs)
			}
			got := evs[0].Idea
			if got.ExitKind != tt.wantKind || got.Exit != tt.wantExit || math.Abs(got.ResultR-tt.wantR) > 1e-9 {
				t.Errorf("kind=%s exit=%v R=%v", got.ExitKind, got.Exit, got.ResultR)
			}
			if e.open != nil {
				t.Error("idea should no longer be open")
			}
		})
	}
}

func TestFormingCandleTriggersExitOnce(t *testing.T) {
	e := testEngine(false, openLong())
	e.Update(market.Snapshot{Closed: []strategy.Bar{bar(0, 100, 100, 100, 100)}})
	f := bar(1, 100, 100, 97, 97.5)
	evs := e.Update(market.Snapshot{Forming: &f, Last: 97.5})
	if len(evs) != 1 || evs[0].Idea.ExitKind != ExitStop {
		t.Fatalf("forming candle should stop the idea out: %+v", evs)
	}
	if evs := e.Update(market.Snapshot{Closed: []strategy.Bar{f}, Last: 97.5}); len(evs) != 0 {
		t.Fatalf("the same candle closing must not report again: %+v", evs)
	}
}

func TestSignalCandleCannotExitItsOwnIdea(t *testing.T) {
	e := testEngine(false, openLong())
	// This candle is the one that created the idea; it dipped through the stop before the entry.
	e.Update(market.Snapshot{Closed: []strategy.Bar{bar(0, 100, 100, 90, 100)}})
	if e.open == nil {
		t.Fatal("the signal candle was wrongly treated as an exit")
	}
}

func TestResumeSettlesExitsMissedWhileOffline(t *testing.T) {
	e := testEngine(false, openLong())
	evs := e.Update(market.Snapshot{Closed: []strategy.Bar{
		bar(0, 100, 100, 100, 100), bar(1, 100, 101, 99, 100), bar(2, 100, 105, 100, 103),
	}})
	if len(evs) != 1 || evs[0].Idea.ExitKind != ExitTarget {
		t.Fatalf("missed target should settle on restart: %+v", evs)
	}
	if evs[0].Idea.ClosedAt != t0.Add(3*time.Minute) {
		t.Errorf("exit time should be when it happened, got %v", evs[0].Idea.ClosedAt)
	}
}

func TestResumeVoidsWhenHistoryDoesNotCoverGap(t *testing.T) {
	e := testEngine(false, openLong())
	evs := e.Update(market.Snapshot{Closed: []strategy.Bar{bar(500, 100, 100, 100, 100)}})
	if len(evs) != 1 || evs[0].Idea.Status != StatusVoid {
		t.Fatalf("expected void: %+v", evs)
	}
}

func TestTestFeedVoidsOldIdeaOnRestart(t *testing.T) {
	e := testEngine(true, openLong())
	evs := e.Update(market.Snapshot{Closed: []strategy.Bar{bar(0, 100, 100, 100, 100)}})
	if len(evs) != 1 || evs[0].Idea.Status != StatusVoid {
		t.Fatalf("expected void: %+v", evs)
	}
}

func TestHistoryNeverCreatesIdeas(t *testing.T) {
	bars := loadSOXL(t)
	e := testEngine(false, nil)
	if evs := e.Update(market.Snapshot{Closed: bars}); len(evs) != 0 {
		t.Fatalf("history must not post ideas: %d events", len(evs))
	}
	if evs := e.Update(market.Snapshot{Closed: bars}); len(evs) != 0 {
		t.Fatalf("repeated snapshot must not post ideas: %d events", len(evs))
	}
}

func TestInjectOnlyOnTestFeed(t *testing.T) {
	bars := loadSOXL(t)
	live := testEngine(false, nil)
	live.Update(market.Snapshot{Closed: bars})
	if _, ok := live.Inject(); ok {
		t.Fatal("test ideas must never be created on a live feed")
	}
	sim := testEngine(true, nil)
	sim.Update(market.Snapshot{Closed: bars})
	ev, ok := sim.Inject()
	if !ok || !ev.Idea.Test {
		t.Fatalf("expected a test idea: %+v", ev)
	}
	if _, ok := sim.Inject(); ok {
		t.Fatal("one open idea at a time")
	}
}

// Replays real cached candles bar by bar and checks every idea the engine posts.
func TestReplayInvariants(t *testing.T) {
	files, _ := filepath.Glob("../data/SOXL/SOXL_2025-1*.json")
	if len(files) == 0 {
		t.Skip("cached SOXL data not available")
	}
	var opens, closes int
	kinds := map[string]int{}
	for _, f := range files {
		bars := readBars(t, f)
		if len(bars) < 150 {
			continue
		}
		e := testEngine(false, nil)
		e.Update(market.Snapshot{Closed: bars[:70]})
		open := map[int]Idea{}
		for i := 70; i < len(bars); i++ {
			for _, ev := range e.Update(market.Snapshot{Closed: bars[i : i+1]}) {
				id := ev.Idea
				if ev.Type == EventOpen {
					opens++
					if len(open) != 0 {
						t.Fatalf("a second idea opened while #%v was open", open)
					}
					open[id.ID] = id
					risk, reward := math.Abs(id.Entry-id.Stop), math.Abs(id.Target-id.Entry)
					ok := (id.Side == "long" && id.Stop < id.Entry && id.Entry < id.Target) ||
						(id.Side == "short" && id.Target < id.Entry && id.Entry < id.Stop)
					if !ok {
						t.Fatalf("levels out of order: %+v", id)
					}
					if id.RiskReward < 1.5-1e-9 || id.RiskReward > 4+1e-9 || math.Abs(reward/risk-id.RiskReward) > 1e-6 {
						t.Fatalf("bad R:R: %+v", id)
					}
				} else {
					closes++
					kinds[id.ExitKind]++
					if _, was := open[id.ID]; !was {
						t.Fatalf("closed an idea that was not open: %+v", id)
					}
					delete(open, id.ID)
					if id.ClosedAt.Before(id.OpenedAt) {
						t.Fatalf("closed before opened: %+v", id)
					}
				}
			}
		}
	}
	if opens == 0 || closes == 0 {
		t.Fatalf("expected activity, got opens=%d closes=%d", opens, closes)
	}
	t.Logf("replay: %d opens, %d closes, exits %v", opens, closes, kinds)
}

func readBars(t *testing.T, path string) []strategy.Bar {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("cached data not available: %v", err)
	}
	var in []struct{ Open, High, Low, Close, Volume float64 }
	if err := json.Unmarshal(raw, &in); err != nil {
		t.Fatal(err)
	}
	out := make([]strategy.Bar, len(in))
	for i, b := range in {
		out[i] = strategy.Bar{Time: t0.Add(time.Duration(i) * time.Minute), Open: b.Open, High: b.High, Low: b.Low, Close: b.Close, Volume: b.Volume}
	}
	return out
}

func loadSOXL(t *testing.T) []strategy.Bar {
	return readBars(t, "../data/SOXL/SOXL_2025-11-06.json")
}

func TestJournalRoundTripAndDamage(t *testing.T) {
	dir := t.TempDir()
	j, err := OpenJournal(dir, "kraken")
	if err != nil {
		t.Fatal(err)
	}
	a := *openLong()
	a.ID = j.NextID()
	if err := j.Record(Event{Type: EventOpen, Idea: a}); err != nil {
		t.Fatal(err)
	}
	b := a
	b.close(t0.Add(time.Minute), 104, ExitTarget, "take profit hit")
	if err := j.Record(Event{Type: EventClose, Idea: b}); err != nil {
		t.Fatal(err)
	}
	c := *openShort()
	c.ID = j.NextID()
	if err := j.Record(Event{Type: EventOpen, Idea: c}); err != nil {
		t.Fatal(err)
	}

	// Simulate a crash partway through a write.
	logPath, csvPath := JournalPaths(dir, "kraken")
	f, _ := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o644)
	f.WriteString(`{"event":"open","idea":{"id":9`)
	f.Close()

	again, err := OpenJournal(dir, "kraken")
	if err != nil {
		t.Fatal(err)
	}
	ideas := again.Ideas()
	if len(ideas) != 2 || ideas[0].Status != StatusClosed || ideas[0].ResultR != 2 || ideas[1].Status != StatusOpen {
		t.Fatalf("ideas = %+v", ideas)
	}
	if len(again.Warnings) != 1 {
		t.Errorf("damage should be reported: %v", again.Warnings)
	}
	if id := again.NextID(); id != 3 {
		t.Errorf("ids must continue, got %d", id)
	}
	if _, err := os.Stat(csvPath); err != nil {
		t.Errorf("csv missing: %v", err)
	}
}

func TestJournalsAreSeparatePerSource(t *testing.T) {
	dir := t.TempDir()
	j, _ := OpenJournal(dir, "test")
	i := *openLong()
	i.ID = j.NextID()
	if err := j.Record(Event{Type: EventOpen, Idea: i}); err != nil {
		t.Fatal(err)
	}
	other, _ := OpenJournal(dir, "kraken")
	if n := len(other.Ideas()); n != 0 {
		t.Fatalf("test ideas leaked into the kraken journal: %d", n)
	}
}

func TestStats(t *testing.T) {
	win, loss, void, open := *openLong(), *openLong(), *openLong(), *openLong()
	win.close(t0, 104, ExitTarget, "")
	loss.close(t0, 98, ExitStop, "")
	void.void(t0, "x")
	s := ComputeStats([]Idea{win, loss, void, open})
	if s.Trades != 2 || s.Wins != 1 || s.Losses != 1 || s.TotalR != 1 || s.WinRate() != 50 || s.BestR != 2 || s.WorstR != -1 {
		t.Fatalf("%+v", s)
	}
}
