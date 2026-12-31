package web

import (
	"context"
	"math"
	"slices"
	"sync"
	"time"

	"trendtraderv2025/m/v2/chart"
	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/monitor"
	"trendtraderv2025/m/v2/strategy"
	"trendtraderv2025/m/v2/trend"
	"trendtraderv2025/m/v2/ui"
)

const (
	maxBars      = 1000 // kept for a timeframe no strategy reads
	breakBars    = 300  // how far back closes above a falling line are marked
	minRefetch   = 10 * time.Second
	fetchTimeout = 20 * time.Second
)

// loader fetches candles for timeframes no strategy reads, only while a page asks for them.
type loader struct {
	build func(tf string, poll time.Duration) (market.Feed, error)

	mu    sync.Mutex
	feeds map[string]market.Feed
	data  map[string]*loaded
}

type loaded struct {
	monitor.ChartData
	at time.Time
}

func (l *loader) get(ctx context.Context, symbol, tf string) monitor.ChartData {
	l.mu.Lock()
	defer l.mu.Unlock()
	key := symbol + "|" + tf
	d := l.data[key]
	if d == nil {
		d = &loaded{ChartData: monitor.ChartData{Symbol: symbol, Timeframe: tf}}
		l.data[key] = d
	}
	if time.Since(d.at) < minRefetch || l.build == nil {
		return d.ChartData
	}
	feed := l.feeds[tf]
	if feed == nil {
		var err error
		if feed, err = l.build(tf, 5*time.Second); err != nil {
			d.Err, d.at = err.Error(), time.Now()
			return d.ChartData
		}
		l.feeds[tf] = feed
	}
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	snap, err := feed.Fetch(ctx, symbol)
	d.at = time.Now()
	if err != nil {
		d.Err = err.Error()
		return d.ChartData
	}
	// A feed hands over only what is new, so keep what came before. Copied, as a reply
	// still being written may hold the old slice.
	bars := slices.Clone(d.Bars)
	for _, b := range snap.Closed {
		if n := len(bars); n == 0 || b.Time.After(bars[n-1].Time) {
			bars = append(bars, b)
		}
	}
	d.Bars = bars[max(0, len(bars)-maxBars):]
	d.Interval, d.Forming, d.Err, d.Loaded = feed.Interval(), snap.Forming, "", true
	if snap.Last > 0 {
		d.Last = snap.Last
	}
	return d.ChartData
}

// held returns a strategy's candles if one reads this timeframe.
func held(v monitor.View, symbol, tf string) (monitor.ChartData, bool) {
	out, found := monitor.ChartData{Symbol: symbol, Timeframe: tf}, false
	for _, sv := range v.Symbols {
		// Several strategies read the same candles; take the longest history.
		if sv.Symbol == symbol && sv.Timeframe == tf && (!found || len(sv.Bars) > len(out.Bars)) {
			out.Bars, out.Forming, out.Interval, out.Last, out.Loaded, found = sv.Bars, sv.Forming, sv.Interval, sv.Last, true, true
		}
	}
	return out, found
}

type line struct {
	T int64   `json:"t"` // the candle it starts at
	P float64 `json:"p"`
	S float64 `json:"s"` // change per candle
}

type mark struct {
	T     int64   `json:"t"`
	Price float64 `json:"price"`
	Kind  int     `json:"kind"` // chart.MarkerKind
}

type level struct {
	Price float64 `json:"price"`
	Label string  `json:"label"`
	Kind  int     `json:"kind"` // chart.LevelKind
}

type picture struct {
	// [time, open, high, low, close, volume, held, broke a line, guides…]
	Rows    [][]float64 `json:"rows"`
	Average float64     `json:"average"` // of daily closes over 50 days; 0 = not enough candles
	Lines   []line      `json:"lines"`
	Guides  []string    `json:"guides"`
	Levels  []level     `json:"levels"`
	Marks   []mark      `json:"marks"`
	Context []string    `json:"context"`
	Error   string      `json:"error"`

	Channels []trend.Channel `json:"channels"` // found over the whole history, for reading only
}

// draw works out the chart from the same choices the terminal makes, sending candles from
// the time since on.
func draw(v monitor.View, data monitor.ChartData, since int64) picture {
	o := ui.ChartOptions(v, data)
	p := picture{Rows: [][]float64{}, Average: o.Average, Lines: []line{}, Guides: []string{}, Levels: []level{},
		Marks: []mark{}, Context: ui.Context(v, data.Symbol), Channels: []trend.Channel{}}
	if data.Err != "" && len(data.Bars) == 0 {
		p.Error = data.Timeframe + " candles unavailable: " + data.Err
	}
	closed := data.Bars
	bars := closed
	if f := data.Forming; f != nil && (len(closed) == 0 || f.Time.After(closed[len(closed)-1].Time)) {
		bars = append(slices.Clone(closed), *f)
	}
	if len(bars) == 0 {
		return p
	}
	p.Channels = append(p.Channels, trend.Cached("web|"+data.Symbol+"|"+data.Timeframe, closed, data.Interval)...)
	for _, g := range o.Guides {
		p.Guides = append(p.Guides, g.Name)
	}
	first, _ := slices.BinarySearchFunc(bars, since, func(b strategy.Bar, t int64) int { return int(b.Time.Unix() - t) })
	for i := first; i < len(bars); i++ {
		b := bars[i]
		var end time.Time
		if i+1 < len(bars) {
			end = bars[i+1].Time
		}
		broke := 0.0
		if i < len(closed) && i >= len(bars)-breakBars && strategy.BrokeFallingLine(closed[:i+1], 0) {
			broke = 1
		}
		row := []float64{float64(b.Time.Unix()), b.Open, b.High, b.Low, b.Close, b.Volume,
			float64(chart.Held(o.Positions, b.Time, end)), broke}
		for _, g := range o.Guides {
			at := g.At(b.Time)
			if math.IsNaN(at) || math.IsInf(at, 0) {
				at = 0
			}
			row = append(row, at)
		}
		p.Rows = append(p.Rows, row)
	}
	upper, hasUpper := strategy.SwingLine(closed, true)
	lower, hasLower := strategy.SupportLine(closed)
	for n, t := range []strategy.Trendline{upper, lower} {
		if n == 0 && !hasUpper || n == 1 && !hasLower {
			continue
		}
		p.Lines = append(p.Lines, line{T: closed[t.From].Time.Unix(), P: t.Price, S: t.Slope})
	}
	for _, l := range o.Levels {
		p.Levels = append(p.Levels, level{Price: l.Price, Label: l.Label, Kind: int(l.Kind)})
	}
	for _, m := range o.Markers {
		p.Marks = append(p.Marks, mark{T: m.Time.Unix(), Price: m.Price, Kind: int(m.Kind)})
	}
	return p
}
