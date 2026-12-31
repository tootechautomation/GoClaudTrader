// Package chart draws candlestick charts as text for the terminal.
package chart

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"trendtraderv2025/m/v2/strategy"

	"github.com/fatih/color"
)

// LevelKind selects how a horizontal price level is coloured.
type LevelKind int

// Level kinds.
const (
	LevelEntry LevelKind = iota
	LevelStop
	LevelTarget
)

// Level is a labelled horizontal line, such as a stop loss.
type Level struct {
	Price float64
	Label string
	Kind  LevelKind
}

// MarkerKind selects the symbol drawn for a trade event.
type MarkerKind int

// Marker kinds.
const (
	MarkEntryLong MarkerKind = iota
	MarkEntryShort
	MarkExitWin
	MarkExitLoss
)

// Marker flags a trade event on the candle covering Time.
type Marker struct {
	Time  time.Time
	Price float64
	Kind  MarkerKind
}

// Position is a stretch of time a trade was held. A zero To means it is still open.
type Position struct {
	From, To time.Time
	Short    bool
}

// Options describes one chart.
type Options struct {
	Bars       []strategy.Bar // closed candles, oldest first
	Forming    *strategy.Bar  // candle in progress, drawn last
	Width      int
	Height     int              // rows including the time axis
	EMAs       []int            // exponential moving averages to draw, by period; up to two get their own colour
	Average    float64          // the 50-day average of daily closes; 0 hides it
	Trendlines bool             // lines through the last two swing highs and the last two swing lows
	Guides     []strategy.Guide // longer-term lines, labelled at the right
	Legend     bool             // a colour key on its own row above the chart
	Wide       bool             // three characters per candle, so they stay readable on a phone

	// ByPosition leaves candles gray until a trade is held: green through a long, red through a short.
	ByPosition  bool
	Positions   []Position
	Levels      []Level
	Markers     []Marker
	Simple      bool      // the EMAs are plain moving averages instead
	Channels    []Segment // trend lines found over the whole history, drawn like the trendlines
	FormatPrice func(float64) string
	TimeFormat  string
}

// Segment is a straight line between two times; a minor one is drawn fainter.
type Segment struct {
	From, To       time.Time
	Price, ToPrice float64
	Minor          bool
}

// average names the kind of moving average drawn.
func (o Options) average() string {
	if o.Simple {
		return "MA"
	}
	return "EMA"
}

type style int

const (
	stNone style = iota
	stUp
	stDown
	stEMA
	stEMA2
	stAverage
	stTrend
	stGuide8h
	stGuideD
	stGuideW
	stFlat
	stEntry
	stStop
	stTarget
	stAxis
	stLast
)

var styles = map[style]*color.Color{
	stNone:    color.New(color.Reset),
	stUp:      color.New(color.FgHiGreen),
	stDown:    color.New(color.FgHiRed),
	stEMA:     color.New(color.FgHiYellow),
	stEMA2:    color.New(color.FgHiMagenta),
	stAverage: color.New(color.FgHiBlue),
	stTrend:   color.New(color.FgCyan),
	stGuide8h: color.New(color.FgYellow),
	stGuideD:  color.New(color.FgMagenta),
	stGuideW:  color.New(color.FgHiBlue, color.Bold),
	stFlat:    color.New(color.FgWhite),
	stEntry:   color.New(color.FgHiCyan),
	stStop:    color.New(color.FgRed),
	stTarget:  color.New(color.FgGreen),
	stAxis:    color.New(color.FgHiBlack),
	stLast:    color.New(color.FgHiWhite, color.Bold),
}

type cell struct {
	ch rune
	st style
}

// Render returns the chart as lines of text. It returns nil if there is no room or no data.
func Render(o Options) []string {
	bars := o.Bars
	if o.Forming != nil {
		bars = append(append([]strategy.Bar(nil), bars...), *o.Forming)
	}
	plotRows := o.Height - 1 // the time axis
	if o.Legend {
		plotRows--
	}
	if len(bars) == 0 || plotRows < 3 || o.Width < 40 {
		return nil
	}
	format := o.FormatPrice
	if format == nil {
		format = func(p float64) string { return strconv.FormatFloat(p, 'f', 2, 64) }
	}

	// Room for the price axis on the left and level labels on the right.
	labelWidth := 0
	for _, l := range o.Levels {
		if n := len([]rune(labelText(l, format))); n > labelWidth {
			labelWidth = n
		}
	}
	if n := len(format(bars[len(bars)-1].Close)) + 2; n > labelWidth {
		labelWidth = n
	}
	for _, p := range o.EMAs {
		if n := len(fmt.Sprintf("◄ EMA%d %s", p, format(bars[len(bars)-1].Close))); n > labelWidth+2 {
			labelWidth = n - 2 // "◄" is three bytes and one column
		}
	}
	for _, g := range o.Guides {
		if n := len([]rune(guideText(g, bars[len(bars)-1].Time, format))); n > labelWidth {
			labelWidth = n
		}
	}
	probe := 0
	for _, b := range bars {
		if n := len(format(b.High)); n > probe {
			probe = n
		}
	}
	axisWidth := probe
	plotCols := o.Width - axisWidth - 2 - labelWidth - 1
	if plotCols < 10 {
		return nil
	}
	// The plot is laid out one cell per candle, then each cell is drawn this many characters wide.
	wide, spare := 1, 0
	if o.Wide {
		wide, spare, plotCols = 3, plotCols%3, plotCols/3
	}

	// EMAs are computed on all bars so the visible part is properly seeded.
	var emas [][]float64
	for _, p := range o.EMAs {
		line := ema(bars, p)
		if o.Simple {
			line = sma(bars, p)
		}
		if len(line) > plotCols {
			line = line[len(line)-plotCols:]
		}
		emas = append(emas, line)
	}
	// The lines and breaks use every closed candle, as the strategy does, not only those on screen.
	closed := bars
	if o.Forming != nil {
		closed = bars[:len(bars)-1]
	}
	var breaks []int
	if o.Trendlines {
		for i := max(0, len(bars)-plotCols); i < len(closed); i++ {
			if strategy.BrokeFallingLine(closed[:i+1], 0) {
				breaks = append(breaks, i-max(0, len(bars)-plotCols))
			}
		}
	}
	hidden := max(0, len(bars)-plotCols) // candles left of the chart
	if len(bars) > plotCols {
		bars = bars[len(bars)-plotCols:]
	}

	lo, hi := bars[0].Low, bars[0].High
	for _, b := range bars {
		lo, hi = math.Min(lo, b.Low), math.Max(hi, b.High)
	}
	for _, l := range o.Levels {
		lo, hi = math.Min(lo, l.Price), math.Max(hi, l.Price)
	}
	if hi <= lo { // a perfectly flat market still needs a scale
		pad := math.Max(math.Abs(hi)*0.001, 1e-9)
		lo, hi = lo-pad, hi+pad
	}
	pad := (hi - lo) * 0.03
	lo, hi = lo-pad, hi+pad

	halfRows := plotRows * 2
	toHalf := func(p float64) int {
		v := int(math.Round((p - lo) / (hi - lo) * float64(halfRows-1)))
		return clampInt(v, 0, halfRows-1)
	}
	toRow := func(p float64) int { return toHalf(p) / 2 }

	grid := make([][]cell, plotRows)
	for r := range grid {
		grid[r] = make([]cell, plotCols)
		for c := range grid[r] {
			grid[r][c] = cell{' ', stNone}
		}
	}

	// Right-align the candles so the newest is always next to the labels.
	offset := plotCols - len(bars)

	for _, l := range o.Levels {
		r := toRow(l.Price)
		for c := range grid[r] {
			grid[r][c] = cell{'╌', levelStyle(l.Kind)}
		}
	}
	// Lines go under the candles and never stretch the price scale: parts off the chart are left out.
	put := func(col int, price float64, ch rune, st style) {
		if math.IsNaN(price) || price < lo || price > hi {
			return
		}
		if r := toRow(price); grid[r][col].ch == ' ' || grid[r][col].ch == '╌' {
			grid[r][col] = cell{ch, st}
		}
	}
	for n := len(emas) - 1; n >= 0; n-- { // the first listed wins where they cross
		for i, v := range emas[n] {
			put(i+offset, v, '•', emaStyle(n))
		}
	}
	if o.Average > 0 {
		for c := range grid[0] {
			put(c, o.Average, '┄', stAverage)
		}
	}
	if o.Trendlines {
		upper, hasUpper := strategy.SwingLine(closed, true)
		lower, hasLower := strategy.SupportLine(closed)
		for n, t := range []strategy.Trendline{upper, lower} {
			if n == 0 && !hasUpper || n == 1 && !hasLower {
				continue
			}
			ch := '─'
			switch rise := t.Slope / (hi - lo) * float64(plotRows); {
			case rise > 0.1:
				ch = '╱'
			case rise < -0.1:
				ch = '╲'
			}
			for i := max(t.From-hidden, 0); i < len(bars); i++ {
				put(i+offset, t.At(i+hidden), ch, stTrend)
			}
		}
	}
	for _, g := range o.Guides {
		ch := '┈'
		if g.Span == "W" {
			ch = '━'
		}
		for i, b := range bars {
			put(i+offset, g.At(b.Time), ch, guideStyle(g.Span))
		}
	}
	for _, s := range o.Channels {
		span := s.To.Sub(s.From).Seconds()
		if span <= 0 {
			continue
		}
		ch := '─'
		switch rise := (s.ToPrice - s.Price) / (hi - lo) * float64(plotRows); {
		case s.Minor:
			ch = '┈'
		case rise > 1:
			ch = '╱'
		case rise < -1:
			ch = '╲'
		}
		for i, b := range bars {
			if !b.Time.Before(s.From) && !b.Time.After(s.To) {
				put(i+offset, s.Price+(s.ToPrice-s.Price)*b.Time.Sub(s.From).Seconds()/span, ch, stTrend)
			}
		}
	}
	for i, b := range bars {
		st := stUp
		if b.Close < b.Open {
			st = stDown
		}
		if o.ByPosition {
			var end time.Time // when the next candle starts; zero for the newest
			if i+1 < len(bars) {
				end = bars[i+1].Time
			}
			st = heldStyle(o.Positions, b.Time, end)
		}
		bodyLo, bodyHi := toHalf(math.Min(b.Open, b.Close)), toHalf(math.Max(b.Open, b.Close))
		wickLo, wickHi := toHalf(b.Low), toHalf(b.High)
		for r := wickLo / 2; r <= wickHi/2; r++ {
			lower, upper := 2*r, 2*r+1
			inLower, inUpper := lower >= bodyLo && lower <= bodyHi, upper >= bodyLo && upper <= bodyHi
			var ch rune
			switch {
			case o.Wide && (inLower || inUpper):
				ch = '█' // whole cells: half blocks leave ragged edges on small screens
			case inLower && inUpper:
				ch = '█'
			case inUpper:
				ch = '▀'
			case inLower:
				ch = '▄'
			default:
				ch = '│'
			}
			grid[r][i+offset] = cell{ch, st}
		}
	}
	for _, i := range breaks {
		if r := toRow(bars[i].High) + 1; i >= 0 && r < plotRows {
			grid[r][i+offset] = cell{'↑', stTrend}
		}
	}
	placeMarkers(grid, bars, o.Markers, offset, toRow)

	// Lines are stored bottom-up in grid; output is top-down.
	var tags []tag
	for n, line := range emas {
		if v := line[len(line)-1]; !math.IsNaN(v) {
			tags = append(tags, tag{v, fmt.Sprintf("◄ %s%d %s", o.average(), o.EMAs[n], format(v)), emaStyle(n)})
		}
	}
	for _, g := range o.Guides { // only those on the chart get a label
		if at := bars[len(bars)-1].Time; g.At(at) >= lo && g.At(at) <= hi {
			tags = append(tags, tag{g.At(at), guideText(g, at, format), guideStyle(g.Span)})
		}
	}
	labels := placeLabels(o.Levels, bars[len(bars)-1].Close, plotRows, toRow, format, tags...)
	out := make([]string, 0, o.Height)
	if o.Legend {
		out = append(out, legend(o, format, o.Width))
	}
	for r := plotRows - 1; r >= 0; r-- {
		axis := strings.Repeat(" ", axisWidth)
		if (plotRows-1-r)%2 == 0 {
			price := lo + (float64(2*r)+0.5)/float64(halfRows-1)*(hi-lo)
			axis = padLeft(format(price), axisWidth)
		}
		var sb strings.Builder
		sb.WriteString(styles[stAxis].Sprint(axis + " ┤"))
		sb.WriteString(strings.Repeat(" ", spare) + renderRow(grid[r], wide))
		if l, ok := labels[r]; ok {
			sb.WriteString(" " + styles[l.st].Sprint(l.text))
		}
		out = append(out, sb.String())
	}
	out = append(out, timeAxis(bars, axisWidth+spare, offset, plotCols, wide, o.TimeFormat))
	return out
}

func placeMarkers(grid [][]cell, bars []strategy.Bar, markers []Marker, offset int, toRow func(float64) int) {
	if len(bars) == 0 {
		return
	}
	colFor := func(t time.Time) int {
		if t.Before(bars[0].Time) {
			return -1
		}
		col := sort.Search(len(bars), func(i int) bool { return bars[i].Time.After(t) }) - 1
		return col
	}
	rows := len(grid)
	for _, m := range markers {
		i := colFor(m.Time)
		if i < 0 {
			continue
		}
		c := i + offset
		b := bars[i]
		switch m.Kind {
		case MarkEntryLong:
			if r := toRow(b.Low) - 1; r >= 0 {
				grid[r][c] = cell{'▲', stUp}
			}
		case MarkEntryShort:
			if r := toRow(b.High) + 1; r < rows {
				grid[r][c] = cell{'▼', stDown}
			}
		case MarkExitWin:
			grid[toRow(m.Price)][c] = cell{'◆', stTarget}
		case MarkExitLoss:
			grid[toRow(m.Price)][c] = cell{'✕', stStop}
		}
	}
}

type rowLabel struct {
	text string
	st   style
}

// placeLabels gives each level its own row, nudging labels that would collide.
func placeLabels(levels []Level, last float64, rows int, toRow func(float64) int, format func(float64) string, tags ...tag) map[int]rowLabel {
	type item struct {
		row   int
		label rowLabel
	}
	items := []item{{toRow(last), rowLabel{"◄ " + format(last), stLast}}}
	for _, l := range levels {
		items = append(items, item{toRow(l.Price), rowLabel{labelText(l, format), levelStyle(l.Kind)}})
	}
	for _, t := range tags { // after the trade's levels, which matter more when rows run out
		items = append(items, item{toRow(t.price), rowLabel{t.text, t.st}})
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].row > items[j].row })
	out := map[int]rowLabel{}
	for _, it := range items {
		r := it.row
		for d := 0; d < rows; d++ { // try the nearest free row, below first then above
			if cand := it.row - d; cand >= 0 {
				if _, used := out[cand]; !used {
					r = cand
					break
				}
			}
			if cand := it.row + d; cand < rows {
				if _, used := out[cand]; !used {
					r = cand
					break
				}
			}
		}
		out[r] = it.label
	}
	return out
}

func labelText(l Level, format func(float64) string) string {
	return "◄ " + l.Label + " " + format(l.Price)
}

func levelStyle(k LevelKind) style {
	switch k {
	case LevelStop:
		return stStop
	case LevelTarget:
		return stTarget
	}
	return stEntry
}

// widen draws one candle-wide cell at three characters: a body with a gap on each side, a
// centred wick or symbol, or a continued line.
func widen(ch rune) []rune {
	switch ch {
	case '█':
		return []rune{'▐', '█', '▌'}
	case '╌', '┄', '┈', '━', '─', ' ':
		return []rune{ch, ch, ch}
	}
	return []rune{' ', ch, ' '}
}

func renderRow(row []cell, wide int) string {
	var sb strings.Builder
	var run []rune
	cur := stNone
	flush := func() {
		if len(run) == 0 {
			return
		}
		if cur == stNone {
			sb.WriteString(string(run))
		} else {
			sb.WriteString(styles[cur].Sprint(string(run)))
		}
		run = run[:0]
	}
	for _, c := range row {
		if c.st != cur {
			flush()
			cur = c.st
		}
		if wide == 3 {
			run = append(run, widen(c.ch)...)
		} else {
			run = append(run, c.ch)
		}
	}
	flush()
	return sb.String()
}

func timeAxis(bars []strategy.Bar, axisWidth, offset, plotCols, wide int, layout string) string {
	if layout == "" {
		layout = "15:04"
	}
	labelLen := len(layout)
	step := labelLen + 6
	line := []rune(strings.Repeat(" ", plotCols*wide))
	for c := plotCols*wide - labelLen; c >= 0; c -= step {
		i := c/wide - offset // the candle under the label's first character
		if i < 0 {
			break
		}
		for k, ch := range bars[i].Time.Format(layout) {
			if c+k < len(line) {
				line[c+k] = ch
			}
		}
	}
	return styles[stAxis].Sprint(strings.Repeat(" ", axisWidth+2) + string(line))
}

// sma has NaN until there are enough candles, which put leaves off the chart.
func sma(bars []strategy.Bar, period int) []float64 {
	out, sum := make([]float64, len(bars)), 0.0
	for i, b := range bars {
		sum += b.Close
		if i >= period {
			sum -= bars[i-period].Close
		}
		out[i] = math.NaN()
		if i >= period-1 {
			out[i] = sum / float64(period)
		}
	}
	return out
}

func ema(bars []strategy.Bar, period int) []float64 {
	out := make([]float64, len(bars))
	k := 2.0 / (float64(period) + 1)
	for i, b := range bars {
		if i == 0 {
			out[i] = b.Close
			continue
		}
		out[i] = b.Close*k + out[i-1]*(1-k)
	}
	return out
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func padLeft(s string, w int) string {
	if n := len(s); n < w {
		return strings.Repeat(" ", w-n) + s
	}
	return s
}

// tag is a right-hand label with no line of its own.
type tag struct {
	price float64
	text  string
	st    style
}

func emaStyle(n int) style {
	if n == 0 {
		return stEMA
	}
	return stEMA2
}

// legend names each line in its own colour, leaving out what doesn't fit.
func legend(o Options, format func(float64) string, width int) string {
	var sb strings.Builder
	used := 0
	add := func(st style, text string) {
		if n := len([]rune(text)) + 2; used+n <= width {
			sb.WriteString("  " + styles[st].Sprint(text))
			used += n
		}
	}
	for n, p := range o.EMAs {
		add(emaStyle(n), fmt.Sprintf("•• %s %d", o.average(), p))
	}
	if o.Average > 0 {
		add(stAverage, "┄┄ 50-day avg "+format(o.Average))
	}
	if o.Trendlines {
		add(stTrend, "╱╲ trendlines ↑ break")
	}
	if len(o.Guides) > 0 {
		add(stGuide8h, "┈┈ 8h")
		add(stGuideD, "┈┈ daily")
		add(stGuideW, "━━ weekly line")
	}
	if o.ByPosition {
		add(stFlat, "█ no trade")
		add(stUp, "█ long")
		add(stDown, "█ short")
	}
	add(stUp, "▲ buy")
	add(stTarget, "◆ win")
	add(stStop, "✕ loss")
	return sb.String()
}

// heldStyle colours the candle running from start to end by the trade held during it.
func heldStyle(positions []Position, start, end time.Time) style {
	st := stFlat
	for _, p := range positions {
		if !end.IsZero() && !p.From.Before(end) || !p.To.IsZero() && p.To.Before(start) {
			continue
		}
		if !p.Short {
			return stUp
		}
		st = stDown
	}
	return st
}

func guideStyle(span string) style {
	switch span {
	case "D":
		return stGuideD
	case "W":
		return stGuideW
	}
	return stGuide8h
}

func guideText(g strategy.Guide, at time.Time, format func(float64) string) string {
	return "◄ " + g.Name + " " + format(g.At(at))
}

// Held says what was held during the candle from start to end: 1 long, -1 short, 0 nothing.
// A zero end means the newest candle.
func Held(positions []Position, start, end time.Time) int {
	switch heldStyle(positions, start, end) {
	case stUp:
		return 1
	case stDown:
		return -1
	}
	return 0
}
