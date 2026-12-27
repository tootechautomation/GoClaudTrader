// Package market supplies candles to the monitor. Every source here is read-only:
// public market data, no API keys, and no ability to place orders.
package market

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"trendtraderv2025/m/v2/config"
	"trendtraderv2025/m/v2/strategy"
)

// CloseGrace is how long after its end time a candle is still treated as forming.
// It gives the exchange a moment to finalise the candle before it is relied on.
const CloseGrace = 2 * time.Second

// Snapshot is what a feed currently knows about one symbol.
type Snapshot struct {
	Closed  []strategy.Bar // completed candles, oldest first; may be only the newest ones
	Forming *strategy.Bar  // the candle still in progress, if any
	Last    float64        // latest price
}

// Feed is a source of candles.
type Feed interface {
	Name() string             // label shown on screen, e.g. "Kraken"
	Simulated() bool          // true when prices are made up for testing
	Interval() time.Duration  // duration of one candle
	PollEvery() time.Duration // how often Fetch should be called
	Fetch(ctx context.Context, symbol string) (Snapshot, error)
}

// Timeframes lists every candle size the app offers, shortest first.
var Timeframes = []string{"5s", "1m", "5m", "15m", "1h", "4h", "8h", "12h", "1d"}

// TimeframeDuration returns the length of a timeframe, and false if it isn't offered.
func TimeframeDuration(tf string) (time.Duration, bool) {
	switch tf {
	case "5s":
		return 5 * time.Second, true
	case "1m":
		return time.Minute, true
	case "5m":
		return 5 * time.Minute, true
	case "15m":
		return 15 * time.Minute, true
	case "1h":
		return time.Hour, true
	case "4h":
		return 4 * time.Hour, true
	case "8h":
		return 8 * time.Hour, true
	case "12h":
		return 12 * time.Hour, true
	case "1d":
		return 24 * time.Hour, true
	}
	return 0, false
}

func checkTimeframe(tf string) (time.Duration, error) {
	d, ok := TimeframeDuration(tf)
	if !ok {
		return 0, fmt.Errorf("unknown timeframe %q: use one of %s", tf, strings.Join(Timeframes, ", "))
	}
	return d, nil
}

// Set holds the feeds the monitor reads, and can build more on demand for the chart.
type Set struct {
	Trend Feed
	Swing map[string]Feed // by timeframe
	Trail map[string]Feed // by timeframe
	Line  map[string]Feed // trendline breakouts: their own, as a feed serves one reader
	build func(tf string, poll time.Duration) (Feed, error)
}

// Build makes a new feed for a timeframe. Feeds remember which candles they've
// delivered, so each reader needs its own.
func (s Set) Build(tf string, poll time.Duration) (Feed, error) {
	if s.build == nil {
		return nil, fmt.Errorf("%s candles are not available", tf)
	}
	return s.build(tf, poll)
}

// New builds the feeds selected in the config. They share one connection pool and one
// request limiter, so adding timeframes can't push total traffic past the limit.
func New(m config.MonitorConfig) (Set, error) {
	// Keep a connection open per symbol, so each poll skips the TCP and TLS setup.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = 16
	// The time limit starts when a request is sent, not while it waits its turn: with many
	// charts the queue alone can be longer than any one request should take.
	client := &http.Client{Transport: &limitedTransport{base: transport, gap: requestGap, timeout: requestTimeout}}

	set := Set{Swing: map[string]Feed{}, Trail: map[string]Feed{}, Line: map[string]Feed{}}
	switch strings.ToLower(m.Source) {
	case "test":
		sim := NewSimulated(m.Symbols, time.Duration(m.TestBarSeconds)*time.Second, time.Now())
		set.build = func(tf string, _ time.Duration) (Feed, error) {
			if _, err := checkTimeframe(tf); err != nil {
				return nil, err
			}
			return sim.ForTimeframe(tf), nil
		}
	case "kraken":
		set.build = func(tf string, poll time.Duration) (Feed, error) {
			return krakenFeed(m.KrakenBaseURL, tf, poll, client)
		}
	case "weex":
		set.build = func(tf string, poll time.Duration) (Feed, error) {
			return weexFeed(m.WeexBaseURL, tf, poll, client)
		}
	case "okx":
		set.build = func(tf string, poll time.Duration) (Feed, error) {
			return okxFeed(m.OKXBaseURL, tf, poll, client)
		}
	case "kalshi":
		set.build = func(tf string, poll time.Duration) (Feed, error) {
			return kalshiFeed(m.KalshiBaseURL, tf, poll, client)
		}
	default:
		return set, fmt.Errorf("unknown source %q: use \"weex\", \"okx\", \"kalshi\", \"kraken\" or \"test\"", m.Source)
	}

	var err error
	if set.Trend, err = set.build(m.Timeframe, time.Duration(m.PollSeconds)*time.Second); err != nil {
		return set, err
	}
	if m.Swing.Enabled {
		for _, tf := range m.Swing.Timeframes {
			if set.Swing[tf], err = set.build(tf, time.Duration(m.Swing.PollSeconds)*time.Second); err != nil {
				return set, err
			}
		}
	}
	if m.Trail.Enabled {
		for _, tf := range m.Trail.Timeframes {
			if set.Trail[tf], err = set.build(tf, time.Duration(m.Trail.PollSeconds)*time.Second); err != nil {
				return set, err
			}
		}
		for _, tf := range m.Trail.LineTimeframes {
			if set.Line[tf], err = set.build(tf, time.Duration(m.Trail.PollSeconds)*time.Second); err != nil {
				return set, err
			}
		}
	}
	return set, nil
}

// krakenFeed picks how to supply a timeframe: Kraken's candles where it has them, its
// trades for 5s, and combined 4h candles for 8h and 12h.
func krakenFeed(base, tf string, poll time.Duration, client *http.Client) (Feed, error) {
	d, err := checkTimeframe(tf)
	if err != nil {
		return nil, err
	}
	switch tf {
	case "5s":
		return NewKrakenTrades(base, d, poll, client), nil
	case "8h", "12h":
		four, err := NewKraken(base, 4*time.Hour, poll, client)
		if err != nil {
			return nil, err
		}
		return NewCombined(four, d), nil
	}
	return NewKraken(base, d, poll, client)
}

// weexFeed works the same way, except that 5s has no source here.
func weexFeed(base, tf string, poll time.Duration, client *http.Client) (Feed, error) {
	d, err := checkTimeframe(tf)
	if err != nil {
		return nil, err
	}
	switch tf {
	case "5s":
		return nil, fmt.Errorf("5s candles are not available from WEEX; use kraken or a longer timeframe")
	case "8h", "12h":
		four, err := NewWeex(base, 4*time.Hour, poll, client)
		if err != nil {
			return nil, err
		}
		return NewCombined(four, d), nil
	}
	return NewWeex(base, d, poll, client)
}

// okxFeed works the same way as weexFeed.
func okxFeed(base, tf string, poll time.Duration, client *http.Client) (Feed, error) {
	d, err := checkTimeframe(tf)
	if err != nil {
		return nil, err
	}
	switch tf {
	case "5s":
		return nil, fmt.Errorf("5s candles are not available from OKX; use kraken or a longer timeframe")
	case "8h", "12h":
		four, err := NewOKX(base, 4*time.Hour, poll, client)
		if err != nil {
			return nil, err
		}
		return NewCombined(four, d), nil
	}
	return NewOKX(base, d, poll, client)
}

// kalshiFeed combines Kalshi's 1m and 1h candles into the other sizes, loading enough of
// them for the strategies to start straight away.
func kalshiFeed(base, tf string, poll time.Duration, client *http.Client) (Feed, error) {
	d, err := checkTimeframe(tf)
	if err != nil {
		return nil, err
	}
	if tf == "5s" {
		return nil, fmt.Errorf("5s candles are not available from Kalshi; use kraken or a longer timeframe")
	}
	unit := time.Hour
	if d < time.Hour {
		unit = time.Minute
	}
	history := 600 * int(d/unit)
	if d == time.Hour {
		history = 1400 // the 50-day average on 1h candles needs 1200
	}
	feed, err := NewKalshi(base, unit, poll, history, client)
	if err != nil {
		return nil, err
	}
	if d == unit {
		return feed, nil
	}
	return NewCombined(feed, d), nil
}

// requestTimeout is how long one request may take once sent.
const requestTimeout = 15 * time.Second

// requestGap spaces out requests to a public API: about one per second overall.
const requestGap = time.Second

// limitedTransport spaces requests apart, across every feed sharing it. It only
// spaces when they start, so one slow response can't hold up the others.
type limitedTransport struct {
	base http.RoundTripper
	gap  time.Duration

	timeout time.Duration // per request, from when it is sent; 0 = no limit
	mu      sync.Mutex
	next    time.Time
}

func (l *limitedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	l.mu.Lock()
	now := time.Now()
	if l.next.Before(now) {
		l.next = now
	}
	wait := l.next.Sub(now)
	l.next = l.next.Add(l.gap)
	l.mu.Unlock()
	if wait > 0 {
		select {
		case <-req.Context().Done():
			return nil, req.Context().Err()
		case <-time.After(wait):
		}
	}
	if l.timeout <= 0 {
		return l.base.RoundTrip(req)
	}
	ctx, cancel := context.WithTimeout(req.Context(), l.timeout)
	resp, err := l.base.RoundTrip(req.WithContext(ctx))
	if err != nil {
		cancel()
		return nil, err
	}
	resp.Body = &cancelOnClose{ReadCloser: resp.Body, cancel: cancel}
	return resp, nil
}

// cancelOnClose ends a request's time limit once its reply has been read.
type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelOnClose) Close() error {
	defer c.cancel()
	return c.ReadCloser.Close()
}

// candleCursor remembers, per symbol, the newest closed candle already delivered,
// so that polls after the first only ask for what is new.
type candleCursor struct {
	mu   sync.Mutex
	last map[string]time.Time
}

func (c *candleCursor) get(symbol string) (time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	t, ok := c.last[symbol]
	return t, ok
}

func (c *candleCursor) advance(symbol string, snap Snapshot) {
	if n := len(snap.Closed); n > 0 {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.last == nil {
			c.last = map[string]time.Time{}
		}
		c.last[symbol] = snap.Closed[n-1].Time
	}
}

// drainClose reads any remainder of a response so its connection can be reused.
func drainClose(body io.ReadCloser) {
	_, _ = io.Copy(io.Discard, body)
	body.Close()
}

// buildSnapshot sorts and de-duplicates raw candles, drops invalid ones, and
// separates the in-progress candle from the completed ones. An empty result is an
// error unless incremental is set: then it just means nothing new has traded yet.
func buildSnapshot(bars []strategy.Bar, interval time.Duration, now time.Time, incremental bool) (Snapshot, error) {
	sort.SliceStable(bars, func(i, j int) bool { return bars[i].Time.Before(bars[j].Time) })
	var snap Snapshot
	for i, b := range bars {
		if i+1 < len(bars) && bars[i+1].Time.Equal(b.Time) {
			continue // keep the later copy
		}
		if b.Open <= 0 || b.High <= 0 || b.Low <= 0 || b.Close <= 0 || b.High < b.Low {
			continue
		}
		if b.Time.Add(interval + CloseGrace).After(now) {
			forming := b
			snap.Forming = &forming
			continue
		}
		snap.Closed = append(snap.Closed, b)
	}
	switch {
	case snap.Forming != nil:
		snap.Last = snap.Forming.Close
	case len(snap.Closed) > 0:
		snap.Last = snap.Closed[len(snap.Closed)-1].Close
	case !incremental:
		return snap, fmt.Errorf("response contained no usable candles")
	}
	return snap, nil
}

func get(ctx context.Context, client *http.Client, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "GoTrendTrader-Monitor/1.0")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		// Drop the URL from the message: it would fill the status line on screen.
		var urlErr *neturl.Error
		if errors.As(err, &urlErr) {
			if urlErr.Timeout() {
				return nil, fmt.Errorf("request timed out")
			}
			return nil, urlErr.Err
		}
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		drainClose(resp.Body)
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return resp, nil
}
