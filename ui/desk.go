package ui

// The panelled main page: a header strip, the chart, and boxes for positions, the
// watchlist, risk and history. The classic page is still there (the v key).

import (
	"fmt"
	"math"
	"strings"
	"time"

	"trendtraderv2025/m/v2/chart"
	"trendtraderv2025/m/v2/monitor"
	"trendtraderv2025/m/v2/trend"
)

const (
	deskStack = 110 // columns from which two boxes sit side by side under the chart
	deskWide  = 150 // columns from which there is a sidebar
	deskTall  = 34
)

// panelBox draws lines in a rounded box w wide. A height above zero fixes it, borders included.
func panelBox(title, note string, lines []string, w, h int) []string {
	if h > 0 {
		rows := max(0, h-2)
		lines = lines[:min(len(lines), rows)]
		for len(lines) < rows {
			lines = append(lines, "")
		}
	}
	if title != "" {
		title = cHead.Sprint(title)
	}
	out := []string{border("╭", "╮", title, note, w)}
	for _, l := range lines {
		s := strings.ReplaceAll(l, "⚠️", "!")
		out = append(out, cDim.Sprint("│")+" "+pad(truncate(s, w-4), w-4)+" "+cDim.Sprint("│"))
	}
	return append(out, border("╰", "╯", "", "", w))
}

// beside places two columns of boxes next to each other.
func beside(l []string, lw int, r []string, h int) []string {
	out := make([]string, h)
	for i := range out {
		left, right := "", ""
		if i < len(l) {
			left = l[i]
		}
		if i < len(r) {
			right = r[i]
		}
		out[i] = pad(left, lw) + " " + right
	}
	return out
}

func deskScreen(v monitor.View, st State, w, h int, now time.Time) []string {
	out := deskHeader(v, st, w, now)
	keys := cDim.Sprint(truncate(keyHints(w,
		" m main · s signals · b books · h history · n next · 1-9 timeframe · z zoom · a auto · v classic view · ? help · q quit",
		" m/s/b/h pages · n next · 1-9 tf · v classic · ? help · q quit",
		" m/s/b/h · n · v classic · q"), w))
	body := h - len(out) - 1
	switch {
	case w >= deskWide && h >= deskTall:
		out = append(out, deskWidePage(v, st, w, body, now)...)
	default:
		out = append(out, deskColumn(v, st, w, body, now)...)
	}
	for len(out) < h-1 {
		out = append(out, "")
	}
	return append(out[:h-1], keys)
}

func deskHeader(v monitor.View, st State, w int, now time.Time) []string {
	symbol, tf := resolveChart(v, st)
	data, _ := chartCandles(v, symbol, tf)
	price := ""
	if last := lastPrice(v, symbol); last > 0 {
		price = cTitle.Sprint(Price(last))
		if c := dayChange(v, symbol, last, now); c != 0 {
			price += " " + fmtPct(c)
		}
	}
	badge := cLive.Sprint(" LIVE ")
	if v.Simulated {
		badge = cBanner.Sprint(" TEST ")
	}
	right := badge + " " + cDim.Sprint(now.Format("15:04:05 MST"))
	left := cNew.Sprint(" ◆ GoTrendTrader ") + " " + cTitle.Sprint(symbol) + cDim.Sprint(" · "+tf) + "  " + price
	if w >= deskStack {
		left += cDim.Sprint("   v" + Version + " · " + v.SourceName)
	}
	left = truncate(left, max(0, w-visibleLen(right)-1))
	lines := []string{pad(left, w-visibleLen(right)) + right}

	var parts []string
	if n := len(data.Bars); n > 0 && w >= 80 {
		b := data.Bars[n-1]
		if data.Forming != nil {
			b = *data.Forming
		}
		parts = append(parts, cDim.Sprint("O ")+Price(b.Open)+cDim.Sprint(" H ")+Price(b.High)+cDim.Sprint(" L ")+Price(b.Low)+cDim.Sprint(" C ")+Price(b.Close))
	}
	if v.Account.Start > 0 {
		u := v.Unrealized()
		parts = append(parts,
			cDim.Sprint("account ")+fmt.Sprintf("$%.0f", v.Account.Balance+u.Net),
			cDim.Sprint("open ")+signColor(u.Net).Sprintf("%+.0f$", u.Net),
			cDim.Sprint("closed ")+signColor(v.Account.Profit).Sprintf("%+.0f$", v.Account.Profit),
			cDim.Sprintf("slots %d/%d", v.OpenTrades, v.Limits.MaxOpenTrades))
		if u.Unpriced > 0 {
			parts = append(parts, cWarn.Sprintf("%d not priced yet", u.Unpriced))
		}
	}
	lines = append(lines, flow(parts, cDim.Sprint(" │ "), w)...)
	for _, l := range problems(v, now) {
		for _, part := range wrap(Plain(l), w-1) {
			lines = append(lines, cWarn.Sprint(part))
		}
	}
	for _, s := range v.Panel {
		if s.Page != monitor.PageMain {
			continue
		}
		for _, l := range s.Lines {
			for _, part := range wrap(l, w-1) {
				lines = append(lines, " "+part)
			}
		}
	}
	return lines
}

func lastPrice(v monitor.View, symbol string) float64 {
	for _, s := range v.Symbols {
		if s.Symbol == symbol && s.Last > 0 {
			return s.Last
		}
	}
	return 0
}

// dayChange is the percent moved since the last candle that opened a day or more ago.
func dayChange(v monitor.View, symbol string, last float64, now time.Time) float64 {
	for _, s := range v.Symbols {
		if s.Symbol != symbol {
			continue
		}
		for n := len(s.Bars) - 1; n >= 0; n-- {
			if now.Sub(s.Bars[n].Time) >= 24*time.Hour && s.Bars[n].Open > 0 {
				return (last/s.Bars[n].Open - 1) * 100
			}
		}
	}
	return 0
}

// DeskChart is the chart of the panelled and browser layouts: plain moving averages and
// trend lines found over the whole history, for reading only. No strategy trades on them.
func DeskChart(v monitor.View, data monitor.ChartData) chart.Options {
	o := chartOptions(v, data.Symbol, data.Timeframe, data)
	o.EMAs, o.Simple, o.Trendlines = []int{20, 50}, true, false
	for _, c := range trend.Cached(data.Symbol+"|"+data.Timeframe, data.Bars, data.Interval) {
		lines := []trend.Line{c.Lower, c.Upper}
		if !c.Parallel { // only the side through the touches is confirmed
			if c.Base == "support" {
				lines = lines[:1]
			} else {
				lines = lines[1:]
			}
		}
		for _, l := range lines {
			o.Channels = append(o.Channels, chart.Segment{From: l.From.Time, Price: l.From.Price,
				To: l.To.Time, ToPrice: l.To.Price, Minor: c.Scale == "short"})
		}
	}
	return o
}

func deskChartPanel(v monitor.View, st State, w, h int) []string {
	symbol, tf := resolveChart(v, st)
	title := "CHART " + symbol
	note := timeframeStrip(tf)
	if w < narrowWindow {
		note = cNew.Sprint(" " + tf + " ")
	}
	data, status := chartCandles(v, symbol, tf)
	var body []string
	if status == "" {
		o := DeskChart(v, data)
		o.Width, o.Height, o.Wide = w-4, h-2, wideCandles(st, w)
		body = chart.Render(o)
		if body == nil {
			status = "Waiting for candles…"
		}
	}
	if status != "" {
		body = []string{cDim.Sprint(" " + status)}
	}
	return panelBox(title, note, body, w, h)
}

// stopGauge shows where price sits between the stop and the target, or three times the
// risk for a trade that only trails.
func stopGauge(i monitor.Idea, price float64, w int) string {
	risk := math.Abs(i.Entry - i.InitialStop)
	if !i.Trailing() || risk == 0 {
		risk = math.Abs(i.Entry - i.Stop)
	}
	dir := 1.0
	if i.Side == "short" {
		dir = -1
	}
	far, farName := i.Target, "target"
	if i.Trailing() {
		far, farName = i.Entry+dir*risk*math.Max(3, (price-i.Entry)*dir/math.Max(risk, 1e-12)), "trailing"
	}
	left, right := cStop.Sprint("stop "), cTarget.Sprint(" "+farName)
	n := w - visibleLen(left) - visibleLen(right)
	if n < 6 || far == i.Stop {
		return ""
	}
	at := func(p float64) int {
		return int(math.Round(math.Max(0, math.Min(1, (p-i.Stop)/(far-i.Stop))) * float64(n-1)))
	}
	entry, now := at(i.Entry), at(price)
	var sb strings.Builder
	for c := range n {
		switch {
		case c == now:
			sb.WriteString(cTitle.Sprint("●"))
		case c == entry:
			sb.WriteString(cEntry.Sprint("┼"))
		case c > entry && c < now:
			sb.WriteString(cGood.Sprint("━"))
		case c < entry && c > now:
			sb.WriteString(cBad.Sprint("━"))
		default:
			sb.WriteString(cDim.Sprint("─"))
		}
	}
	return left + sb.String() + right
}

// positionCards is one short card per waiting order and running position. rich adds the
// gauge and the judge's notes.
func positionCards(v monitor.View, w int, rich bool, now time.Time) []string {
	var out []string
	for _, s := range v.Symbols {
		if s.Open == nil {
			continue
		}
		i := *s.Open
		d := DescribeOrder(i, s.Interval, now)
		flags := ""
		for _, f := range d.Flags {
			flags += cNew.Sprint(" "+f+" ") + " "
		}
		if len(out) > 0 && rich {
			out = append(out, "")
		}
		waiting := i.Status == monitor.StatusPending
		head := flags + sideLabel(i.Side) + " " + cTitle.Sprint(i.Symbol) + cDim.Sprintf(" #%d ", i.ID) + setupLabel(i)
		result := cWarn.Sprint("waiting")
		if !waiting && s.Last <= 0 {
			result = cDim.Sprint("not priced yet")
		} else if !waiting {
			result = fmtR(i.RAt(s.Last)) + " " + signColor(i.PctAt(s.Last)).Sprintf("%+.0f$", i.Notional*i.PctAt(s.Last)/100)
		}
		head = truncate(head, w-visibleLen(result)-1)
		out = append(out, pad(head, w-visibleLen(result))+result)

		word := "entry "
		if waiting {
			word = "limit "
		}
		prices := cDim.Sprint(word) + cEntry.Sprint(Price(i.Entry)) + cDim.Sprint("  stop ") + cStop.Sprint(Price(i.Stop))
		if !i.Trailing() {
			prices += cDim.Sprint("  target ") + cTarget.Sprint(Price(i.Target))
		}
		if s.Last > 0 {
			prices += cDim.Sprint("  now ") + Price(s.Last)
		}
		if i.Notional > 0 {
			prices += cDim.Sprintf("  $%.0f", i.Notional)
		}
		for _, part := range flow(strings.Split(prices, "  "), "  ", w) {
			out = append(out, strings.TrimPrefix(part, " "))
		}
		switch {
		case waiting:
			away := 0.0
			if i.Entry > 0 && s.Last > 0 {
				away = (s.Last - i.Entry) / i.Entry * 100
			}
			out = append(out, cDim.Sprintf("price %+.2f%% from it · good for %s", away, humanAge(i.ExpiresAt.Sub(now))))
		case rich && s.Last > 0:
			if g := stopGauge(i, s.Last, w); g != "" {
				out = append(out, g)
			}
		}
		if rich && d.Judge != "" {
			out = append(out, cDim.Sprint("judge: "+d.Judge))
		}
	}
	if len(out) == 0 {
		out = []string{cDim.Sprint("Flat. Watching for a setup.")}
	}
	return out
}

func deskWatch(v monitor.View, w int, now time.Time) []string {
	rows := Watchlist(v)
	var out []string
	for _, symbol := range chartSymbols(v) {
		last := lastPrice(v, symbol)
		price, change := "—", ""
		if last > 0 {
			price = Price(last)
			change = fmtPct(dayChange(v, symbol, last, now))
		}
		coin, _, _ := strings.Cut(symbol, "/")
		line := pad(cTitle.Sprint(coin), 5) + padL(price, 10) + " " + padL(change, 7) + "  "
		out = append(out, line+cDim.Sprint(truncate(rows[symbol].Status, max(0, w-visibleLen(line)))))
	}
	return out
}

func deskRisk(v monitor.View) []string {
	if v.Account.Start <= 0 {
		return []string{cDim.Sprint("No paper account.")}
	}
	atStops := 0.0
	for _, s := range v.Symbols {
		if i := s.Open; i != nil && i.Status == monitor.StatusOpen {
			atStops += i.Notional * (i.PctAt(i.Stop) - i.RoundTripPct(v.Fees)) / 100
		}
	}
	return []string{
		fmt.Sprintf("drawdown   %.1f%% of %.0f%% limit", v.Account.DrawdownPct, v.Limits.MaxDrawdownPct),
		fmt.Sprintf("next trade %.3g%% · %s", v.RiskPct, marketText(v.Market)),
		"if every stop hits " + signColor(atStops).Sprintf("%+.0f$", atStops) + fmt.Sprintf(" → $%.0f", v.Account.Balance+atStops),
	}
}

func deskHistory(v monitor.View, rows, w int, now time.Time) []string {
	done := closedNewestFirst(v.Ideas)
	out := []string{}
	if s := monitor.ComputeStats(v.Ideas); s.Trades > 0 {
		out = append(out, cDim.Sprintf("%d finished · %.0f%% wins · total ", s.Trades, s.WinRate())+fmtR(s.TotalR))
	}
	return append(out, pastTrades(done, rows, w, now)...)
}

// deskWidePage is the chart on the left with the boxes down the right and history below.
func deskWidePage(v monitor.View, st State, w, h int, now time.Time) []string {
	side := max(52, min(66, w*3/10))
	left := w - side - 1
	history := max(5, min(9, h/5))
	mid := h - history

	right := panelBox("POSITIONS", fmt.Sprintf("%d/%d", v.OpenTrades, v.Limits.MaxOpenTrades), positionCards(v, side-4, true, now), side, 0)
	watch := panelBox("WATCHLIST", "", deskWatch(v, side-4, now), side, 0)
	risk := panelBox("RISK", "", deskRisk(v), side, 0)
	// A short window keeps the positions and gives the other boxes up in turn.
	if len(right)+len(watch)+len(risk) > mid {
		right = panelBox("POSITIONS", fmt.Sprintf("%d/%d", v.OpenTrades, v.Limits.MaxOpenTrades), positionCards(v, side-4, false, now), side, 0)
	}
	for _, box := range [][]string{watch, risk} {
		if len(right)+len(box) <= mid {
			right = append(right, box...)
		}
	}
	if len(right) > mid {
		right = append(right[:mid-1], cDim.Sprint("  … more: h history, or a taller window"))
	}
	out := beside(deskChartPanel(v, st, left, mid), left, right, mid)
	return append(out, panelBox("TRADE HISTORY", "h for all", deskHistory(v, history, w-4, now), w, history)...)
}

// deskColumn stacks the boxes under the chart, two abreast when there is room.
func deskColumn(v monitor.View, st State, w, h int, now time.Time) []string {
	note := fmt.Sprintf("%d/%d", v.OpenTrades, v.Limits.MaxOpenTrades)
	var below []string
	if w >= deskStack {
		lw := w/2 - 1
		rw := w - lw - 1
		l := panelBox("POSITIONS", note, positionCards(v, lw-4, false, now), lw, 0)
		r := append(panelBox("WATCHLIST", "", deskWatch(v, rw-4, now), rw, 0), panelBox("RISK", "", deskRisk(v), rw, 0)...)
		below = beside(l, lw, r, max(len(l), len(r)))
	} else {
		below = panelBox("POSITIONS", note, positionCards(v, w-4, false, now), w, 0)
		below = append(below, panelBox("WATCHLIST", "", deskWatch(v, w-4, now), w, 0)...)
	}
	// The chart takes what is left, but never less than a readable height; what then
	// doesn't fit is cut from the bottom, after the positions.
	chartH := max(min(14, h), h-len(below))
	out := deskChartPanel(v, st, w, chartH)
	out = append(out, below[:min(len(below), h-len(out))]...)
	if rest := h - len(out); rest >= 6 {
		out = append(out, panelBox("TRADE HISTORY", "h for all", deskHistory(v, rest-3, w-4, now), w, rest)...)
	}
	return out
}
