package ui

// The browser dashboard's text comes from the same functions as the terminal's, with the
// colour codes taken out.

import (
	"fmt"
	"strings"
	"time"

	"trendtraderv2025/m/v2/chart"
	"trendtraderv2025/m/v2/monitor"
)

// Plain takes the colour codes out of a line.
func Plain(s string) string { return strings.TrimSpace(ansiRE.ReplaceAllString(s, "")) }

func plainLines(lines []string) []string {
	out := []string{}
	for _, l := range lines {
		if p := Plain(l); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Problems lists feed failures and warnings.
func Problems(v monitor.View, now time.Time) []string { return plainLines(problems(v, now)) }

// Header says which strategies run on which timeframes.
func Header(v monitor.View, now time.Time) string { return Plain(header(v, narrowWindow, now)[1]) }

// AccountSummary is the paper account line and each strategy's score.
func AccountSummary(v monitor.View) []string {
	return plainLines(append(accountLine(v), statsLine(v)))
}

// Context is the day's levels and the timeframe alignment for a symbol.
func Context(v monitor.View, symbol string) []string {
	st := State{ChartSymbol: symbol}
	return plainLines(append(levelsLine(v, st), alignmentLine(v, st)...))
}

// Watch is a watchlist row.
type Watch struct {
	Status, ATR, Moving, Trend string
}

// Watchlist has one row per symbol, read from the same charts as the terminal's.
func Watchlist(v monitor.View) map[string]Watch {
	out := map[string]Watch{}
	for _, s := range v.Symbols {
		if _, seen := out[s.Symbol]; seen || s.Strategy != monitor.StrategyTrail && s.Strategy != monitor.StrategyPullback && s.Strategy != "" {
			continue
		}
		w := Watch{Status: Plain(symbolStatus(s))}
		if len(s.Bars) > 0 {
			w.Moving = "moving"
			if s.Eval.Choppy {
				w.Moving = "choppy"
			}
			if s.Eval.ATR > 0 && s.Last > 0 {
				w.ATR = fmt.Sprintf("%.2f%%", s.Eval.ATR/s.Last*100)
			}
		}
		if s.HasEval && s.Strategy != monitor.StrategyPullback {
			w.Trend = map[string]string{"long": "▲ up", "short": "▼ down"}[s.Eval.Bias]
			if w.Trend == "" {
				w.Trend = "flat"
			}
		}
		out[s.Symbol] = w
	}
	return out
}

// Order is what the terminal shows about a waiting order or a running position, beyond
// its prices.
type Order struct {
	Flags  []string // NEW, FILLED, MOVE STOP
	Setup  string
	Target string
	RR     string
	Judge  string
}

// DescribeOrder reads an idea held on a chart of candles of the given length.
func DescribeOrder(i monitor.Idea, interval time.Duration, now time.Time) Order {
	o := Order{Flags: []string{}, Setup: Plain(setupLabel(i)), RR: ideaRR(i), Target: "trailing"}
	if !i.Trailing() {
		o.Target = Price(i.Target)
	}
	if i.Judgement != nil {
		o.Judge = i.Judgement.Summary()
	}
	switch {
	case i.Status == monitor.StatusPending:
		if isNew(i, now) {
			o.Flags = append(o.Flags, "NEW")
		}
	default:
		if justFilled(i, now) {
			o.Flags = append(o.Flags, "FILLED")
		}
		if stopMoved(i, interval, now) {
			o.Flags = append(o.Flags, "MOVE STOP")
		}
	}
	return o
}

// Past is one row of the trade history, including orders that never filled.
type Past struct {
	ID                          int
	Opened, Closed              time.Time
	Setup, Symbol, Side, Status string
	Entry, Stop, Target, RR     string
	Exit, Result, Percent, Why  string
	ResultR                     float64
}

// History returns every idea, newest first.
func History(ideas []monitor.Idea) []Past {
	out := make([]Past, 0, len(ideas))
	for n := len(ideas) - 1; n >= 0; n-- {
		i := ideas[n]
		p := Past{ID: i.ID, Opened: i.OpenedAt, Closed: i.ClosedAt, Setup: Plain(setupLabel(i)), Symbol: i.Symbol,
			Side: i.Side, Status: Plain(exitLabel(i)), Entry: Price(i.Entry), Stop: Price(i.Stop),
			Target: Plain(tableTarget(i)), RR: ideaRR(i), Why: i.ExitReason}
		if p.Why == "" {
			p.Why = i.Reason
		}
		if i.Status == monitor.StatusClosed {
			p.Exit, p.Result, p.Percent, p.ResultR = Price(i.Exit), Plain(fmtR(i.ResultR)), Plain(fmtPct(i.ResultPct)), i.ResultR
		}
		out = append(out, p)
	}
	return out
}

// HistoryStats is the summary at the top of the history page.
func HistoryStats(ideas []monitor.Idea) []string { return plainLines(statsBlock(ideas)) }

// Newest is the symbol and timeframe the chart follows on its own.
func Newest(v monitor.View) (symbol, timeframe string) { return resolveChart(v, State{}) }

// ChartOptions is what the terminal would draw on these candles.
func ChartOptions(v monitor.View, data monitor.ChartData) chart.Options {
	return chartOptions(v, data.Symbol, data.Timeframe, data)
}
