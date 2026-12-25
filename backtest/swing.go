package backtest

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"trendtraderv2025/m/v2/config"
	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/monitor"
	"trendtraderv2025/m/v2/strategy"
)

// swingCostPct is the round-trip cost assumed for the "after costs" column: fees plus
// slippage, as a percent of the entry price.
const swingCostPct = 0.10

// segmentBreakJump is the overnight price move treated as a break in the data. Cached
// years were adjusted for splits differently, so a jump between them is not a real
// move. A few real moves also get treated this way, which only loses a little data.
const segmentBreakJump = 0.40

// BacktestSwing replays cached 1-minute candles, combined into each swing timeframe,
// through the same engine the live monitor uses. It only reads from data/.
func BacktestSwing(cfg *config.Config) error {
	mc := cfg.Monitor.WithDefaults()
	symbol := cfg.TradeSymbol
	minutes, err := loadMinuteBars(symbol)
	if err != nil {
		return err
	}
	if len(minutes) == 0 {
		return fmt.Errorf("no cached candles found for %s under data/", symbol)
	}
	params := monitor.SwingParamsFromConfig(mc.Swing)
	fmt.Printf("Swing breakout-and-retest backtest: %s, %s to %s (%d one-minute candles)\n",
		symbol, minutes[0].Time.Format("2006-01-02"), minutes[len(minutes)-1].Time.Format("2006-01-02"), len(minutes))
	fmt.Printf("Settings: R:R %.1f to %.1f, limit order open for %d candles, breakout volume at least %.1fx average\n",
		params.MinRR, params.MaxRR, params.RetestWindowBars, params.MinVolumeRatio)
	fmt.Printf("An order fills only if price trades %.2f%% through its limit.\n", mc.Limit.FillBufferPct)
	fmt.Printf("US market hours only, so overnight gaps are included. \"After costs\" assumes %.2f%% per round trip.\n", swingCostPct)

	for _, label := range mc.Swing.Timeframes {
		tf, ok := sessionMinutes(label)
		if !ok {
			fmt.Printf("\n=== %s candles ===\nSkipped: this timeframe can't be built from the cached data.\n", label)
			continue
		}
		ideas, orders := RunSwingReplay(minutes, tf, params, mc, mc.Swing.CooldownBars)
		printSwingReport(label, ideas, orders)
	}
	fmt.Println("\nPast results on one leveraged ETF. They ignore taxes and do not predict crypto or future results.")
	return nil
}

// sessionMinutes converts a timeframe for cached market-hours data, which holds 1-minute
// candles for a 6.5-hour session. Nothing shorter than a minute exists, and anything
// from 8h up can only be one candle per day.
func sessionMinutes(tf string) (int, bool) {
	d, ok := market.TimeframeDuration(tf)
	if !ok || d < time.Minute {
		return 0, false
	}
	return min(int(d.Minutes()), 390), true
}

// RunSwingReplay returns the finished trades from replaying one timeframe, and how
// many limit orders were posted.
func RunSwingReplay(minutes []strategy.Bar, tf int, params strategy.BreakoutRetestParams, mc config.MonitorConfig, cooldown int) ([]monitor.Idea, int) {
	var ideas []monitor.Idea
	orders := 0
	rules := &monitor.LimitRules{ValidBars: params.RetestWindowBars, FillBufferPct: mc.Limit.FillBufferPct}
	for _, seg := range splitSegments(sessionBars(minutes, tf)) {
		if len(seg) < params.WarmupBars() {
			continue
		}
		nextID := orders
		p := params
		engine := monitor.NewEngine(monitor.EngineConfig{
			Symbol: "backtest", Source: "backtest", Interval: time.Duration(tf) * time.Minute,
			Strategy: monitor.StrategySwing, Swing: &p, Limit: rules, CooldownBars: cooldown,
			NextID: func() int { nextID++; return nextID },
		}, nil)
		engine.Update(market.Snapshot{Closed: seg[:params.WarmupBars()]})
		for i := params.WarmupBars(); i < len(seg); i++ {
			for _, ev := range engine.Update(market.Snapshot{Closed: seg[i : i+1]}) {
				switch {
				case ev.Type == monitor.EventOpen:
					orders++
				case ev.Type == monitor.EventClose && ev.Idea.Status == monitor.StatusClosed:
					ideas = append(ideas, ev.Idea)
				}
			}
		}
	}
	return ideas, orders
}

// LoadMinuteBars reads every cached candle for a symbol.
func LoadMinuteBars(symbol string) ([]strategy.Bar, error) { return loadMinuteBars(symbol) }

// loadMinuteBars reads every cached day for the symbol. A candle may be in more than one
// file; the newest folder wins. Dates come from the candles, not the file names.
func loadMinuteBars(symbol string) ([]strategy.Bar, error) {
	eastern, err := time.LoadLocation("America/New_York")
	if err != nil {
		return nil, err
	}
	dirs, _ := filepath.Glob(filepath.Join("data", "old_"+symbol+"*"))
	sort.Strings(dirs)
	dirs = append(dirs, filepath.Join("data", symbol))
	byTime := map[int64]strategy.Bar{}
	for _, dir := range dirs {
		files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
		for _, f := range files {
			raw, err := os.ReadFile(f)
			if err != nil {
				return nil, err
			}
			var rows []config.CachedBar
			if json.Unmarshal(raw, &rows) != nil {
				continue // not a candle file
			}
			for _, r := range rows {
				clean := strings.TrimSpace(strings.TrimSuffix(r.Date, "US/Eastern"))
				t, err := time.ParseInLocation("20060102 15:04:05", clean, eastern)
				if err != nil || r.Close <= 0 {
					continue
				}
				byTime[t.Unix()] = strategy.Bar{Time: t, Open: r.Open, High: r.High, Low: r.Low, Close: r.Close, Volume: r.Volume}
			}
		}
	}
	out := make([]strategy.Bar, 0, len(byTime))
	for _, b := range byTime {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time.Before(out[j].Time) })
	return out, nil
}

// sessionBars combines market-hours minutes into candles of tf minutes, counted from
// each day's 09:30 open. The last candle of a day can be shorter.
func sessionBars(minutes []strategy.Bar, tf int) []strategy.Bar {
	var out []strategy.Bar
	var lastKey int64 = -1
	for _, m := range minutes {
		mins := m.Time.Hour()*60 + m.Time.Minute() - (9*60 + 30)
		if mins < 0 || mins >= 390 {
			continue
		}
		bucket := mins / tf
		open := time.Date(m.Time.Year(), m.Time.Month(), m.Time.Day(), 9, 30, 0, 0, m.Time.Location()).Add(time.Duration(bucket*tf) * time.Minute)
		if key := open.Unix(); key != lastKey {
			lastKey = key
			m.Time = open
			out = append(out, m)
			continue
		}
		c := &out[len(out)-1]
		c.High, c.Low = math.Max(c.High, m.High), math.Min(c.Low, m.Low)
		c.Close = m.Close
		c.Volume += m.Volume
	}
	return out
}

// splitSegments cuts the series wherever the price jumps enough between candles
// that it is more likely a change of split adjustment than a real move.
func splitSegments(bars []strategy.Bar) [][]strategy.Bar {
	var out [][]strategy.Bar
	start := 0
	for i := 1; i < len(bars); i++ {
		if move := bars[i].Open/bars[i-1].Close - 1; math.Abs(move) > segmentBreakJump {
			out = append(out, bars[start:i])
			start = i
		}
	}
	return append(out, bars[start:])
}

type swingYear struct {
	trades, wins, targets, stops int
	r, netR, peak, maxDD         float64
}

func (y *swingYear) add(i monitor.Idea) (net float64) {
	y.trades++
	if i.ResultR > 0 {
		y.wins++
	}
	switch i.ExitKind {
	case monitor.ExitTarget:
		y.targets++
	case monitor.ExitStop:
		y.stops++
	}
	net = i.ResultR
	if risk := i.RiskAmount(); risk > 0 {
		net -= i.Entry * swingCostPct / 100 / risk
	}
	y.r += i.ResultR
	y.netR += net
	y.peak = math.Max(y.peak, y.netR)
	y.maxDD = math.Max(y.maxDD, y.peak-y.netR)
	return net
}

func printSwingReport(label string, ideas []monitor.Idea, orders int) {
	sort.SliceStable(ideas, func(a, b int) bool { return ideas[a].ClosedAt.Before(ideas[b].ClosedAt) })
	fmt.Printf("\n=== %s candles ===\n", label)
	fmt.Printf("%d limit orders posted, %d filled and finished (%.0f%%)\n", orders, len(ideas), pct(len(ideas), orders))
	fmt.Printf("%-7s %7s %6s %7s %7s %9s %9s %9s\n", "YEAR", "TRADES", "WINS", "TARGET", "STOP", "R", "AFTER", "AVG/TRADE")
	years := map[int]*swingYear{}
	var all swingYear
	for _, i := range ideas {
		y := years[i.ClosedAt.Year()]
		if y == nil {
			y = &swingYear{}
			years[i.ClosedAt.Year()] = y
		}
		y.add(i)
		all.add(i)
	}
	keys := make([]int, 0, len(years))
	for k := range years {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	row := func(label string, y *swingYear) {
		fmt.Printf("%-7s %7d %5.0f%% %7d %7d %+8.1fR %+8.1fR %+8.2fR\n", label, y.trades, pct(y.wins, y.trades), y.targets, y.stops, y.r, y.netR, y.netR/math.Max(float64(y.trades), 1))
	}
	for _, k := range keys {
		row(fmt.Sprint(k), years[k])
	}
	row("ALL", &all)
	fmt.Printf("Largest drawdown after costs: %.1fR\n", all.maxDD)
}

func pct(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return float64(a) / float64(b) * 100
}

// BacktestTrail replays cached candles through the trailing-stop strategy, using the same
// engine as the live monitor, and compares the result with simply holding. It only
// reads from data/.
func BacktestTrail(cfg *config.Config) error {
	mc := cfg.Monitor.WithDefaults()
	symbol := cfg.TradeSymbol
	minutes, err := loadMinuteBars(symbol)
	if err != nil {
		return err
	}
	if len(minutes) == 0 {
		return fmt.Errorf("no cached candles found for %s under data/", symbol)
	}
	p := monitor.TrailParamsFromConfig(mc.Trail)
	fmt.Printf("Trailing-stop swing backtest: %s, %s to %s\n", symbol, minutes[0].Time.Format("2006-01-02"), minutes[len(minutes)-1].Time.Format("2006-01-02"))
	fmt.Printf("Settings: breakout of %d candles, limit %.1f ATR below the close for %d candles, stop %.1f ATR below the highest close\n",
		p.LookbackBars, p.LimitOffsetATR, p.ValidBars, p.TrailATR)
	fmt.Printf("Whole position per trade. \"After costs\" assumes %.2f%% per round trip. Cached data is missing some days.\n", swingCostPct)
	for _, label := range mc.Trail.Timeframes {
		tf, ok := sessionMinutes(label)
		if !ok {
			fmt.Printf("\n=== %s candles ===\nSkipped: this timeframe can't be built from the cached data.\n", label)
			continue
		}
		bars := sessionBars(minutes, tf)
		segments := splitSegments(bars)
		ideas, orders := RunTrailReplay(segments, tf, p, mc)
		fmt.Printf("\n=== %s candles ===\n%d limit orders posted, %d filled and finished (%.0f%%)\n", label, orders, len(ideas), pct(len(ideas), orders))
		fmt.Printf("%-10s %7s %6s %8s %7s %11s %8s\n", "PERIOD", "TRADES", "WINS", "HOLD", "AVG R", "AFTER COSTS", "HOLDING")
		for _, span := range [][2]int{{2016, 2020}, {2021, 2025}, {0, 9999}} {
			printTrailRow(ideas, segments, span[0], span[1])
		}
	}
	fmt.Println("\nPast results on one leveraged ETF, from few trades. They do not predict crypto or future results.")
	return nil
}

// RunTrailReplay returns the finished trades from replaying candle segments, and how
// many limit orders were posted.
func RunTrailReplay(segments [][]strategy.Bar, tf int, params strategy.TrailParams, mc config.MonitorConfig) ([]monitor.Idea, int) {
	const warmup = 101 // leaves indicators settled in every segment, whatever the settings
	var ideas []monitor.Idea
	orders := 0
	rules := &monitor.LimitRules{FillBufferPct: mc.Limit.FillBufferPct}
	for _, seg := range segments {
		if len(seg) < warmup {
			continue
		}
		nextID := orders
		p := params
		engine := monitor.NewEngine(monitor.EngineConfig{
			Symbol: "backtest", Source: "backtest", Interval: time.Duration(tf) * time.Minute,
			Strategy: monitor.StrategyTrail, Trail: &p, Limit: rules,
			NextID: func() int { nextID++; return nextID },
		}, nil)
		engine.Update(market.Snapshot{Closed: seg[:warmup]})
		for i := warmup; i < len(seg); i++ {
			for _, ev := range engine.Update(market.Snapshot{Closed: seg[i : i+1]}) {
				switch {
				case ev.Type == monitor.EventOpen:
					orders++
				case ev.Type == monitor.EventClose && ev.Idea.Status == monitor.StatusClosed:
					ideas = append(ideas, ev.Idea)
				}
			}
		}
	}
	return ideas, orders
}

func printTrailRow(ideas []monitor.Idea, segments [][]strategy.Bar, from, to int) {
	label := fmt.Sprintf("%d-%02d", from, to%100)
	if from == 0 {
		label = "ALL"
	}
	trades, wins := 0, 0
	equity, sumR, held := 1.0, 0.0, time.Duration(0)
	for _, i := range ideas {
		if y := i.ClosedAt.Year(); y < from || y > to {
			continue
		}
		trades++
		after := i.ResultPct - swingCostPct
		if after > 0 {
			wins++
		}
		equity *= 1 + after/100
		sumR += i.ResultR
		held += i.ClosedAt.Sub(i.FilledAt)
	}
	hold := 1.0
	for _, seg := range segments {
		first, last := -1, -1
		for n, b := range seg {
			if y := b.Time.Year(); y >= from && y <= to {
				if first < 0 {
					first = n
				}
				last = n
			}
		}
		if first >= 0 && last > first {
			hold *= seg[last].Close / seg[first].Close
		}
	}
	if trades == 0 {
		fmt.Printf("%-10s %7d %53s x%.2f\n", label, 0, "", hold)
		return
	}
	days := held.Hours() / 24 / float64(trades)
	fmt.Printf("%-10s %7d %5.0f%% %7.0fd %+7.2f %10s %8s\n", label, trades, pct(wins, trades), days, sumR/float64(trades), fmt.Sprintf("x%.2f", equity), fmt.Sprintf("x%.2f", hold))
}
