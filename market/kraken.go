package market

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"trendtraderv2025/m/v2/strategy"
)

// Kraken reads candles from Kraken's public OHLC endpoint (no API key).
// https://docs.kraken.com/api/docs/rest-api/get-ohlc-data
type Kraken struct {
	base     string
	interval time.Duration
	poll     time.Duration
	client   *http.Client
	now      func() time.Time
	cursor   candleCursor
}

var krakenIntervals = map[int]bool{1: true, 5: true, 15: true, 30: true, 60: true, 240: true, 1440: true}

// NewKraken validates the candle interval and returns a Kraken feed.
func NewKraken(base string, interval, poll time.Duration, client *http.Client) (*Kraken, error) {
	if !krakenIntervals[int(interval.Minutes())] {
		return nil, fmt.Errorf("kraken does not offer %v candles (use 1, 5, 15, 30, 60, 240 or 1440 minutes)", interval)
	}
	return &Kraken{base: strings.TrimRight(base, "/"), interval: interval, poll: poll, client: client, now: time.Now}, nil
}

func (k *Kraken) Name() string             { return "Kraken" }
func (k *Kraken) Simulated() bool          { return false }
func (k *Kraken) Interval() time.Duration  { return k.interval }
func (k *Kraken) PollEvery() time.Duration { return k.poll }

// krakenPair converts "BTC/USD" to Kraken's "XBTUSD".
func krakenPair(symbol string) string {
	s := strings.ToUpper(strings.ReplaceAll(symbol, "/", ""))
	if strings.HasPrefix(s, "BTC") {
		s = "XBT" + strings.TrimPrefix(s, "BTC")
	}
	return s
}

// Fetch returns recent candles for symbol.
func (k *Kraken) Fetch(ctx context.Context, symbol string) (Snapshot, error) {
	q := url.Values{"pair": {krakenPair(symbol)}, "interval": {strconv.Itoa(int(k.interval.Minutes()))}}
	last, incremental := k.cursor.get(symbol)
	if incremental {
		// The first poll loads history. After that, ask only for newer candles: a few
		// rows rather than 720. "since" also returns anything missed during an outage.
		q.Set("since", strconv.FormatInt(last.Unix(), 10))
	}
	resp, err := get(ctx, k.client, k.base+"/0/public/OHLC?"+q.Encode())
	if err != nil {
		return Snapshot{}, err
	}
	defer drainClose(resp.Body)

	var body struct {
		Error  []string                   `json:"error"`
		Result map[string]json.RawMessage `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return Snapshot{}, fmt.Errorf("bad response: %w", err)
	}
	if len(body.Error) > 0 {
		return Snapshot{}, fmt.Errorf("kraken: %s", strings.Join(body.Error, "; "))
	}
	for key, raw := range body.Result { // the pair key varies ("XXBTZUSD"); the only other key is "last"
		if key == "last" {
			continue
		}
		bars, err := parseKrakenRows(raw)
		if err != nil {
			return Snapshot{}, err
		}
		snap, err := buildSnapshot(bars, k.interval, k.now(), incremental)
		if err == nil {
			k.cursor.advance(symbol, snap)
		}
		return snap, err
	}
	return Snapshot{}, fmt.Errorf("kraken: no data for %s", symbol)
}

// Rows look like: [time, "open", "high", "low", "close", "vwap", "volume", count]
func parseKrakenRows(raw json.RawMessage) ([]strategy.Bar, error) {
	var rows [][]json.RawMessage
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, fmt.Errorf("bad candle data: %w", err)
	}
	bars := make([]strategy.Bar, 0, len(rows))
	for _, r := range rows {
		if len(r) < 7 {
			continue
		}
		ts, err1 := rawFloat(r[0])
		o, err2 := rawFloat(r[1])
		h, err3 := rawFloat(r[2])
		l, err4 := rawFloat(r[3])
		c, err5 := rawFloat(r[4])
		v, err6 := rawFloat(r[6])
		if err1 != nil || err2 != nil || err3 != nil || err4 != nil || err5 != nil || err6 != nil {
			continue
		}
		bars = append(bars, strategy.Bar{Time: time.Unix(int64(ts), 0), Open: o, High: h, Low: l, Close: c, Volume: v})
	}
	return bars, nil
}

// rawFloat reads a JSON value that may be a number or a numeric string.
func rawFloat(raw json.RawMessage) (float64, error) {
	return strconv.ParseFloat(strings.Trim(string(raw), `" `), 64)
}
