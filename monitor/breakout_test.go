package monitor

import (
	"math"
	"os"
	"testing"
	"time"

	"trendtraderv2025/m/v2/config"
	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/strategy"
)

func candle(n int, o, h, l, c float64) strategy.Bar {
	return strategy.Bar{Time: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(n) * 4 * time.Hour), Open: o, High: h, Low: l, Close: c, Volume: 1}
}

func shortEngine(full bool) *Engine {
	p := strategy.DefaultTrail()
	p.MarketEntry, p.Shorts, p.TrailLatest = true, true, true
	id := 0
	e := NewEngine(EngineConfig{Symbol: "BTC/USD", Source: "weex", Interval: 4 * time.Hour, Strategy: StrategyTrail, Timeframe: "4h",
		Trail: &p, Limit: &LimitRules{}, Fees: config.FeeConfig{MakerPct: .02, TakerPct: .05, SlippagePct: .05},
		Account: config.AccountConfig{Equity: 10000, RiskPct: 1, MaxLeverage: 1},
		Blocked: func() string {
			if full {
				return "3 trades are already open"
			}
			return ""
		}, NextID: func() int { id++; return id }}, nil)
	var hist []strategy.Bar
	for i := 0; i < 40; i++ {
		hist = append(hist, candle(i, 100, 101, 99, 100))
	}
	e.Update(market.Snapshot{Closed: hist})
	return e
}

func TestShortBreakoutLifecycle(t *testing.T) {
	e := shortEngine(false)
	step := func(b strategy.Bar) []Event { return e.Update(market.Snapshot{Closed: []strategy.Bar{b}}) }
	evs := step(candle(40, 100, 104, 95, 96))
	if len(evs) != 1 || evs[0].Type != EventOpen || evs[0].Idea.Status != StatusOpen {
		t.Fatalf("want one open position, got %+v", evs)
	}
	i := evs[0].Idea
	if i.Side != "short" || i.Entry != 96 || i.Stop <= 96 || !i.Trailing() {
		t.Fatalf("%+v", i)
	}
	if loss := i.Size * i.RiskAmount(); math.Abs(loss-100) > .01 {
		t.Errorf("size loses $%.2f at the stop, want $100", loss)
	}
	evs = step(candle(41, 96, 96, 79, 80))
	if len(evs) != 1 || evs[0].Type != EventStop || evs[0].Idea.Stop >= i.Stop {
		t.Fatalf("the stop should move down: %+v", evs)
	}
	stop := evs[0].Idea.Stop
	if evs = step(candle(42, 80, 82, 79, 81.5)); len(evs) != 0 && evs[0].Idea.Stop > stop {
		t.Errorf("the stop must never loosen: %+v", evs)
	}
	evs = step(candle(43, 82, 120, 81, 118))
	if len(evs) == 0 || evs[0].Type != EventClose {
		t.Fatalf("want an exit, got %+v", evs)
	}
	c := evs[0].Idea
	gross := (c.Entry - c.Exit) / c.Entry * 100
	if math.Abs(c.CostPct-.2) > 1e-9 || math.Abs(c.ResultPct-(gross-.2)) > 1e-9 { // taker and slippage, twice
		t.Errorf("cost %v, result %v, gross %v", c.CostPct, c.ResultPct, gross)
	}
	if want := c.ResultPct / 100 * c.Entry / c.RiskAmount(); math.Abs(c.ResultR-want) > 1e-9 {
		t.Errorf("R %v doesn't match percent %v", c.ResultR, want)
	}
}

func TestNoNewTradeWhenBlocked(t *testing.T) {
	e := shortEngine(true)
	if evs := e.Update(market.Snapshot{Closed: []strategy.Bar{candle(40, 100, 104, 95, 96)}}); len(evs) != 0 || e.lastBlock == "" {
		t.Errorf("events %+v, notice %q", evs, e.lastBlock)
	}
}

func TestAccountLimits(t *testing.T) {
	dir := t.TempDir()
	j, err := OpenJournal(dir, "kalshi")
	if err != nil {
		t.Fatal(err)
	}
	m := &Monitor{journal: j, cfg: config.MonitorConfig{Source: "kalshi", JournalDir: dir,
		Account: config.AccountConfig{Equity: 1000, RiskPct: 1, MaxOpenTrades: 2, MaxDrawdownPct: 35}}}
	m.streams = []*stream{{engine: &Engine{}}, {engine: &Engine{open: &Idea{}}}}
	if why := m.blocked(); why != "" {
		t.Errorf("one of two trades open: %q", why)
	}
	m.streams[0].engine.open = &Idea{Status: StatusPending} // a waiting order counts too
	if m.blocked() == "" {
		t.Error("two of two trades open should block")
	}
	m.streams = nil
	lost := trailTrade(-1, -40, time.Now().Add(-time.Hour))
	lost.ID = 1
	if err := j.Record(Event{Type: EventClose, Idea: lost}); err != nil {
		t.Fatal(err)
	}
	if m.blocked() == "" {
		t.Error("a 40% loss should reach the 35% cut-off")
	}
	if err := AddSweep(ResumePath(dir, "kalshi"), Sweep{Time: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if why := m.blocked(); why != "" {
		t.Errorf("after resuming: %q", why)
	}
	if err := os.WriteFile(SweepPath(dir, "kalshi"), []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if m.blocked() == "" {
		t.Error("unreadable account records should block new trades")
	}
}

func TestRoundTripPct(t *testing.T) {
	f := config.FeeConfig{MakerPct: 1, TakerPct: 3, SlippagePct: .5}
	for _, c := range []struct {
		limit float64
		kind  string
		want  float64
	}{{100, ExitTarget, 2}, {100, ExitStop, 4.5}, {0, ExitTarget, 4.5}, {0, ExitReversal, 7}} {
		if got := (Idea{Limit: c.limit, ExitKind: c.kind}).RoundTripPct(f); got != c.want {
			t.Errorf("limit %v %s: %v, want %v", c.limit, c.kind, got, c.want)
		}
	}
}

func TestTrendCanBeTurnedOff(t *testing.T) {
	off := false
	cfg := &config.Config{}
	cfg.Monitor = config.MonitorConfig{Source: "test", Symbols: []string{"BTC/USD"}, TrendEnabled: &off}.WithDefaults()
	cfg.Monitor.Trail.Enabled = true
	feeds, err := market.New(cfg.Monitor)
	if err != nil {
		t.Fatal(err)
	}
	j, err := OpenJournal(t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range New(cfg, feeds, j).View().Symbols {
		if s.Strategy != StrategyTrail {
			t.Errorf("unexpected %s stream", s.Strategy)
		}
	}
}
