// Package chart draws candlestick charts as text for the terminal.
package chart

import (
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

// Options describes one chart.
type Options struct {
	Bars        []strategy.Bar // closed candles, oldest first
	Forming     *strategy.Bar  // candle in progress, drawn last
	Width       int
	Height      int // rows including the time axis
	EMAPeriod   int // 0 hides the EMA
	Levels      []Level
	Markers     []Marker
	FormatPrice func(float64) string
	TimeFormat  string
}

type style int

const (
	stNone style = iota
	stUp
	stDown
	stEMA
	stEntry
	stStop
	stTarget
	stAxis
	stLast
)

var styles = map[style]*color.Color{
	stNone:   color.New(color.Reset),
	stUp:     color.New(color.FgHiGreen),
	stDown:   color.New(color.FgHiRed),
	stEMA:    color.New(color.FgYellow),
	stEntry:  color.New(color.FgHiCyan),
	stStop:   color.New(color.FgRed),
	stTarget: color.New(color.FgGreen),
	stAxis:   color.New(color.FgHiBlack),
	stLast:   color.New(color.FgHiWhite, color.Bold),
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
	plotRows := o.Height - 1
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

	// EMA is computed on all bars so the visible part is properly seeded.
	var emas []float64
	if o.EMAPeriod > 0 {
		emas = ema(bars, o.EMAPeriod)
	}
	if len(bars) > plotCols {
		if emas != nil {
			emas = emas[len(bars)-plotCols:]
		}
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
	for i := range emas {
		if r := toRow(emas[i]); grid[r][i+offset].ch == ' ' || grid[r][i+offset].ch == '╌' {
			grid[r][i+offset] = cell{'·', stEMA}
		}
	}
	for i, b := range bars {
		st := stUp
		if b.Close < b.Open {
			st = stDown
		}
		bodyLo, bodyHi := toHalf(math.Min(b.Open, b.Close)), toHalf(math.Max(b.Open, b.Close))
		wickLo, wickHi := toHalf(b.Low), toHalf(b.High)
		for r := wickLo / 2; r <= wickHi/2; r++ {
			lower, upper := 2*r, 2*r+1
			inLower, inUpper := lower >= bodyLo && lower <= bodyHi, upper >= bodyLo && upper <= bodyHi
			var ch rune
			switch {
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
	placeMarkers(grid, bars, o.Markers, offset, toRow)

	// Lines are stored bottom-up in grid; output is top-down.
	labels := placeLabels(o.Levels, bars[len(bars)-1].Close, plotRows, toRow, format)
	out := make([]string, 0, o.Height)
	for r := plotRows - 1; r >= 0; r-- {
		axis := strings.Repeat(" ", axisWidth)
		if (plotRows-1-r)%2 == 0 {
			price := lo + (float64(2*r)+0.5)/float64(halfRows-1)*(hi-lo)
			axis = padLeft(format(price), axisWidth)
		}
		var sb strings.Builder
		sb.WriteString(styles[stAxis].Sprint(axis + " ┤"))
		sb.WriteString(renderRow(grid[r]))
		if l, ok := labels[r]; ok {
			sb.WriteString(" " + styles[l.st].Sprint(l.text))
		}
		out = append(out, sb.String())
	}
	out = append(out, timeAxis(bars, axisWidth, offset, plotCols, o.TimeFormat))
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
func placeLabels(levels []Level, last float64, rows int, toRow func(float64) int, format func(float64) string) map[int]rowLabel {
	type item struct {
		row   int
		label rowLabel
	}
	items := []item{{toRow(last), rowLabel{"◄ " + format(last), stLast}}}
	for _, l := range levels {
		items = append(items, item{toRow(l.Price), rowLabel{labelText(l, format), levelStyle(l.Kind)}})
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

func renderRow(row []cell) string {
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
		run = append(run, c.ch)
	}
	flush()
	return sb.String()
}

func timeAxis(bars []strategy.Bar, axisWidth, offset, plotCols int, layout string) string {
	if layout == "" {
		layout = "15:04"
	}
	labelLen := len(layout)
	step := labelLen + 6
	line := []rune(strings.Repeat(" ", plotCols))
	for c := plotCols - labelLen; c >= 0; c -= step {
		i := c - offset
		if i < 0 {
			break
		}
		for k, ch := range bars[i].Time.Format(layout) {
			if c+k < plotCols {
				line[c+k] = ch
			}
		}
	}
	return styles[stAxis].Sprint(strings.Repeat(" ", axisWidth+2) + string(line))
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
