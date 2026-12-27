package backtest

import (
	"fmt"
	"math"
	"time"

	"trendtraderv2025/m/v2/config"
	"trendtraderv2025/m/v2/history"
	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/monitor"
	"trendtraderv2025/m/v2/strategy"
)

// fewTrades is the count below which a result is flagged as too small to judge.
const fewTrades = 100

const recordedWarmup = 110 // settles the indicators of every strategy

// BacktestRecorded replays the candles saved by the recorder through the live engine, for
// each strategy on each timeframe, with exchange fees taken off.
func BacktestRecorded(cfg *config.Config) error {
	mc := cfg.Monitor.WithDefaults()
	if mc.Source == "test" {
		return fmt.Errorf("simulated prices are not recorded; add -source weex")
	}
	store := history.StoreFromConfig(mc.Recorder)
	fees := mc.SourceFees()
	fmt.Printf("Backtest on recorded %s candles, using the live engine and current settings\n", mc.Source)
	fmt.Printf("Fees per side: %.3f%% for limit fills, %.3f%% for market orders and stops, plus %.2f%% slippage on those.\n", fees.MakerPct, fees.TakerPct, fees.SlippagePct)
	fmt.Printf("\n%-6s %-4s %7s %6s %10s %10s %10s\n", "", "", "TRADES", "WINS", "AVG GROSS", "AVG NET", "NET R")

	found := false
	recorded := map[string][][]strategy.Bar{}
	for _, tf := range []string{"1m", "5m", "15m", "1h", "4h", "1d"} {
		size, _ := market.TimeframeDuration(tf)
		var segments [][]strategy.Bar
		for _, sym := range mc.Symbols {
			// The longest recorded candle that divides evenly gives the most history.
			for i := len(mc.Recorder.Timeframes) - 1; i >= 0; i-- {
				base := mc.Recorder.Timeframes[i]
				d, _ := market.TimeframeDuration(base)
				if d <= 0 || d > size || size%d != 0 {
					continue
				}
				key := sym + "|" + base
				if recorded[key] == nil {
					bars, err := store.Load(mc.Source, sym, base)
					if err != nil {
						return err
					}
					recorded[key] = Contiguous(bars, d)
				}
				for _, seg := range recorded[key] {
					if c := CombineWhole(seg, d, size); len(c) > recordedWarmup {
						segments = append(segments, c)
					}
				}
				if len(recorded[key]) > 0 {
					break
				}
			}
		}
		if len(segments) == 0 {
			fmt.Printf("%-6s %-4s not enough recorded data yet (needs %d unbroken candles)\n", "all", tf, recordedWarmup+1)
			continue
		}
		found = true
		for _, strat := range []string{monitor.StrategyTrend, monitor.StrategySwing, monitor.StrategyTrail, monitor.StrategyLine} {
			var ideas []monitor.Idea
			for _, seg := range segments {
				ideas = append(ideas, replayRecorded(cfg, mc, strat, tf, size, seg)...)
			}
			printRecordedRow(strat, tf, ideas, fees)
		}
	}
	if found {
		fmt.Printf("\n* fewer than %d trades: too few to judge. Past results do not predict future ones.\n", fewTrades)
	}
	return nil
}

func printRecordedRow(strat, tf string, ideas []monitor.Idea, fees config.FeeConfig) {
	n, wins, gross, net, netR := float64(len(ideas)), 0, 0.0, 0.0, 0.0
	for _, i := range ideas {
		after := i.ResultPct - i.RoundTripPct(fees)
		gross += i.ResultPct
		net += after
		if after > 0 {
			wins++
		}
		if risk := i.RiskAmount() / i.Entry * 100; risk > 0 {
			netR += after / risk
		}
	}
	if len(ideas) == 0 {
		fmt.Printf("%-6s %-4s %7d\n", strat, tf, 0)
		return
	}
	flag := ""
	if len(ideas) < fewTrades {
		flag = " *"
	}
	fmt.Printf("%-6s %-4s %7d %5.0f%% %+9.3f%% %+9.3f%% %+9.1fR%s\n", strat, tf, len(ideas), pct(wins, len(ideas)), gross/n, net/n, netR, flag)
}

// Contiguous splits candles wherever one is missing, such as while the app was closed, so
// a gap is never replayed as if it were a price move.
func Contiguous(bars []strategy.Bar, d time.Duration) [][]strategy.Bar {
	var out [][]strategy.Bar
	start := 0
	for i := 1; i <= len(bars); i++ {
		if i == len(bars) || !bars[i].Time.Equal(bars[i-1].Time.Add(d)) {
			out = append(out, bars[start:i])
			start = i
		}
	}
	return out
}

// CombineWhole builds candles of the given size from unbroken smaller ones, leaving out
// any candle at either end that is only partly covered.
func CombineWhole(bars []strategy.Bar, d, size time.Duration) []strategy.Bar {
	if d == size {
		return bars
	}
	var out []strategy.Bar
	per, n := int(size/d), 0
	for _, b := range bars {
		bucket := b.Time.Truncate(size)
		if b.Time.Equal(bucket) {
			out = append(out, b)
			n = 1
			continue
		}
		if len(out) == 0 {
			continue
		}
		c := &out[len(out)-1]
		c.High, c.Low = math.Max(c.High, b.High), math.Min(c.Low, b.Low)
		c.Close = b.Close
		c.Volume += b.Volume
		n++
	}
	if len(out) > 0 && n < per {
		out = out[:len(out)-1]
	}
	return out
}

func replayRecorded(cfg *config.Config, mc config.MonitorConfig, strat, tf string, size time.Duration, bars []strategy.Bar) []monitor.Idea {
	id := 0
	ec := monitor.EngineConfig{
		Symbol: "backtest", Source: "backtest", Interval: size, Strategy: strat, Timeframe: tf,
		NextID: func() int { id++; return id },
		Limit:  &monitor.LimitRules{OffsetATR: mc.Limit.OffsetATR, ValidBars: mc.Limit.ValidBars, FillBufferPct: mc.Limit.FillBufferPct},
	}
	switch strat {
	case monitor.StrategySwing:
		p := monitor.SwingParamsFromConfig(mc.Swing)
		ec.Swing, ec.CooldownBars = &p, mc.Swing.CooldownBars
	case monitor.StrategyTrail, monitor.StrategyLine:
		p := monitor.TrailParamsFromConfig(mc.Trail)
		if p.Trendline = strat == monitor.StrategyLine; !p.Trendline {
			p.EntryHours = mc.Trail.EntryHoursUTC[tf]
		}
		ec.Trail = &p
	default:
		ec.Params, ec.StopATRMult = monitor.ParamsFromConfig(cfg), cfg.Safety.ATRStopMult
		if ec.StopATRMult <= 0 {
			ec.StopATRMult = 3.2
		}
		ec.MinRR, ec.MaxRR, ec.CooldownBars = mc.MinRiskReward, mc.MaxRiskReward, mc.CooldownBarsAfterStop
	}
	engine := monitor.NewEngine(ec, nil)
	engine.Update(market.Snapshot{Closed: bars[:recordedWarmup]})
	var ideas []monitor.Idea
	for i := recordedWarmup; i < len(bars); i++ {
		for _, ev := range engine.Update(market.Snapshot{Closed: bars[i : i+1]}) {
			if ev.Type == monitor.EventClose && ev.Idea.Status == monitor.StatusClosed {
				ideas = append(ideas, ev.Idea)
			}
		}
	}
	return ideas
}
