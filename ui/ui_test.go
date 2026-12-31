package ui

import (
	"strings"
	"testing"
	"time"

	"trendtraderv2025/m/v2/monitor"
	"trendtraderv2025/m/v2/strategy"

	"github.com/fatih/color"
)

var now = time.Date(2026, 12, 23, 15, 0, 0, 0, time.UTC)

func sampleView() monitor.View {
	bars := make([]strategy.Bar, 120)
	for i := range bars {
		p := 65000 + float64(i)*3
		bars[i] = strategy.Bar{Time: now.Add(time.Duration(i-120) * time.Minute), Open: p, High: p + 20, Low: p - 20, Close: p + 5}
	}
	open := monitor.Idea{ID: 3, Symbol: "BTC/USD", Side: "long", Status: monitor.StatusOpen, OpenedAt: now.Add(-2 * time.Minute), SignalBar: now.Add(-3 * time.Minute), Entry: 65300, Stop: 65100, Target: 65700, RiskReward: 2, Reason: "enter lower-band rebound"}
	closed := monitor.Idea{ID: 1, Symbol: "BTC/USD", Side: "short", Status: monitor.StatusClosed, OpenedAt: now.Add(-30 * time.Minute), SignalBar: now.Add(-31 * time.Minute), ClosedAt: now.Add(-20 * time.Minute), Entry: 65200, Stop: 65400, Target: 64900, RiskReward: 1.5, Exit: 64900, ExitKind: monitor.ExitTarget, ResultR: 1.5, ResultPct: 0.46}
	void := monitor.Idea{ID: 2, Symbol: "ETH/USD", Side: "long", Status: monitor.StatusVoid, OpenedAt: now.Add(-25 * time.Minute), ClosedAt: now.Add(-15 * time.Minute), Entry: 3200, Stop: 3190, Target: 3220, RiskReward: 2, ExitKind: monitor.ExitVoid, ExitReason: "test session restarted"}
	return monitor.View{
		SourceName: "Kraken", CSVPath: "journal/kraken.csv",
		Ideas: []monitor.Idea{closed, void, open},
		Symbols: []monitor.SymbolView{
			{Symbol: "BTC/USD", Timeframe: "1m", Interval: time.Minute, Last: 65400, Bars: bars, Open: &open, LastUpdate: now, HasEval: true, Eval: strategy.Evaluation{Bias: "long", ATR: 40}},
			{Symbol: "ETH/USD", Timeframe: "1m", Interval: time.Minute, Err: "HTTP 503", LastUpdate: now.Add(-time.Minute)},
		},
	}
}

func TestFrameFitsEveryWindowSize(t *testing.T) {
	color.NoColor = true
	v := sampleView()
	for _, screen := range []Screen{ScreenLive, ScreenHistory, ScreenHelp} {
		for _, size := range [][2]int{{80, 24}, {100, 30}, {124, 40}, {200, 60}, {60, 12}, {40, 5}} {
			for _, desk := range []bool{false, true} {
				lines := Frame(v, State{Screen: screen, Desk: desk}, size[0], size[1], now)
				if len(lines) > size[1] {
					t.Errorf("screen %d at %v: %d lines overflow", screen, size, len(lines))
				}
				for _, l := range lines {
					if visibleLen(l) > size[0] {
						t.Errorf("screen %d at %v: wide line: %q", screen, size, l)
					}
				}
			}
		}
	}
}

func TestLiveScreenShowsTheTradePlan(t *testing.T) {
	color.NoColor = true
	text := strings.Join(Frame(sampleView(), State{}, 120, 40, now), "\n")
	for _, want := range []string{"#3", "▲ LONG", "Entry 65,300.00", "Stop 65,100.00", "Target 65,700.00", "R:R 1:2.00", "+0.50R", "Take profit", "feed problem", "HTTP 503", "LIVE", "no orders"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
}

func TestPanelledPageShowsTheTradePlan(t *testing.T) {
	color.NoColor = true
	text := strings.Join(Frame(sampleView(), State{Desk: true}, 180, 48, now), "\n")
	for _, want := range []string{"#3", "▲ LONG", "entry 65,300.00", "stop 65,100.00", "target 65,700.00", "+0.50R", "HTTP 503", "LIVE", "POSITIONS", "WATCHLIST", "RISK", "TRADE HISTORY", "v classic view"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
}

func TestTestDataIsAlwaysLabelled(t *testing.T) {
	color.NoColor = true
	v := sampleView()
	v.Simulated = true
	text := strings.Join(Frame(v, State{}, 80, 24, now), "\n")
	if !strings.Contains(text, "TEST DATA") {
		t.Error("simulated data must be labelled")
	}
	if strings.Contains(text, " LIVE ") {
		t.Error("simulated data must not be labelled live")
	}
	ev := monitor.Event{Type: monitor.EventOpen, Idea: monitor.Idea{ID: 1, Test: true, Side: "long", Symbol: "X", Entry: 10, Stop: 9, Target: 12, RiskReward: 2, OpenedAt: now}}
	if !strings.Contains(EventCard(ev), "TEST DATA") {
		t.Error("simulated alerts must be labelled")
	}
}

func TestHistoryShowsEveryFieldBothLayouts(t *testing.T) {
	color.NoColor = true
	for _, w := range []int{80, 130} {
		text := strings.Join(HistoryRows(sampleView().Ideas, w, now), "\n")
		for _, want := range []string{"65,200.00", "65,400.00", "64,900.00", "1:1.50", "Take profit", "+1.50R", "Void"} {
			if !strings.Contains(text, want) {
				t.Errorf("width %d: missing %q in\n%s", w, want, text)
			}
		}
		if strings.Index(text, "#3") > strings.Index(text, "#1") {
			t.Errorf("width %d: newest should come first\n%s", w, text)
		}
	}
}

func TestEventCardHasAllLevels(t *testing.T) {
	color.NoColor = true
	i := monitor.Idea{ID: 5, Side: "short", Symbol: "ETH/USD", Entry: 3200, Stop: 3216, Target: 3168, RiskReward: 2, OpenedAt: now, Reason: "test", Confidence: 0.6}
	card := EventCard(monitor.Event{Type: monitor.EventOpen, Idea: i})
	for _, want := range []string{"#5", "SHORT", "3,200.00", "3,216.00", "3,168.00", "1:2.00", "(+1.00%)"} {
		if !strings.Contains(card, want) {
			t.Errorf("missing %q in\n%s", want, card)
		}
	}
}

func TestPastTradesKeepTheirPlan(t *testing.T) {
	color.NoColor = true
	for _, w := range []int{100, 130} {
		text := strings.Join(Frame(sampleView(), State{}, w, 45, now), "\n")
		for _, want := range []string{"PAST TRADES", "65,200.00", "65,400.00", "64,900.00", "1:1.50", "Take profit", "+1.50R"} {
			if !strings.Contains(text, want) {
				t.Errorf("width %d: missing %q in\n%s", w, want, text)
			}
		}
	}
}

func TestDiffFrameSendsOnlyChanges(t *testing.T) {
	a := []string{"one", "two", "three"}
	if got := diffFrame(a, a, false, 10); got != "" {
		t.Errorf("an identical frame must send nothing, got %q", got)
	}
	got := diffFrame(a, []string{"one", "TWO", "three"}, false, 10)
	if !strings.Contains(got, "\x1b[2;1HTWO") || strings.Contains(got, "one") || strings.Contains(got, "three") {
		t.Errorf("should send line 2 only: %q", got)
	}
	full := diffFrame(a, a, true, 10)
	for _, want := range []string{"one", "two", "three"} {
		if !strings.Contains(full, want) {
			t.Errorf("a full repaint should send everything: %q", full)
		}
	}
	if got := diffFrame(a, []string{"one"}, false, 10); !strings.Contains(got, "\x1b[2;1H\x1b[J") {
		t.Errorf("a shorter frame must clear what's left: %q", got)
	}
}

func TestFullHeightRepaintKeepsTheLastLine(t *testing.T) {
	got := diffFrame(nil, []string{"one", "two", "footer"}, true, 3)
	if strings.Contains(got, "\x1b[J") {
		t.Errorf("clearing past a full-height frame erases the footer: %q", got)
	}
}

func TestNarrowWindowStillShowsWholePlan(t *testing.T) {
	color.NoColor = true
	text := strings.Join(Frame(sampleView(), State{}, 80, 24, now), "\n")
	for _, want := range []string{"+0.50R", "65,400.00", "SL 65,100.00", "TP 65,700.00", "quit"} {
		if !strings.Contains(text, want) {
			t.Errorf("80x24 live: missing %q in\n%s", want, text)
		}
	}
	text = strings.Join(Frame(sampleView(), State{Screen: ScreenHistory}, 80, 24, now), "\n")
	for _, want := range []string{"65,200.00", "65,400.00", "64,900.00", "1:1.50", "12-23"} {
		if !strings.Contains(text, want) {
			t.Errorf("80x24 history: missing %q in\n%s", want, text)
		}
	}
}

func TestParseKeys(t *testing.T) {
	for name, tt := range map[string]struct{ in, want string }{
		"plain":           {"hq", "hq"},
		"up and down":     {"\x1b[A\x1b[B", "kj"},
		"app-mode arrows": {"\x1bOA", "k"},
		"lone esc":        {"\x1b", ""},
		"esc then key":    {"\x1bq", "q"},
		"other sequence":  {"\x1b[15~n", "n"},
		"ctrl-c":          {"\x03", "\x03"},
	} {
		if got := string(parseKeys([]byte(tt.in))); got != tt.want {
			t.Errorf("%s: got %q, want %q", name, got, tt.want)
		}
	}
}

func pendingView() monitor.View {
	v := sampleView()
	order := monitor.Idea{ID: 9, Symbol: "ETH/USD", Side: "short", Strategy: monitor.StrategyTrail, Timeframe: "4h", Status: monitor.StatusPending,
		OpenedAt: now.Add(-time.Minute), SignalBar: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour),
		Entry: 3200, Limit: 3200, Stop: 3250, Target: 3100, RiskReward: 2, ValidBars: 12, Reason: "broke below support"}
	missed := monitor.Idea{ID: 4, Symbol: "BTC/USD", Side: "long", Status: monitor.StatusMissed, OpenedAt: now.Add(-9 * time.Minute), ClosedAt: now.Add(-6 * time.Minute),
		Entry: 65000, Limit: 65000, Stop: 64800, Target: 65400, RiskReward: 2, ExitKind: monitor.ExitMissed, ExitReason: "expired: price never traded through the limit"}
	v.Symbols = append(v.Symbols, monitor.SymbolView{Key: "trail|ETH/USD|4h", Symbol: "ETH/USD", Strategy: monitor.StrategyTrail, Timeframe: "4h",
		Interval: 4 * time.Hour, Last: 3210, Open: &order, LastUpdate: now})
	v.Ideas = append(v.Ideas, missed, order)
	return v
}

func TestPendingOrderShowsEverythingNeededToPlaceIt(t *testing.T) {
	color.NoColor = true
	for w, wants := range map[int][]string{
		60:  {"LIMIT ORDERS WAITING (1)", "SELL LIMIT", "ETH", "3,200.00", "SL 3,250.00", "TP 3,100.00"},
		130: {"LIMIT ORDERS WAITING (1)", "SELL LIMIT", "ETH/USD", "3,200.00", "3,250.00", "3,100.00", "1:2.00", "good for", "Trail 4h"},
	} {
		text := strings.Join(Frame(pendingView(), State{}, w, 40, now), "\n")
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Errorf("width %d: missing %q in\n%s", w, want, text)
			}
		}
	}
}

func TestUnfilledOrdersAreInHistoryButNotScored(t *testing.T) {
	color.NoColor = true
	v := pendingView()
	text := strings.Join(HistoryRows(v.Ideas, 130, now), "\n")
	if !strings.Contains(text, "Not filled") || !strings.Contains(text, "Limit order") {
		t.Errorf("history should show unfilled and waiting orders:\n%s", text)
	}
	stats := strings.Join(statsBlock(v.Ideas), "\n")
	if !strings.Contains(stats, "1 finished") || !strings.Contains(stats, "1 waiting") || !strings.Contains(stats, "1 not filled") {
		t.Errorf("stats = %s", stats)
	}
	live := strings.Join(recentForTest(v), "\n")
	if strings.Contains(live, "Not filled") {
		t.Errorf("the past-trades panel should hold real trades only:\n%s", live)
	}
}

func recentForTest(v monitor.View) []string {
	return pastTrades(closedNewestFirst(v.Ideas), 5, 130, now)
}

func TestHistoryTableFitsItsWidth(t *testing.T) {
	color.NoColor = true
	for _, l := range HistoryRows(pendingView().Ideas, historyTableWidth, now) {
		if n := visibleLen(l); n > historyTableWidth {
			t.Errorf("%d wide: %q", n, l)
		}
	}
}

func TestOrderAndFillAlerts(t *testing.T) {
	color.NoColor = true
	i := pendingView().Ideas[len(pendingView().Ideas)-1]
	card := EventCard(monitor.Event{Type: monitor.EventOpen, Idea: i})
	for _, want := range []string{"NEW LIMIT ORDER", "SELL LIMIT", "3,200.00", "good until", "Stop", "Target", "Trail 4h"} {
		if !strings.Contains(card, want) {
			t.Errorf("order card missing %q:\n%s", want, card)
		}
	}
	i.Status, i.FilledAt = monitor.StatusOpen, now
	if card = EventCard(monitor.Event{Type: monitor.EventFill, Idea: i}); !strings.Contains(card, "LIMIT FILLED") {
		t.Errorf("fill card:\n%s", card)
	}
}

func TestChartFollowsChoicesAndAuto(t *testing.T) {
	v := pendingView()
	if sym, tf := resolveChart(v, State{}); sym != "ETH/USD" || tf != "4h" {
		t.Errorf("auto should follow the newest idea: %s %s", sym, tf)
	}
	if sym, tf := resolveChart(v, State{ChartTF: "12h"}); sym != "ETH/USD" || tf != "12h" {
		t.Errorf("a chosen timeframe should stay: %s %s", sym, tf)
	}
	if sym, tf := resolveChart(v, State{ChartSymbol: "BTC/USD"}); sym != "BTC/USD" || tf != "1m" {
		t.Errorf("a chosen symbol should follow its own idea: %s %s", sym, tf)
	}
}

func TestStepTimeframeStopsAtTheEnds(t *testing.T) {
	for _, tt := range []struct {
		cur  string
		step int
		want string
	}{{"1h", 1, "4h"}, {"1h", -1, "15m"}, {"5s", -1, "5s"}, {"1d", 1, "1d"}} {
		if got := stepTimeframe(tt.cur, tt.step); got != tt.want {
			t.Errorf("%s %+d = %s", tt.cur, tt.step, got)
		}
	}
}

func TestChartShowsTimeframesAndStates(t *testing.T) {
	color.NoColor = true
	v := sampleView()
	text := strings.Join(Frame(v, State{ChartSymbol: "BTC/USD", ChartTF: "12h"}, 120, 40, now), "\n")
	for _, want := range []string{"5s", "1m", "5m", "15m", "1h", "4h", "8h", "12h", "1d", "Loading 12h candles"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
	bars := v.Symbols[0].Bars
	v.Chart = &monitor.ChartData{Symbol: "BTC/USD", Timeframe: "12h", Interval: 12 * time.Hour, Bars: bars, Loaded: true, Last: 65400}
	text = strings.Join(Frame(v, State{ChartSymbol: "BTC/USD", ChartTF: "12h"}, 120, 40, now), "\n")
	if strings.Contains(text, "Loading") || !strings.Contains(text, "Target 65,700.00") {
		t.Errorf("levels of an open idea should show on any timeframe:\n%s", text)
	}
	v.Chart = &monitor.ChartData{Symbol: "BTC/USD", Timeframe: "5s", Err: "5s candles are not available from WEEX"}
	text = strings.Join(Frame(v, State{ChartSymbol: "BTC/USD", ChartTF: "5s"}, 120, 40, now), "\n")
	if !strings.Contains(text, "not available from WEEX") {
		t.Errorf("should explain why it can't show:\n%s", text)
	}
}

func trailView() monitor.View {
	v := sampleView()
	i := monitor.Idea{ID: 12, Symbol: "SOL/USD", Side: "long", Strategy: monitor.StrategyTrail, Timeframe: "1d", Status: monitor.StatusOpen,
		OpenedAt: now.Add(-72 * time.Hour), SignalBar: now.Add(-72 * time.Hour), FillBar: now.Add(-48 * time.Hour), FilledAt: now.Add(-48 * time.Hour),
		Entry: 150, Limit: 150, Stop: 160, InitialStop: 140, Peak: 175, StopMovedAt: now.Add(-time.Hour), Reason: "closed above the 20-candle high"}
	done := i
	done.OpenedAt, done.FilledAt = now.Add(-200*time.Hour), now.Add(-190*time.Hour)
	done.ID, done.Status, done.ClosedAt, done.Exit, done.ExitKind, done.ResultR, done.ResultPct = 11, monitor.StatusClosed, now.Add(-100*time.Hour), 170, monitor.ExitStop, 2, 13.3
	v.Symbols = append(v.Symbols, monitor.SymbolView{Key: "trail|SOL/USD|1d", Symbol: "SOL/USD", Strategy: monitor.StrategyTrail, Timeframe: "1d",
		Interval: 24 * time.Hour, Last: 172, Open: &i, LastUpdate: now})
	v.Ideas = append(v.Ideas, done, i)
	return v
}

func TestTrailingPositionOnScreen(t *testing.T) {
	color.NoColor = true
	for w, wants := range map[int][]string{
		60:  {"SL 160.00", "MOVE STOP", "+2.20R"},
		130: {"160.00", "no target", "open", "MOVE STOP", "Trail 1d", "+2.20R"},
	} {
		text := strings.Join(Frame(trailView(), State{}, w, 40, now), "\n")
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Errorf("width %d: missing %q in\n%s", w, want, text)
			}
		}
		if strings.Contains(text, "Target 0.00") || strings.Contains(text, "TP 0.00") || strings.Contains(text, "1:0.00") {
			t.Errorf("width %d: a trailing stop must not show a zero target:\n%s", w, text)
		}
	}
	hist := strings.Join(HistoryRows(trailView().Ideas, 130, now), "\n")
	if !strings.Contains(hist, "trailing") || strings.Contains(hist, " 0.00 ") {
		t.Errorf("history:\n%s", hist)
	}
	card := EventCard(monitor.Event{Type: monitor.EventStop, Idea: *trailView().Symbols[2].Open})
	if !strings.Contains(card, "MOVE STOP") || !strings.Contains(card, "160.00") {
		t.Errorf("card:\n%s", card)
	}
}

func TestPrice(t *testing.T) {
	for in, want := range map[float64]string{65012.4: "65,012.40", 1234567.891: "1,234,567.89", 150.5: "150.50", 5.12345: "5.1235", 0.5512: "0.55120", 0.0012345: "0.0012345", -1500: "-1,500.00", 0: "0.00"} {
		if got := Price(in); got != want {
			t.Errorf("Price(%v) = %s, want %s", in, got, want)
		}
	}
}

func TestTruncateKeepsColourCodesBalanced(t *testing.T) {
	color.NoColor = false
	defer func() { color.NoColor = true }()
	s := cBad.Sprint("hello world")
	got := truncate(s, 5)
	if visibleLen(got) != 5 || !strings.HasSuffix(got, "\x1b[0m") {
		t.Errorf("got %q", got)
	}
}
