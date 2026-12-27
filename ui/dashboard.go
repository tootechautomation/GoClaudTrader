package ui

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"trendtraderv2025/m/v2/chart"
	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/monitor"
	"trendtraderv2025/m/v2/strategy"
)

const newBadgeFor = 30 * time.Second

// State is what the user has chosen on screen.
type State struct {
	Screen      Screen
	ChartSymbol string // "" follows the most recent trade idea automatically
	ChartTF     string // "" follows the most recent trade idea automatically
	Scroll      int    // history screen offset
	Zoom        int    // chart candle width: 0 by window size, 1 wide, -1 narrow
}

// Screen selects the view.
type Screen int

// Screens.
const (
	ScreenLive Screen = iota
	ScreenHistory
	ScreenHelp
)

// Frame renders a full screen of text, at most h lines of w characters.
func Frame(v monitor.View, st State, w, h int, now time.Time) []string {
	if w < 60 || h < 12 {
		return []string{truncate(cWarn.Sprintf("Window too small (%dx%d). Please enlarge to at least 80x24.", w, h), w)}
	}
	var lines []string
	switch st.Screen {
	case ScreenHistory:
		lines = historyScreen(v, st, w, h, now)
	case ScreenHelp:
		lines = helpScreen(v, w, h, now)
	default:
		lines = liveScreen(v, st, w, h, now)
	}
	if len(lines) > h {
		lines = lines[:h]
	}
	for i := range lines {
		lines[i] = truncate(lines[i], w)
	}
	return lines
}

func rule(w int, title string) string {
	if title == "" {
		return cDim.Sprint(strings.Repeat("─", w))
	}
	return cHead.Sprint(title) + " " + cDim.Sprint(strings.Repeat("─", max(0, w-visibleLen(title)-1)))
}

// Version is the app's version, from version.txt.
var Version = "dev"

func header(v monitor.View, w int, now time.Time) []string {
	clock := cDim.Sprint(now.Format("Mon Jan 2  15:04:05 MST"))
	title := cTitle.Sprint(" GoTrendTrader ") + cDim.Sprint("v"+Version+" · Trade Monitor")
	top := title + strings.Repeat(" ", max(1, w-visibleLen(title)-visibleLen(clock))) + clock

	var badge string
	if v.Simulated {
		badge = cBanner.Sprint(" TEST DATA ") + cWarn.Sprint(" simulated prices, not the real market")
	} else {
		badge = cLive.Sprint(" LIVE ") + " " + v.SourceName + " public market data"
	}
	info := cDim.Sprint("  ")
	if tfs := strategyTimeframes(v, monitor.StrategyTrend); tfs != "" || len(v.Symbols) == 0 {
		info += cDim.Sprintf(" trend %s", trendTimeframe(v))
	}
	if tfs := strategyTimeframes(v, monitor.StrategySwing); tfs != "" {
		info += " + " + cSwing.Sprint("swing "+tfs)
	}
	if tfs := strategyTimeframes(v, monitor.StrategyTrail); tfs != "" {
		info += " + " + cTrail.Sprint("trail "+tfs)
	}
	if tfs := strategyTimeframes(v, monitor.StrategyLine); tfs != "" {
		info += " + " + cTrail.Sprint("trendline "+tfs)
	}
	info += cDim.Sprint(" · ideas only, no orders placed")
	return []string{top, " " + badge + info}
}

func trendTimeframe(v monitor.View) string {
	for _, s := range v.Symbols {
		if s.Strategy == monitor.StrategyTrend && s.Timeframe != "" {
			return s.Timeframe
		}
	}
	return intervalLabel(v.Interval)
}

func strategyTimeframes(v monitor.View, strategy string) string {
	var tfs []string
	seen := map[string]bool{}
	for _, s := range v.Symbols {
		if s.Strategy == strategy && !seen[s.Timeframe] {
			seen[s.Timeframe] = true
			tfs = append(tfs, s.Timeframe)
		}
	}
	return strings.Join(tfs, ", ")
}

func intervalLabel(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	return fmt.Sprintf("%dh", int(d.Hours()))
}

func problems(v monitor.View, now time.Time) []string {
	var out []string
	reported := map[string]bool{}
	for _, s := range v.Symbols {
		// A failing symbol usually fails on every timeframe; one line is enough.
		if s.Err == "" || reported[s.Symbol] {
			continue
		}
		reported[s.Symbol] = true
		age := "no data yet"
		if !s.LastUpdate.IsZero() {
			age = "last good data " + humanAge(now.Sub(s.LastUpdate)) + " ago"
		}
		out = append(out, cBad.Sprintf(" ! %s feed problem: %s (%s, retrying)", s.Symbol, s.Err, age))
	}
	if v.JournalErr != "" {
		out = append(out, cBad.Sprint(" ! "+v.JournalErr))
	}
	for _, msg := range v.Warnings {
		out = append(out, cWarn.Sprint(" ! "+msg))
	}
	return out
}

func liveScreen(v monitor.View, st State, w, h int, now time.Time) []string {
	head := header(v, w, now)
	errs := problems(v, now)
	watch := append(append(watchlist(v, w), swingPanel(v)...), levelsLine(v, st)...)
	watch = append(watch, alignmentLine(v, st)...)
	open := openIdeas(v, w, now)
	footer := footerLine(" 1-9 timeframe · n next symbol · z zoom · a auto · h history · ? help · q quit", w)
	errs = append(errs, accountLine(v)...)
	for _, l := range v.Panel {
		errs = append(errs, truncate(l, w))
	}
	summary := statsLine(v)

	past := closedNewestFirst(v.Ideas)
	fixed := len(head) + len(errs) + len(watch) + len(open) + 1 /*summary*/ + 1 /*footer*/
	const chartMin = 8

	// Give the chart what's left, showing fewer past trades first if it needs room.
	// A narrow window uses two lines per trade; a wide one has a table with a header.
	perTrade, extra := 2, 1
	if w >= historyTableWidth {
		perTrade, extra = 1, 2
	}
	pastRows := min(5, max(len(past), 1))
	chartH := h - fixed - extra - pastRows*perTrade
	for chartH < chartMin && pastRows > 1 {
		pastRows--
		chartH += perTrade
	}

	lines := append([]string{}, head...)
	lines = append(lines, errs...)
	lines = append(lines, watch...)
	lines = append(lines, open...)
	if chartH >= chartMin {
		lines = append(lines, chartBlock(v, st, w, chartH)...)
	}
	lines = append(lines, rule(w, " PAST TRADES (h for all)"))
	lines = append(lines, pastTrades(past, pastRows, w, now)...)
	lines = append(lines, summary)
	for len(lines) < h-1 {
		lines = append(lines, "")
	}
	return append(lines, footer)
}

func footerLine(text string, w int) string { return cDim.Sprint(truncate(text, w)) }

// marketText describes the volatility that sets the risk level.
func marketText(state string) string {
	switch state {
	case "calm":
		return "Bitcoin calming down"
	case "wild":
		return "Bitcoin getting wilder"
	case "normal":
		return "Bitcoin's swings normal"
	}
	return "Bitcoin's swings not known yet"
}

// accountLine shows the balance and how much of the risk limits is in use.
func accountLine(v monitor.View) []string {
	if v.Account.Start <= 0 {
		return nil
	}
	dd := fmt.Sprintf("%.1f%%", v.Account.DrawdownPct)
	switch {
	case v.Account.Stopped:
		dd = cBad.Sprint(dd)
	case v.Account.DrawdownPct > v.Limits.MaxDrawdownPct/2:
		dd = cWarn.Sprint(dd)
	}
	line := cHead.Sprint(" PAPER ACCOUNT ") + fmt.Sprintf("$%.0f", v.Account.Balance) +
		cDim.Sprint(" · drawdown ") + dd + cDim.Sprintf(" of %.0f%% limit · open trades ", v.Limits.MaxDrawdownPct) +
		fmt.Sprintf("%d/%d", v.OpenTrades, v.Limits.MaxOpenTrades) + cDim.Sprint(" · next trade risks ") + fmt.Sprintf("%.3g%%", v.RiskPct) + cDim.Sprint(" · "+marketText(v.Market))
	lines := []string{line}
	if v.Account.Stopped {
		lines = append(lines, cBad.Sprint(" ! STOPPED: the drawdown cut-off was reached. No new trades. See: go run . review"))
	}
	return lines
}

func statsLine(v monitor.View) string {
	var parts []string
	for _, name := range []string{monitor.StrategyTrend, monitor.StrategySwing, monitor.StrategyTrail, monitor.StrategyLine} {
		if st := monitor.ComputeStats(monitor.OfStrategy(v.Ideas, name)); st.Trades > 0 {
			parts = append(parts, fmt.Sprintf("%s %d · %s wins · %s", monitor.StrategyLabel(name), st.Trades,
				signColor(st.WinRate()-50).Sprintf("%.0f%%", st.WinRate()), fmtR(st.TotalR)))
		}
	}
	if len(parts) == 0 {
		return cDim.Sprint(" No finished ideas yet.")
	}
	return " " + cHead.Sprint("SCORE") + " " + strings.Join(parts, cDim.Sprint(" | ")) + " " + cDim.Sprint("(hypothetical, after fees)")
}

func watchlist(v monitor.View, w int) []string {
	// With the fast strategy off, the breakout strategy's charts are the watchlist.
	list, trend, state := monitor.StrategyTrend, "TREND", "RISK"
	if strategyTimeframes(v, list) == "" && strategyTimeframes(v, monitor.StrategyTrail) != "" {
		list, trend, state = monitor.StrategyTrail, "50-DAY", "MARKET"
	}
	seen := map[string]bool{}
	lines := []string{cDim.Sprintf(" %-10s %13s %8s %7s  %-20s  %-7s %-8s %s", "SYMBOL", "LAST", "CHANGE", "ATR", "LAST 20 CANDLES", trend, state, "STATUS")}
	for _, s := range v.Symbols {
		if (s.Strategy == list || s.Strategy == "") && !(list == monitor.StrategyTrail && seen[s.Symbol]) {
			seen[s.Symbol] = true
			lines = append(lines, watchRow(s))
		}
	}
	return lines
}

// levelsLine shows the day's reference prices for the symbol on the chart.
func levelsLine(v monitor.View, st State) []string {
	symbol, _ := resolveChart(v, st)
	l, ok := v.Levels[symbol]
	if !ok || l.PrevHigh == 0 {
		return nil
	}
	line := cHead.Sprint(" LEVELS ") + symbol + cDim.Sprint(" yesterday ") + Price(l.PrevHigh) + " / " + Price(l.PrevLow)
	if l.OpenHigh > 0 {
		line += cDim.Sprintf(" · NY open %s ", l.OpenDay.Format("Mon")) + Price(l.OpenHigh) + " / " + Price(l.OpenLow)
	}
	if l.Sweep != "" {
		line += cDim.Sprint(" · ") + cWarn.Sprint(l.Sweep)
	}
	return []string{line}
}

// alignmentLine shows whether the timeframes agree for the symbol on the chart.
func alignmentLine(v monitor.View, st State) []string {
	symbol, _ := resolveChart(v, st)
	readings := v.Readings[symbol]
	if len(readings) == 0 {
		return nil
	}
	var parts []string
	up, down := 0, 0
	for _, tf := range monitor.ReadingTimeframes {
		r, ok := readings[tf]
		if !ok {
			continue
		}
		arrow := cGood.Sprint("▲")
		if r.Trend == "short" {
			arrow = cBad.Sprint("▼")
			down++
		} else {
			up++
		}
		macd := cGood.Sprint("+")
		if r.MACD == "short" {
			macd = cBad.Sprint("-")
		}
		parts = append(parts, fmt.Sprintf("%s %s %s%.0f %s%s", tf, arrow, cDim.Sprint("RSI "), r.RSI, cDim.Sprint("MACD "), macd))
	}
	verdict := cDim.Sprint("mixed")
	switch {
	case down == 0:
		verdict = cGood.Sprint("all up")
	case up == 0:
		verdict = cBad.Sprint("all down")
	}
	return []string{cHead.Sprint(" ALIGN  ") + strings.Join(parts, cDim.Sprint(" · ")) + cDim.Sprint(" · ") + verdict}
}

// readyATR is how near a breakout level price must be to be flagged ahead of time.
const readyATR = 0.75

// breakoutStatus says how far price is from the next breakout, and flags it when it's near.
func breakoutStatus(s monitor.SymbolView) string {
	side, level, away := "", 0.0, math.Inf(1)
	if s.BreakHigh > 0 {
		side, level, away = "long above", s.BreakHigh, (s.BreakHigh-s.Last)/s.Eval.ATR
	}
	if d := (s.Last - s.BreakLow) / s.Eval.ATR; s.BreakLow > 0 && d < away {
		side, level, away = "short below", s.BreakLow, d
	}
	text := fmt.Sprintf("%s %s", side, Price(level))
	switch {
	case away <= 0:
		return cNew.Sprint(" BREAKING ") + " " + text + cDim.Sprint(", if the candle closes there")
	case away <= readyATR:
		return cNew.Sprint(" GET READY ") + " " + text + cDim.Sprintf(", %.1f ATR away", away)
	}
	return cDim.Sprintf("%s, %.1f ATR away", text, away)
}

// swingPanel is one quiet line about the swing charts. Their orders and positions
// appear in the sections below it.
func swingPanel(v monitor.View) []string {
	total, warming, loaded := 0, 0, false
	for _, s := range v.Symbols {
		if s.Strategy != monitor.StrategySwing && s.Strategy != monitor.StrategyTrail && s.Strategy != monitor.StrategyLine {
			continue
		}
		total++
		if len(s.Bars) > 0 {
			loaded = true
		}
		if !s.LastUpdate.IsZero() && len(s.Bars) < 30 {
			warming++
		}
	}
	if total == 0 {
		return nil
	}
	msg := fmt.Sprintf(" Watching %d longer-term charts for breakouts.", total)
	switch {
	case !loaded:
		msg = " Loading charts…"
	case warming == total:
		msg = " Charts are warming up."
	}
	return []string{cSwing.Sprint(" SWING") + cDim.Sprint(msg)}
}

func watchRow(s monitor.SymbolView) string {
	change, atr, spark := cDim.Sprint("—"), cDim.Sprint("—"), ""
	if n := len(s.Bars); n > 0 {
		first := s.Bars[max(0, n-20)].Close
		if first > 0 && s.Last > 0 {
			pct := (s.Last - first) / first * 100
			change = signColor(pct).Sprintf("%+.2f%%", pct)
		}
		vals := make([]float64, 0, 20)
		for _, b := range s.Bars[max(0, n-20):] {
			vals = append(vals, b.Close)
		}
		spark = sparkline(vals)
		if s.Eval.ATR > 0 && s.Last > 0 {
			atr = fmt.Sprintf("%.2f%%", s.Eval.ATR/s.Last*100)
		}
	}
	trend := cDim.Sprint("—")
	if s.HasEval {
		switch s.Eval.Bias {
		case "long":
			trend = cGood.Sprint("▲ up")
		case "short":
			trend = cBad.Sprint("▼ down")
		default:
			trend = cDim.Sprint("flat")
		}
	}
	riskTxt := cGood.Sprint("normal")
	switch s.RiskState {
	case "CAUTION":
		riskTxt = cWarn.Sprint("caution")
	case "SELLOFF":
		riskTxt = cBad.Sprint("selloff")
	}
	if s.Strategy == monitor.StrategyTrail {
		riskTxt = cGood.Sprint("moving")
		if s.Eval.Choppy {
			riskTxt = cDim.Sprint("choppy")
		}
	}
	if len(s.Bars) == 0 {
		riskTxt = cDim.Sprint("—")
	}
	last := cDim.Sprint("—")
	if s.Last > 0 {
		last = Price(s.Last)
	}
	return fmt.Sprintf(" %s %s %s %s  %s  %s %s %s",
		pad(cTitle.Sprint(s.Symbol), 10), padL(last, 13), padL(change, 8), padL(atr, 7),
		pad(cEntry.Sprint(spark), 20), pad(trend, 7), pad(riskTxt, 8), symbolStatus(s))
}

func symbolStatus(s monitor.SymbolView) string {
	switch {
	case s.Err != "":
		return cBad.Sprint("feed problem")
	case s.LastUpdate.IsZero():
		return cDim.Sprint("connecting…")
	case len(s.Bars) < monitor.WarmupBars:
		return cWarn.Sprintf("warming up %d/%d", len(s.Bars), monitor.WarmupBars)
	case s.Open != nil:
		return fmt.Sprintf("in idea #%d", s.Open.ID)
	case s.Strategy == monitor.StrategyTrail && s.BreakHigh+s.BreakLow > 0 && s.Eval.ATR > 0 && s.Last > 0 && !strings.HasPrefix(s.Notice, "trade skipped"):
		return breakoutStatus(s)
	case s.Notice != "":
		return cWarn.Sprint(s.Notice)
	case s.HasEval && s.Eval.Choppy:
		return cDim.Sprint("choppy, standing aside")
	}
	return cDim.Sprint("watching")
}

// openIdeas lists limit orders waiting to fill and positions that are running. Everything
// needed to place the same order is on the first line of each.
func openIdeas(v monitor.View, w int, now time.Time) []string {
	var pending, running []string
	stopWord, targetWord := "Stop ", "Target "
	if w < 95 { // short labels keep R:R on screen in a narrow window
		stopWord, targetWord = "SL ", "TP "
	}
	for _, s := range v.Symbols {
		if s.Open == nil {
			continue
		}
		i := *s.Open
		if i.Status == monitor.StatusPending {
			badge := ""
			if now.Sub(i.OpenedAt) < newBadgeFor {
				badge = " " + cNew.Sprint(" NEW ")
			}
			pending = append(pending, fmt.Sprintf(" %s %s %s %s  %s  %s  %s %s%s",
				padL(cDim.Sprintf("#%d", i.ID), 4), pad(orderLabel(i.Side), 12), pad(cTitle.Sprint(i.Symbol), 8),
				cEntry.Sprint(Price(i.Entry)), cStop.Sprint(stopWord+Price(i.Stop)), targetText(i, targetWord),
				cDim.Sprint("R:R"), cTitle.Sprint(ideaRR(i)), sizeText(i)+badge))
			away := 0.0
			if i.Entry > 0 {
				away = (s.Last - i.Entry) / i.Entry * 100
			}
			pending = append(pending, fmt.Sprintf("      now %s (%+.2f%% from limit) · good for %s · %s · %s",
				Price(s.Last), away, humanAge(i.ExpiresAt.Sub(now)), setupLabel(i), cDim.Sprint(i.Reason)))
			continue
		}
		badge := ""
		began := i.FilledAt
		if began.IsZero() {
			began = i.OpenedAt
		}
		if now.Sub(began) < newBadgeFor {
			badge = " " + cNew.Sprint(" FILLED ")
		}
		// A stop that moved stays flagged for a quarter of a candle, so it's hard to miss.
		// It leads the line beside the stop price, where a narrow window can't cut it off.
		moved := ""
		if !i.StopMovedAt.IsZero() && now.Sub(i.StopMovedAt) < max(s.Interval/4, newBadgeFor) {
			moved = cNew.Sprint(" MOVE STOP ") + " "
		}
		running = append(running, fmt.Sprintf(" %s %s %s  Entry %s  %s  %s  %s %s%s",
			padL(cDim.Sprintf("#%d", i.ID), 4), pad(sideLabel(i.Side), 7), pad(cTitle.Sprint(i.Symbol), 8),
			cEntry.Sprint(Price(i.Entry)),
			cStop.Sprint(stopWord+Price(i.Stop)), targetText(i, targetWord),
			cDim.Sprint("R:R"), cTitle.Sprint(ideaRR(i)), sizeText(i)+badge))
		running = append(running, fmt.Sprintf("      %s%s  now %s  %s %s  %s  %s  %s",
			moved, progressBar(i, s.Last, 24), Price(s.Last), fmtR(i.RAt(s.Last)), fmtPct(i.PctAt(s.Last)),
			setupLabel(i), cDim.Sprint(humanAge(now.Sub(began))), cDim.Sprint(i.Reason)))
	}
	var lines []string
	if len(pending) > 0 {
		lines = append(lines, rule(w, fmt.Sprintf(" LIMIT ORDERS WAITING (%d)", len(pending)/2)))
		lines = append(lines, pending...)
	}
	if len(running) > 0 {
		lines = append(lines, rule(w, fmt.Sprintf(" OPEN POSITIONS (%d)", len(running)/2)))
		lines = append(lines, running...)
	}
	if len(lines) == 0 {
		return []string{rule(w, " LIMIT ORDERS"), cDim.Sprint(" None right now. Watching for a setup.")}
	}
	return lines
}

// chartSymbols lists each symbol once, in watchlist order.
func chartSymbols(v monitor.View) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range v.Symbols {
		if !seen[s.Symbol] {
			seen[s.Symbol] = true
			out = append(out, s.Symbol)
		}
	}
	return out
}

// resolveChart works out what the chart shows. A choice the user made stands. Anything
// left on auto follows the newest open idea, or otherwise the first chart.
func resolveChart(v monitor.View, st State) (symbol, tf string) {
	symbol, tf = st.ChartSymbol, st.ChartTF
	var newest *monitor.SymbolView
	for i := range v.Symbols {
		s := &v.Symbols[i]
		if s.Open == nil || (symbol != "" && s.Symbol != symbol) {
			continue
		}
		if newest == nil || s.Open.ID > newest.Open.ID {
			newest = s
		}
	}
	if symbol == "" {
		if newest != nil {
			symbol = newest.Symbol
		} else if len(v.Symbols) > 0 {
			symbol = v.Symbols[0].Symbol
		}
	}
	if tf == "" {
		if newest != nil {
			tf = newest.Timeframe
		} else {
			for _, s := range v.Symbols {
				if s.Symbol == symbol {
					tf = s.Timeframe
					break
				}
			}
		}
	}
	return symbol, tf
}

// stepTimeframe moves along the list of timeframes, stopping at either end.
func stepTimeframe(cur string, step int) string {
	for i, tf := range market.Timeframes {
		if tf == cur {
			return market.Timeframes[max(0, min(len(market.Timeframes)-1, i+step))]
		}
	}
	return cur
}

// timeframeStrip shows every timeframe with its number key and the current one marked.
func timeframeStrip(current string) string {
	var sb strings.Builder
	for _, tf := range market.Timeframes {
		if tf == current {
			sb.WriteString(cNew.Sprint(" " + tf + " "))
		} else {
			sb.WriteString(cDim.Sprint(" " + tf + " "))
		}
	}
	return sb.String()
}

// chartCandles finds the candles for a chart: a strategy's if one reads that timeframe,
// otherwise those loaded just for viewing.
func chartCandles(v monitor.View, symbol, tf string) (data monitor.ChartData, status string) {
	for _, s := range v.Symbols {
		if s.Symbol == symbol && s.Timeframe == tf {
			return monitor.ChartData{Symbol: symbol, Timeframe: tf, Interval: s.Interval, Bars: s.Bars, Forming: s.Forming, Last: s.Last}, ""
		}
	}
	if c := v.Chart; c != nil && c.Symbol == symbol && c.Timeframe == tf {
		switch {
		case c.Err != "" && len(c.Bars) == 0:
			return *c, fmt.Sprintf("%s candles unavailable: %s", tf, c.Err)
		case !c.Loaded:
			return *c, fmt.Sprintf("Loading %s candles…", tf)
		}
		return *c, ""
	}
	return monitor.ChartData{}, fmt.Sprintf("Loading %s candles…", tf)
}

// ideaForChart picks the trade whose levels to draw: an open idea on this symbol,
// preferring one from the timeframe on screen, and then the newest.
func ideaForChart(v monitor.View, symbol, tf string) *monitor.Idea {
	var best *monitor.Idea
	for _, s := range v.Symbols {
		if s.Symbol != symbol || s.Open == nil {
			continue
		}
		if s.Timeframe == tf {
			return s.Open
		}
		if best == nil || s.Open.ID > best.ID {
			best = s.Open
		}
	}
	return best
}

// narrowWindow is the width below which candles are drawn wide, as on a phone.
const narrowWindow = 100

func wideCandles(st State, w int) bool {
	return st.Zoom == 1 || st.Zoom == 0 && w < narrowWindow
}

// regimeDays is the daily average drawn on charts: the one the breakout must be above.
const regimeDays = 50

func chartBlock(v monitor.View, st State, w, h int) []string {
	symbol, tf := resolveChart(v, st)
	if symbol == "" {
		return nil
	}
	mode := ""
	if st.ChartSymbol == "" && st.ChartTF == "" {
		mode = cDim.Sprint(" auto")
	}
	title := " " + cHead.Sprint("CHART") + " " + cTitle.Sprint(symbol) + mode + " " + timeframeStrip(tf)
	lines := []string{title}
	data, status := chartCandles(v, symbol, tf)
	if status != "" {
		return append(lines, cDim.Sprint(" "+status))
	}
	opts := chart.Options{
		Bars: data.Bars, Forming: data.Forming, Width: w, Height: h - 1, EMAs: []int{21, 50}, Trendlines: true, Legend: true,
		ByPosition: true, Positions: positionsFor(v.Ideas, symbol),
		FormatPrice: Price, Markers: markersFor(v.Ideas, symbol, firstBarTime(data.Bars)),
	}
	switch {
	case data.Interval < time.Minute:
		opts.TimeFormat = "15:04:05"
	case data.Interval >= time.Hour:
		opts.TimeFormat = "01-02 15:04"
	}
	if i := ideaForChart(v, symbol, tf); i != nil {
		entry := "Entry"
		if i.Status == monitor.StatusPending {
			entry = "Limit"
		}
		opts.Levels = []chart.Level{
			{Price: i.Entry, Label: entry, Kind: chart.LevelEntry},
			{Price: i.Stop, Label: "Stop", Kind: chart.LevelStop},
		}
		if !i.Trailing() {
			opts.Levels = append(opts.Levels, chart.Level{Price: i.Target, Label: "Target", Kind: chart.LevelTarget})
		}
	}
	if average, _, ok := strategy.DailyAverage(data.Bars, regimeDays); ok {
		opts.Average = average
	}
	opts.Wide = wideCandles(st, w)
	body := chart.Render(opts)
	if body == nil {
		return append(lines, cDim.Sprint(" Waiting for candles…"))
	}
	return append(lines, body...)
}

func firstBarTime(bars []strategy.Bar) time.Time {
	if len(bars) == 0 {
		return time.Time{}
	}
	return bars[0].Time
}

// markersFor marks every filled trade on this symbol, whichever timeframe produced it,
// on the candle that contains it.
func markersFor(ideas []monitor.Idea, symbol string, since time.Time) []chart.Marker {
	var out []chart.Marker
	// Newest first: stop at the first idea older than the chart, however long the history.
	for n := len(ideas) - 1; n >= 0; n-- {
		i := ideas[n]
		if i.OpenedAt.Before(since) {
			break
		}
		if i.Symbol != symbol || !i.WasFilled() {
			continue
		}
		kind := chart.MarkEntryLong
		if i.Side == "short" {
			kind = chart.MarkEntryShort
		}
		out = append(out, chart.Marker{Time: i.EntryBar(), Price: i.Entry, Kind: kind})
		if i.Status == monitor.StatusClosed {
			k := chart.MarkExitLoss
			if i.ResultR > 0 {
				k = chart.MarkExitWin
			}
			out = append(out, chart.Marker{Time: i.ClosedAt.Add(-time.Nanosecond), Price: i.Exit, Kind: k})
		}
	}
	return out
}

// positionsFor lists when trades were held on this symbol, on any timeframe.
func positionsFor(ideas []monitor.Idea, symbol string) []chart.Position {
	var out []chart.Position
	for _, i := range ideas {
		if i.Symbol != symbol || !i.WasFilled() {
			continue
		}
		p := chart.Position{From: i.EntryBar(), Short: i.Side == "short"}
		if i.Status == monitor.StatusClosed {
			p.To = i.ClosedAt.Add(-time.Nanosecond)
		}
		out = append(out, p)
	}
	return out
}

func closedNewestFirst(ideas []monitor.Idea) []monitor.Idea {
	var out []monitor.Idea
	for _, i := range ideas {
		if i.Status == monitor.StatusClosed || i.Status == monitor.StatusVoid {
			out = append(out, i)
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].ClosedAt.After(out[b].ClosedAt) })
	return out
}

// pastTrades lists finished ideas, newest first, with their full plan and outcome.
func pastTrades(past []monitor.Idea, n, w int, now time.Time) []string {
	if len(past) == 0 {
		return []string{cDim.Sprint(" None yet.")}
	}
	past = past[:min(n, len(past))]
	oldestFirst := make([]monitor.Idea, len(past))
	for i, idea := range past {
		oldestFirst[len(past)-1-i] = idea
	}
	return HistoryRows(oldestFirst, w, now)
}

func helpScreen(v monitor.View, w, h int, now time.Time) []string {
	lines := header(v, w, now)
	lines = append(lines, rule(w, " HOW TO READ THIS SCREEN"))
	lines = append(lines,
		" This app only reports trade ideas. It cannot place orders and uses no account or API key.",
		"",
		cTitle.Sprint(" Limit order")+"  every entry starts here: posted first, with its price, stop, target and expiry, so",
		"              you can place the same order. It fills only if price trades through the limit",
		cDim.Sprint(" Not filled")+"   the order expired or was cancelled. It is logged but not counted as a trade",
		cStop.Sprint(" Stop loss")+"    exit here if wrong: entry ± an ATR multiple, wider when volatile",
		cTarget.Sprint(" Take profit")+"  exit here if right: the far side of the trend channel",
		cTitle.Sprint(" R:R")+"          reward vs risk. 1:2.00 means the target is twice as far as the stop",
		cTitle.Sprint(" R")+"            result in units of risk. +1R made what the stop risked; -1R is a full stop",
		"",
		cHead.Sprint(" Strategies"),
		" Trend        short-term channel signals; can end early when the strategy reverses",
		cSwing.Sprint(" Swing 1h/4h")+"  a candle closes through a swing level on volume. A limit order then waits at the",
		"              level to catch the retest. Only the stop or target ends the position",
		cTrail.Sprint(" Trail 1d")+"     a candle closes above its 20-candle high. A limit order waits just below. There is no",
		"              target: the stop follows the highest close, and MOVE STOP says when to move yours",
		"",
		cHead.Sprint(" How an idea ends"),
		cGood.Sprint(" Take profit")+"  price reached the target",
		cBad.Sprint(" Stop loss")+"    price reached the stop (if one candle hit both, the stop is assumed first)",
		cWarn.Sprint(" Reversal")+"     the strategy flipped direction before either level was reached",
		cDim.Sprint(" Void")+"         the outcome can't be known (e.g. the monitor was offline); not scored",
		"",
		cHead.Sprint(" Chart")+cDim.Sprint("  keys 1-9 or [ ] change the timeframe, for viewing only; strategies keep their own"),
		" "+cGood.Sprint("█")+"/"+cBad.Sprint("█")+" candles   "+cWarn.Sprint("·")+" EMA 21   "+cGood.Sprint("▲")+" long entry   "+cBad.Sprint("▼")+" short entry   "+cTarget.Sprint("◆")+" winning exit   "+cStop.Sprint("✕")+" losing exit",
		"",
		cHead.Sprint(" Your records"),
		" Every idea is saved in: "+v.CSVPath,
		" See them any time with: go run . history",
	)
	for len(lines) < h-1 {
		lines = append(lines, "")
	}
	return append(lines, footerLine(" press any key to go back · q quit", w))
}
