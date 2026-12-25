package monitor

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"trendtraderv2025/m/v2/config"
	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/strategy"
)

// A long limit at 100, stop 98, target 104: 0.1% must trade through to fill.
func pendingLong() *Idea {
	return &Idea{ID: 7, Symbol: "BTC/USD", Side: "long", Source: "kraken", Status: StatusPending, OpenedAt: t0, SignalBar: t0,
		Entry: 100, Limit: 100, Stop: 98, Target: 104, RiskReward: 2, ValidBars: 3, ExpiresAt: t0.Add(3 * time.Minute)}
}

func pendingShort() *Idea {
	return &Idea{ID: 8, Symbol: "BTC/USD", Side: "short", Source: "kraken", Status: StatusPending, OpenedAt: t0, SignalBar: t0,
		Entry: 100, Limit: 100, Stop: 102, Target: 96, RiskReward: 2, ValidBars: 3, ExpiresAt: t0.Add(3 * time.Minute)}
}

func limitEngine(idea *Idea) *Engine {
	e := testEngine(false, idea)
	e.cfg.Limit = &LimitRules{OffsetATR: 0.1, ValidBars: 3, FillBufferPct: 0.1}
	e.Update(market.Snapshot{Closed: []strategy.Bar{bar(0, 101, 102, 100, 101)}})
	return e
}

func kinds(evs []Event) []string {
	var out []string
	for _, ev := range evs {
		out = append(out, string(ev.Type)+":"+ev.Idea.Status)
	}
	return out
}

func same(a []string, b ...string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestLimitOrderNeverFillsWithoutPriceTradingThrough(t *testing.T) {
	tests := []struct {
		name string
		idea *Idea
		b    strategy.Bar
		want []string
		fill float64
	}{
		{"long above the limit", pendingLong(), bar(1, 101, 102, 100.5, 101), nil, 0},
		{"long only touches the limit", pendingLong(), bar(1, 101, 102, 100, 101), nil, 0},
		{"long inside the buffer", pendingLong(), bar(1, 101, 102, 99.95, 101), nil, 0},
		{"long trades through", pendingLong(), bar(1, 101, 102, 99.8, 101), []string{"fill:open"}, 100},
		{"long gaps below gets the better price", pendingLong(), bar(1, 99, 101, 98.5, 100), []string{"fill:open"}, 99},
		{"short below the limit", pendingShort(), bar(1, 99, 99.5, 98, 99), nil, 0},
		{"short only touches the limit", pendingShort(), bar(1, 99, 100, 98, 99), nil, 0},
		{"short trades through", pendingShort(), bar(1, 99, 100.2, 98, 99), []string{"fill:open"}, 100},
		{"short gaps above gets the better price", pendingShort(), bar(1, 101, 101.5, 99, 100), []string{"fill:open"}, 101},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := limitEngine(tt.idea)
			evs := e.Update(market.Snapshot{Closed: []strategy.Bar{tt.b}})
			if got := kinds(evs); !same(got, tt.want...) {
				t.Fatalf("events = %v, want %v", got, tt.want)
			}
			if tt.fill != 0 && evs[0].Idea.Entry != tt.fill {
				t.Errorf("filled at %v, want %v", evs[0].Idea.Entry, tt.fill)
			}
		})
	}
}

func TestSignalCandleCannotFillItsOwnOrder(t *testing.T) {
	e := testEngine(false, pendingLong())
	e.cfg.Limit = &LimitRules{FillBufferPct: 0.1}
	// The candle that produced the order dipped far below the limit before it was posted.
	if evs := e.Update(market.Snapshot{Closed: []strategy.Bar{bar(0, 101, 102, 90, 101)}}); len(evs) != 0 {
		t.Fatalf("events = %v", kinds(evs))
	}
	if e.open.Status != StatusPending {
		t.Fatalf("status = %s", e.open.Status)
	}
}

func TestOrderExpiresAfterValidBars(t *testing.T) {
	e := limitEngine(pendingLong())
	for m := 1; m <= 2; m++ {
		if evs := e.Update(market.Snapshot{Closed: []strategy.Bar{bar(m, 101, 102, 100.5, 101)}}); len(evs) != 0 {
			t.Fatalf("candle %d: %v", m, kinds(evs))
		}
	}
	evs := e.Update(market.Snapshot{Closed: []strategy.Bar{bar(3, 101, 102, 100.5, 101)}})
	if got := kinds(evs); !same(got, "close:missed") {
		t.Fatalf("events = %v", got)
	}
	if e.open != nil {
		t.Error("order should be gone")
	}
}

func TestFormingCandleFillsButDoesNotCountTowardExpiry(t *testing.T) {
	e := limitEngine(pendingLong())
	quiet := bar(1, 101, 102, 100.5, 101)
	for range 10 {
		if evs := e.Update(market.Snapshot{Forming: &quiet}); len(evs) != 0 {
			t.Fatal("a candle still forming must not expire an order")
		}
	}
	f := bar(1, 101, 102, 99.5, 100)
	evs := e.Update(market.Snapshot{Forming: &f})
	if got := kinds(evs); !same(got, "fill:open") {
		t.Fatalf("events = %v", got)
	}
	// When the same candle closes, the fill must not be reported again.
	if evs = e.Update(market.Snapshot{Closed: []strategy.Bar{f}}); len(evs) != 0 {
		t.Errorf("reported twice: %v", kinds(evs))
	}
}

func TestOrderCancelledIfTargetReachedFirst(t *testing.T) {
	e := limitEngine(pendingLong())
	evs := e.Update(market.Snapshot{Closed: []strategy.Bar{bar(1, 101, 104.5, 100.5, 104)}})
	if got := kinds(evs); !same(got, "close:missed") {
		t.Fatalf("events = %v", got)
	}
}

func TestFillCandleCanStopButCannotReachTarget(t *testing.T) {
	t.Run("target in the fill candle is not credited", func(t *testing.T) {
		e := limitEngine(pendingLong())
		evs := e.Update(market.Snapshot{Closed: []strategy.Bar{bar(1, 101, 105, 99.5, 103)}})
		if got := kinds(evs); !same(got, "fill:open") {
			t.Fatalf("events = %v", got)
		}
		evs = e.Update(market.Snapshot{Closed: []strategy.Bar{bar(2, 103, 105, 102, 104)}})
		if got := kinds(evs); !same(got, "close:closed") || evs[0].Idea.ExitKind != ExitTarget {
			t.Fatalf("the next candle should reach the target: %v", got)
		}
	})
	t.Run("stop in the fill candle counts", func(t *testing.T) {
		e := limitEngine(pendingLong())
		evs := e.Update(market.Snapshot{Closed: []strategy.Bar{bar(1, 101, 101, 97, 97.5)}})
		if got := kinds(evs); !same(got, "fill:open", "close:closed") {
			t.Fatalf("events = %v", got)
		}
		if r := evs[1].Idea.ResultR; math.Abs(r+1) > 1e-9 {
			t.Errorf("R = %v, want -1", r)
		}
	})
}

func TestTargetMustBeTradedThrough(t *testing.T) {
	e := limitEngine(pendingLong())
	e.Update(market.Snapshot{Closed: []strategy.Bar{bar(1, 101, 102, 99.5, 101)}})
	if evs := e.Update(market.Snapshot{Closed: []strategy.Bar{bar(2, 102, 104.05, 101, 103)}}); len(evs) != 0 {
		t.Fatalf("touching the target is not a fill: %v", kinds(evs))
	}
	evs := e.Update(market.Snapshot{Closed: []strategy.Bar{bar(3, 103, 104.2, 102, 104)}})
	if got := kinds(evs); !same(got, "close:closed") {
		t.Fatalf("events = %v", got)
	}
}

func TestGapFillUpdatesRiskReward(t *testing.T) {
	e := limitEngine(pendingLong())
	evs := e.Update(market.Snapshot{Closed: []strategy.Bar{bar(1, 99, 100, 98.5, 99.5)}})
	if got := evs[0].Idea.RiskReward; math.Abs(got-5) > 1e-9 { // (104-99)/(99-98)
		t.Errorf("R:R = %v, want 5", got)
	}
}

func TestPendingOrderSurvivesRestart(t *testing.T) {
	// Offline while the order filled and hit its target: both get filled in.
	e := testEngine(false, pendingLong())
	e.cfg.Limit = &LimitRules{FillBufferPct: 0.1}
	evs := e.Update(market.Snapshot{Closed: []strategy.Bar{
		bar(0, 101, 102, 100, 101), bar(1, 101, 102, 99.5, 101), bar(2, 102, 105, 101, 104),
	}})
	if got := kinds(evs); !same(got, "fill:open", "close:closed") || evs[1].Idea.ExitKind != ExitTarget {
		t.Fatalf("events = %v", got)
	}
}

// Replays real candles: orders only fill inside the range of a later candle.
func TestLimitReplayOnRealCandles(t *testing.T) {
	bars := loadSOXL(t)
	e := testEngine(false, nil)
	e.cfg.Limit = &LimitRules{OffsetATR: 0.1, ValidBars: 3, FillBufferPct: 0.02}
	e.Update(market.Snapshot{Closed: bars[:70]})
	byTime := map[time.Time]strategy.Bar{}
	for _, b := range bars {
		byTime[b.Time] = b
	}
	posted, filled, missed := 0, 0, 0
	for i := 70; i < len(bars); i++ {
		for _, ev := range e.Update(market.Snapshot{Closed: bars[i : i+1]}) {
			d := ev.Idea
			switch {
			case ev.Type == EventOpen:
				posted++
				if d.Status != StatusPending {
					t.Fatalf("entries must start as limit orders: %+v", d)
				}
				if (d.Side == "long" && d.Limit >= bars[i].Close) || (d.Side == "short" && d.Limit <= bars[i].Close) {
					t.Fatalf("limit should be better than the signal close %v: %+v", bars[i].Close, d)
				}
			case ev.Type == EventFill:
				filled++
				c := byTime[d.FillBar]
				if !d.FillBar.After(d.SignalBar) {
					t.Fatalf("filled at or before its signal: %+v", d)
				}
				if d.Entry > c.High || d.Entry < c.Low {
					t.Fatalf("fill %v outside the candle %+v", d.Entry, c)
				}
			case d.Status == StatusMissed:
				missed++
			}
		}
	}
	if posted == 0 || filled == 0 {
		t.Fatalf("posted=%d filled=%d", posted, filled)
	}
	t.Logf("replay: %d orders, %d filled, %d not filled", posted, filled, missed)
}

func TestSwingEnginePostsOrderAndNeverReverses(t *testing.T) {
	p := strategy.DefaultBreakoutRetest()
	p.PivotLeft, p.PivotRight = 2, 2
	bars := make([]strategy.Bar, 40)
	for i := range bars {
		bars[i] = bar(i*60, 100, 100.5, 99.5, 100)
		bars[i].Volume = 100
	}
	for i, h := range map[int]float64{25: 104, 26: 107, 27: 110, 28: 107, 29: 104} {
		bars[i].High, bars[i].Close, bars[i].Open = h, h-1, h-2
	}
	for i := 30; i < 40; i++ {
		bars[i].Open, bars[i].High, bars[i].Low, bars[i].Close = 105, 106, 104, 105
	}
	e := testEngine(false, nil)
	e.cfg.Interval = time.Hour
	e.cfg.Swing, e.cfg.Strategy, e.cfg.Timeframe = &p, StrategySwing, "1h"
	e.cfg.Limit = &LimitRules{FillBufferPct: 0.02}
	e.Update(market.Snapshot{Closed: bars})

	next := func(m int, o, h, l, c, v float64) []Event {
		b := bar(m*60, o, h, l, c)
		b.Volume = v
		return e.Update(market.Snapshot{Closed: []strategy.Bar{b}})
	}
	evs := next(40, 106, 114, 105.5, 113, 500)
	if got := kinds(evs); !same(got, "open:pending") {
		t.Fatalf("the breakout close should post an order: %v", got)
	}
	order := evs[0].Idea
	if order.Strategy != StrategySwing || order.Timeframe != "1h" || order.Setup() != "Swing 1h" || order.Limit <= 110 {
		t.Errorf("order = %+v", order)
	}
	if got := kinds(next(41, 113, 114, 111, 112, 100)); len(got) != 0 {
		t.Fatalf("above the limit: %v", got)
	}
	if got := kinds(next(42, 112, 113, order.Limit-0.5, 112.5, 100)); !same(got, "fill:open") {
		t.Fatalf("the retest should fill it: %v", got)
	}
	if e.position() != "long" {
		t.Errorf("position = %s", e.position())
	}
}

func TestOldJournalEntriesStillLoad(t *testing.T) {
	// The format written before strategies and limit orders existed.
	dir := t.TempDir()
	logPath, _ := JournalPaths(dir, "test")
	old := `{"event":"close","idea":{"id":1,"symbol":"BTC/USD","side":"long","source":"test","test":true,"status":"closed","openedAt":"2026-12-23T23:14:00-05:00","signalBar":"2026-12-23T23:13:57-05:00","entry":100,"stop":98,"target":104,"riskReward":2,"confidence":0.5,"reason":"x","closedAt":"2026-12-23T23:15:00-05:00","exit":104,"exitKind":"target","resultR":2,"resultPct":4}}` + "\n"
	if err := os.WriteFile(logPath, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	j, err := OpenJournal(dir, "test")
	if err != nil {
		t.Fatal(err)
	}
	i := j.Ideas()[0]
	if i.StrategyName() != StrategyTrend || !i.WasFilled() || i.EntryBar() != i.SignalBar || ComputeStats(j.Ideas()).TotalR != 2 {
		t.Errorf("%+v", i)
	}
}

func TestMonitorRunsEveryStrategyAndTimeframe(t *testing.T) {
	j, _ := OpenJournal(t.TempDir(), "test")
	cfg := &config.Config{}
	cfg.Monitor = config.MonitorConfig{Source: "test", Symbols: []string{"BTC/USD", "ETH/USD"}}.WithDefaults()
	cfg.Monitor.Swing.Enabled = true
	feeds, err := market.New(cfg.Monitor)
	if err != nil {
		t.Fatal(err)
	}
	m := New(cfg, feeds, j)
	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()
	m.Run(ctx)
	v := m.View()
	if len(v.Symbols) != 6 {
		t.Fatalf("want 2 trend + 4 swing charts, got %d", len(v.Symbols))
	}
	keys := map[string]bool{}
	for _, s := range v.Symbols {
		if keys[s.Key] {
			t.Errorf("duplicate chart %s", s.Key)
		}
		keys[s.Key] = true
		if len(s.Bars) < 30 {
			t.Errorf("%s has %d candles", s.Key, len(s.Bars))
		}
	}
}

func TestChartLoadsAnyTimeframeWithoutAStrategy(t *testing.T) {
	j, _ := OpenJournal(t.TempDir(), "test")
	cfg := &config.Config{}
	cfg.Monitor = config.MonitorConfig{Source: "test", Symbols: []string{"BTC/USD"}}.WithDefaults()
	feeds, err := market.New(cfg.Monitor)
	if err != nil {
		t.Fatal(err)
	}
	m := New(cfg, feeds, j)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { m.Run(ctx); close(done) }()

	load := func(tf string) *ChartData {
		m.Watch("BTC/USD", tf)
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if c := m.View().Chart; c != nil && c.Timeframe == tf && c.Loaded {
				return c
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("%s never loaded", tf)
		return nil
	}
	for _, tf := range []string{"1d", "5m", "12h", "5s"} {
		if c := load(tf); len(c.Bars) < 30 {
			t.Errorf("%s: only %d candles", tf, len(c.Bars))
		}
	}
	// A timeframe a strategy already reads needs nothing extra.
	m.Watch("BTC/USD", "1m")
	if c := m.View().Chart; c != nil {
		t.Errorf("should reuse the strategy's candles: %+v", c.Timeframe)
	}
	// Nothing the chart does may create a trade idea or touch a strategy.
	for _, s := range m.View().Symbols {
		if s.Timeframe != "1m" {
			t.Errorf("viewing a chart changed a strategy's timeframe: %s", s.Timeframe)
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not stop")
	}
}

// swingScript feeds a breakout, then a retest, one candle per poll. Its first poll ends
// just before the breakout, because history never creates orders.
type swingScript struct {
	mu   sync.Mutex
	bars []strategy.Bar
	step int
}

func (s *swingScript) Name() string             { return "Script" }
func (s *swingScript) Simulated() bool          { return false }
func (s *swingScript) Interval() time.Duration  { return time.Hour }
func (s *swingScript) PollEvery() time.Duration { return 5 * time.Millisecond }
func (s *swingScript) Fetch(context.Context, string) (market.Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.step < len(s.bars) {
		s.step++
	}
	return market.Snapshot{Closed: s.bars[:s.step], Last: s.bars[s.step-1].Close}, nil
}

type idleFeed struct{}

func (idleFeed) Name() string             { return "Idle" }
func (idleFeed) Simulated() bool          { return false }
func (idleFeed) Interval() time.Duration  { return time.Hour }
func (idleFeed) PollEvery() time.Duration { return time.Hour }
func (idleFeed) Fetch(context.Context, string) (market.Snapshot, error) {
	return market.Snapshot{}, nil
}

// A breakout travels the whole way: feed, swing engine, journal, CSV and screen data.
func TestSwingOrderThroughTheWholeMonitor(t *testing.T) {
	bars := make([]strategy.Bar, 0, 60)
	for i := range 40 {
		b := bar(i*60, 100, 100.5, 99.5, 100)
		b.Volume = 100
		bars = append(bars, b)
	}
	// Resistance at 110, formed well before the breakout.
	for i, h := range map[int]float64{22: 104, 23: 106, 24: 108, 25: 110, 26: 108, 27: 106, 28: 104, 29: 103, 30: 102} {
		bars[i].High, bars[i].Close, bars[i].Open = h, h-1, h-2
	}
	for i := 31; i < 40; i++ {
		bars[i].Open, bars[i].High, bars[i].Low, bars[i].Close = 105, 106, 104, 105
	}
	extra := func(m int, o, h, l, c, v float64) {
		b := bar(m*60, o, h, l, c)
		b.Volume = v
		bars = append(bars, b)
	}
	extra(40, 106, 114, 105.5, 113, 500) // breakout on volume
	extra(41, 113, 114, 111, 112, 100)   // above the limit
	extra(42, 112, 113, 109.5, 112, 100) // retest fills it
	extra(43, 112, 113, 111, 112, 100)
	extra(44, 112, 130, 111, 129, 100) // target

	dir := t.TempDir()
	j, _ := OpenJournal(dir, "kraken")
	cfg := &config.Config{}
	cfg.Monitor = config.MonitorConfig{Source: "kraken", Symbols: []string{"BTC/USD"}}.WithDefaults()
	cfg.Monitor.Swing.Enabled = true
	cfg.Monitor.Swing.Timeframes = []string{"1h"}
	cfg.Monitor.Swing.MinVolumeRatio = 1.2
	m := New(cfg, market.Set{Trend: idleFeed{}, Swing: map[string]market.Feed{"1h": &swingScript{bars: bars, step: 39}}}, j)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { m.Run(ctx); close(done) }()

	var seen []string
	deadline := time.After(5 * time.Second)
loop:
	for {
		select {
		case ev := <-m.Events():
			seen = append(seen, string(ev.Type)+":"+ev.Idea.Status)
			if ev.Idea.Status == StatusClosed {
				break loop
			}
		case <-deadline:
			t.Fatalf("stalled after %v", seen)
		}
	}
	cancel()
	<-done
	if !same(seen, "open:pending", "fill:open", "close:closed") {
		t.Fatalf("events = %v", seen)
	}
	ideas := m.View().Ideas
	if len(ideas) != 1 || ideas[0].Setup() != "Swing 1h" || ideas[0].ExitKind != ExitTarget || ideas[0].ResultR <= 0 {
		t.Fatalf("ideas = %+v", ideas)
	}
	csv, err := os.ReadFile(filepath.Join(dir, "kraken.csv"))
	if err != nil || !strings.Contains(string(csv), "swing") {
		t.Errorf("csv: %v %s", err, csv)
	}
}

func TestScheduledTestOrdersCoverSwing(t *testing.T) {
	bars := loadSOXL(t)
	p := strategy.DefaultBreakoutRetest()
	e := testEngine(true, nil)
	e.cfg.Swing, e.cfg.Strategy, e.cfg.Timeframe = &p, StrategySwing, "1h"
	e.cfg.Limit = &LimitRules{FillBufferPct: 0.02}
	e.Update(market.Snapshot{Closed: bars})
	ev, ok := e.Inject()
	if !ok || ev.Idea.Status != StatusPending || !ev.Idea.Test {
		t.Fatalf("%+v %v", ev, ok)
	}
	i := ev.Idea
	if !((i.Side == "long" && i.Stop < i.Limit && i.Limit < i.Target) || (i.Side == "short" && i.Target < i.Limit && i.Limit < i.Stop)) {
		t.Errorf("levels out of order: %+v", i)
	}
	live := testEngine(false, nil)
	live.cfg.Swing = &p
	live.Update(market.Snapshot{Closed: bars})
	if _, ok := live.Inject(); ok {
		t.Error("test orders must never appear on a live feed")
	}
}

func trailEngine(resume *Idea) *Engine {
	p := strategy.DefaultTrail()
	e := testEngine(false, resume)
	e.cfg.Trail, e.cfg.Strategy, e.cfg.Timeframe = &p, StrategyTrail, "1d"
	e.cfg.Interval = 24 * time.Hour
	e.cfg.CooldownBars = 0
	e.cfg.Limit = &LimitRules{FillBufferPct: 0.02}
	return e
}

func flatHistory(n int) []strategy.Bar {
	out := make([]strategy.Bar, n)
	for i := range out {
		out[i] = bar(i*1440, 100, 101, 99, 100)
	}
	return out
}

func day(n int, o, h, l, c float64) strategy.Bar { return bar(n*1440, o, h, l, c) }

func TestTrailFullLifecycle(t *testing.T) {
	e := trailEngine(nil)
	e.Update(market.Snapshot{Closed: flatHistory(40)})

	// Breakout: a limit order with no target.
	evs := e.Update(market.Snapshot{Closed: []strategy.Bar{day(40, 100, 108, 100, 107)}})
	if got := kinds(evs); !same(got, "open:pending") {
		t.Fatalf("breakout: %v", got)
	}
	o := evs[0].Idea
	if o.Target != 0 || !o.Trailing() || o.Limit >= 107 || o.Stop >= o.Limit || o.InitialStop != o.Stop || o.Setup() != "Trail 1d" {
		t.Fatalf("order = %+v", o)
	}
	initial := o.Stop

	// Filled by a pullback. The stop can't move on the candle it filled in.
	evs = e.Update(market.Snapshot{Closed: []strategy.Bar{day(41, 107, 107, o.Limit-0.5, 106)}})
	if got := kinds(evs); !same(got, "fill:open") {
		t.Fatalf("fill: %v", got)
	}
	entry := evs[0].Idea.Entry

	// A big move up reaches well beyond any target, yet nothing exits: the stop just rises.
	evs = e.Update(market.Snapshot{Closed: []strategy.Bar{day(42, 106, 140, 106, 139)}})
	if got := kinds(evs); !same(got, "stop:open") {
		t.Fatalf("up move: %v", got)
	}
	raised := evs[0].Idea.Stop
	if raised <= initial || evs[0].Idea.StopMovedAt.IsZero() {
		t.Fatalf("stop should rise: %v -> %v", initial, raised)
	}

	// A lower close can't lower the stop.
	evs = e.Update(market.Snapshot{Closed: []strategy.Bar{day(43, 139, 139, raised+0.5, raised+1)}})
	if got := kinds(evs); len(got) != 0 {
		t.Fatalf("lower close: %v", got)
	}
	if e.open.Stop < raised {
		t.Errorf("the stop fell: %v -> %v", raised, e.open.Stop)
	}

	// The stop ends it, and R is measured from the ORIGINAL stop, not the raised one.
	evs = e.Update(market.Snapshot{Closed: []strategy.Bar{day(44, raised+1, raised+1, raised-1, raised-0.5)}})
	if got := kinds(evs); !same(got, "close:closed") {
		t.Fatalf("stop out: %v", got)
	}
	d := evs[0].Idea
	want := (raised - entry) / (entry - initial)
	if d.ExitKind != ExitStop || d.Exit != raised || math.Abs(d.ResultR-want) > 1e-9 || d.ResultR <= 0 {
		t.Errorf("R = %v, want %v: %+v", d.ResultR, want, d)
	}
	if d.ExitReason != "trailing stop hit" {
		t.Errorf("reason = %q", d.ExitReason)
	}
}

func openTrail() *Idea {
	return &Idea{ID: 9, Symbol: "BTC/USD", Side: "long", Source: "kraken", Strategy: StrategyTrail, Timeframe: "1d", Status: StatusOpen,
		OpenedAt: t0, SignalBar: day(40, 0, 0, 0, 0).Time, FillBar: day(41, 0, 0, 0, 0).Time, FilledAt: day(42, 0, 0, 0, 0).Time,
		TrailBar: day(45, 0, 0, 0, 0).Time, Entry: 100, Limit: 100, Stop: 120, InitialStop: 90, Peak: 130, StopMovedAt: day(46, 0, 0, 0, 0).Time}
}

func TestRestartDoesNotJudgeOldCandlesAgainstARaisedStop(t *testing.T) {
	hist := flatHistory(41)
	hist = append(hist, day(41, 100, 102, 99, 101), day(42, 101, 110, 101, 109), day(43, 109, 125, 108, 124), day(44, 124, 131, 118, 130), day(45, 130, 131, 125, 128))
	// Every candle through 44 trades below the raised stop of 120. None of them count.
	e := trailEngine(openTrail())
	evs := e.Update(market.Snapshot{Closed: hist})
	if len(evs) != 0 || e.open == nil || e.open.Stop != 120 {
		t.Fatalf("false stop on restart: %v", kinds(evs))
	}
	// A candle closed while offline, after the last one applied, does count.
	e = trailEngine(openTrail())
	evs = e.Update(market.Snapshot{Closed: append(hist, day(46, 128, 129, 115, 116))})
	if got := kinds(evs); !same(got, "close:closed") || evs[0].Idea.Exit != 120 {
		t.Fatalf("missed stop while offline: %v", got)
	}
}

func TestRestartIgnoresCandlesBeforeAFill(t *testing.T) {
	// Filled on candle 5. Candle 2 went below the stop, before there was a position.
	i := pendingLong()
	i.Status, i.FillBar, i.FilledAt = StatusOpen, bar(5, 0, 0, 0, 0).Time, bar(6, 0, 0, 0, 0).Time
	e := testEngine(false, i)
	e.cfg.Limit = &LimitRules{FillBufferPct: 0.02}
	evs := e.Update(market.Snapshot{Closed: []strategy.Bar{
		bar(0, 101, 102, 100, 101), bar(1, 101, 102, 100.5, 101), bar(2, 101, 102, 90, 101),
		bar(3, 101, 102, 100.5, 101), bar(4, 101, 102, 100.5, 101), bar(5, 101, 102, 99.5, 101), bar(6, 101, 102, 100.5, 101),
	}})
	if len(evs) != 0 || e.open == nil {
		t.Fatalf("a candle before the fill stopped it out: %v", kinds(evs))
	}
}

func TestTrailExpiresAndInjects(t *testing.T) {
	e := trailEngine(nil)
	e.Update(market.Snapshot{Closed: flatHistory(40)})
	e.Update(market.Snapshot{Closed: []strategy.Bar{day(40, 100, 130, 100, 129)}})
	var last []Event
	for n := 41; n < 46; n++ { // stays well above the limit
		last = e.Update(market.Snapshot{Closed: []strategy.Bar{day(n, 129, 130, 128, 129)}})
	}
	if got := kinds(last); !same(got, "close:missed") {
		t.Fatalf("should expire after 5 candles: %v", got)
	}
	if _, ok := e.Inject(); ok {
		t.Error("no test orders on a live feed")
	}
	sim := trailEngine(nil)
	sim.cfg.Test = true
	sim.Update(market.Snapshot{Closed: flatHistory(70)})
	ev, ok := sim.Inject()
	if !ok || !ev.Idea.Trailing() || ev.Idea.Target != 0 {
		t.Fatalf("%+v %v", ev, ok)
	}
}

func TestTrailConfigSwitch(t *testing.T) {
	build := func(enabled bool) int {
		j, _ := OpenJournal(t.TempDir(), "test")
		cfg := &config.Config{}
		cfg.Monitor = config.MonitorConfig{Source: "test", Symbols: []string{"BTC/USD"}}.WithDefaults()
		cfg.Monitor.Trail.Enabled = enabled
		feeds, err := market.New(cfg.Monitor)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, s := range New(cfg, feeds, j).View().Symbols {
			if s.Strategy == StrategyTrail {
				n++
			}
		}
		return n
	}
	if n := build(false); n != 0 {
		t.Errorf("disabled: %d trail charts", n)
	}
	if n := build(true); n != 1 {
		t.Errorf("enabled: %d trail charts", n)
	}
}
