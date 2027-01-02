package judge

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"trendtraderv2025/m/v2/strategy"
)

const (
	refreshEvery = 5 * time.Minute
	newsEvery    = time.Minute
	staleAfter   = time.Hour     // readings older than this count as unknown
	newsFor      = 6 * time.Hour // how long a headline bears on orders
)

// The coins testing covered. Other symbols get their readings and headlines recorded, but
// their size is left alone: the limits were set on these.
var tested = []string{"BTC", "ETH", "SOL", "DOGE", "BNB", "ZEC"}

// Sources are the public addresses read. No key or account is needed for any of them.
type Sources struct {
	OKX   string
	Greed string
	Feeds []string // RSS
}

// DefaultSources are the standard addresses.
func DefaultSources(okx string) Sources {
	return Sources{OKX: okx, Greed: "https://api.alternative.me/fng/?limit=1", Feeds: []string{
		"https://cointelegraph.com/rss",
		"https://feeds.bbci.co.uk/news/world/rss.xml",
		"https://feeds.finance.yahoo.com/rss/2.0/headline?s=SOXL,NVDA,BTC-USD&region=US&lang=en-US",
	}}
}

type story struct {
	title string
	at    time.Time
}

// Desk keeps the live readings and headlines, and judges orders with them.
type Desk struct {
	Notify func(text string) // adverse headlines, once each; may be nil
	// Story is called once for each new headline, with the symbol it bears on; may be nil.
	Story func(symbol, title string)
	// Fresh is called once for each new headline, whatever it is about; may be nil.
	Fresh func(title string)

	src    Sources
	client *http.Client

	mu       sync.Mutex
	readings map[string]Readings
	at       map[string]time.Time
	stories  []story
	told     map[string]bool
	seen     map[string]bool // headlines already passed to Story
	problem  string
}

// NewDesk makes a desk.
func NewDesk(src Sources) *Desk {
	return &Desk{src: src, client: &http.Client{Timeout: 10 * time.Second}, readings: map[string]Readings{}, at: map[string]time.Time{}, told: map[string]bool{}, seen: map[string]bool{}}
}

// Run keeps the headlines and readings fresh until ctx ends.
func (d *Desk) Run(ctx context.Context) {
	last := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(newsEvery):
			if time.Since(last) >= refreshEvery {
				last = time.Now()
				d.Refresh(ctx)
			} else {
				d.headlines(ctx)
			}
		}
	}
}

// Refresh reads everything once. What can't be read stays as it was until it goes stale.
func (d *Desk) Refresh(ctx context.Context) {
	problem := ""
	var greed struct{ Data []struct{ Value string } }
	g := math.NaN()
	if err := d.json(ctx, d.src.Greed, &greed); err != nil || len(greed.Data) == 0 {
		problem = "no fear & greed reading"
	} else {
		g = number(greed.Data[0].Value)
	}
	for _, coin := range append(slices.Clone(tested), "SOXL") {
		r, err := d.coin(ctx, coin)
		r.Greed = g
		if err != nil {
			problem = coin + ": " + err.Error()
		}
		d.mu.Lock()
		d.readings[coin], d.at[coin] = r, time.Now()
		d.mu.Unlock()
		if ctx.Err() != nil {
			return
		}
	}
	d.mu.Lock()
	d.problem = problem
	d.mu.Unlock()
	d.headlines(ctx)
}

// headlines reads the feeds, and reports what is new.
func (d *Desk) headlines(ctx context.Context) {
	var found []story
	for _, feed := range d.src.Feeds {
		s, err := d.feed(ctx, feed)
		if err != nil {
			d.mu.Lock()
			d.problem = "headlines: " + err.Error()
			d.mu.Unlock()
		}
		found = append(found, s...)
	}
	d.mu.Lock()
	var fresh []string
	var stories [][2]string
	var news []string
	if len(found) > 0 {
		d.stories = found
		for _, s := range found {
			if time.Since(s.at) < newsFor && adverse.MatchString(s.title) && relevant(s.title) && !d.told[s.title] {
				d.told[s.title] = true
				fresh = append(fresh, s.title)
			}
			if time.Since(s.at) < time.Hour && !d.seen[s.title] {
				d.seen[s.title] = true
				news = append(news, s.title)
				if about(s.title, "BTC") {
					stories = append(stories, [2]string{"BTC/USD", s.title})
				}
				if about(s.title, "SOXL") {
					stories = append(stories, [2]string{"SOXL/USD", s.title})
				}
			}
		}
	}
	d.mu.Unlock()
	if d.Story != nil {
		for _, x := range stories {
			d.Story(x[0], x[1])
		}
	}
	if d.Fresh != nil {
		for _, title := range news {
			d.Fresh(title)
		}
	}
	if d.Notify != nil && len(fresh) > 0 {
		d.Notify("📰 Adverse news\n" + strings.Join(fresh[:min(len(fresh), 4)], "\n"))
	}
}

// coin reads one contract's funding, positioning, taker volume and open interest from OKX.
func (d *Desk) coin(ctx context.Context, coin string) (Readings, error) {
	r := Unknown()
	inst := coin + "-USDT-SWAP"
	var last error
	rows := func(path string) [][]string {
		var body struct{ Data [][]string }
		if err := d.json(ctx, d.src.OKX+path, &body); err != nil {
			last = err
		}
		return body.Data // newest first
	}
	var funding struct {
		Data []struct{ FundingRate string }
	}
	if err := d.json(ctx, d.src.OKX+"/api/v5/public/funding-rate?instId="+inst, &funding); err != nil {
		last = err
	} else if len(funding.Data) > 0 {
		r.Funding = number(funding.Data[0].FundingRate)
	}
	if x := rows("/api/v5/rubik/stat/contracts/long-short-account-ratio-contract?period=1H&limit=1&instId=" + inst); len(x) > 0 && len(x[0]) > 1 {
		ratio := number(x[0][1])
		r.Crowd = ratio/(1+ratio) - 0.5
	}
	// OKX's BNB taker figures don't match the ones testing used, so they are left unknown.
	if coin != "BNB" {
		x := rows("/api/v5/rubik/stat/taker-volume-contract?period=1H&limit=24&instId=" + inst) // time, sold, bought
		r.Taker4h, r.Taker24 = bought(x, 4), bought(x, 24)
	}
	if x := rows("/api/v5/rubik/stat/contracts/open-interest-history?period=1H&limit=25&instId=" + inst); len(x) == 25 {
		if then := number(x[24][1]); then > 0 {
			r.OI24h = (number(x[0][1])/then - 1) * 100
		}
		if then := number(x[4][1]); then > 0 {
			r.OI4h = (number(x[0][1])/then - 1) * 100
		}
	}
	return r, last
}

// bought is the share of the latest n hours' volume bought at market, less a half, percent.
func bought(rows [][]string, n int) float64 {
	if len(rows) < n {
		return math.NaN()
	}
	sell, buy := 0.0, 0.0
	for _, r := range rows[:n] {
		if len(r) < 3 {
			return math.NaN()
		}
		sell += number(r[1])
		buy += number(r[2])
	}
	return (buy/(buy+sell) - 0.5) * 100
}

func number(s string) float64 {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return math.NaN()
	}
	return v
}

func (d *Desk) get(ctx context.Context, link string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; GoTrendTrader)")
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("no connection to %s", req.URL.Host)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("%s returned HTTP %d", req.URL.Host, resp.StatusCode)
	}
	select { // stay well inside the request limits
	case <-ctx.Done():
	case <-time.After(150 * time.Millisecond):
	}
	return resp, nil
}

func (d *Desk) json(ctx context.Context, link string, out any) error {
	resp, err := d.get(ctx, link)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(resp.Body).Decode(out)
}

func (d *Desk) feed(ctx context.Context, link string) ([]story, error) {
	resp, err := d.get(ctx, link)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var body struct {
		Items []struct {
			Title string `xml:"title"`
			Date  string `xml:"pubDate"`
		} `xml:"channel>item"`
	}
	if err := xml.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}
	var out []story
	for _, i := range body.Items {
		at, err := time.Parse(time.RFC1123Z, i.Date)
		if err != nil {
			if at, err = time.Parse(time.RFC1123, i.Date); err != nil {
				continue
			}
		}
		out = append(out, story{clean(i.Title), at})
	}
	return out, nil
}

// clean drops control characters, so a headline can't disturb the screen it is shown on.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > 110 {
		s = string(r[:109]) + "…"
	}
	return s
}

func words(list string) *regexp.Regexp { return regexp.MustCompile(`(?i)\b(` + list + `)\b`) }

var (
	adverse = words(`hack|hacked|hacks|exploit|exploited|breach|breached|stolen|lawsuit|sues|sued|ban|bans|banned|crackdown|bankrupt|bankruptcy|insolvent|outage|delist|delisting|tariff|tariffs|sanctions|export controls?|export curbs?|missiles?|airstrikes?|air strikes?|military strikes?|us (has )?(struck|strikes)|strikes? on|declares? war|invasion|invades?|fraud|halts?|halted`)
	// Words that make a story about the whole crypto market, or about chips.
	crypto = words(`crypto|cryptocurrency|stablecoin|exchange|bank|banks|federal reserve|fed`)
	// War moves every market.
	war   = words(`missiles?|airstrikes?|air strikes?|military strikes?|us (has )?(struck|strikes)|strikes? on|declares? war|invasion|invades?`)
	chips = words(`semiconductor|semiconductors|chip|chips|chipmaker|chipmakers|nvidia|tsmc|soxl|broadcom|amd`)
	named = map[string]*regexp.Regexp{
		"BTC": words(`bitcoin|btc`), "ETH": words(`ethereum|ether|eth`), "SOL": words(`solana`),
		"DOGE": words(`dogecoin|doge`), "BNB": words(`binance|bnb`), "ZEC": words(`zcash|zec`),
	}
)

// about says whether a headline bears on a coin, or on SOXL.
func about(title, coin string) bool {
	if war.MatchString(title) {
		return true
	}
	if coin == "SOXL" {
		return chips.MatchString(title)
	}
	if n := named[coin]; n != nil && n.MatchString(title) {
		return true
	}
	return crypto.MatchString(title) && !chips.MatchString(title)
}

func relevant(title string) bool {
	return about(title, "SOXL") || slices.ContainsFunc(tested, func(c string) bool { return about(title, c) })
}

// Judge weighs an order on a symbol such as "ETH/USD".
func (d *Desk) Judge(symbol, side string, bars, btc []strategy.Bar) Verdict {
	coin, _, _ := strings.Cut(symbol, "/")
	d.mu.Lock()
	r, ok := d.readings[coin]
	if !ok || time.Since(d.at[coin]) > staleAfter {
		r = Unknown()
	}
	var news []Headline
	for _, s := range d.stories {
		if time.Since(s.at) < newsFor && about(s.title, coin) && len(news) < 3 {
			// Adverse news goes first in line, so it can't be crowded out.
			h := Headline{s.title, adverse.MatchString(s.title)}
			if h.Adverse {
				news = append([]Headline{h}, news...)
			} else {
				news = append(news, h)
			}
		}
	}
	d.mu.Unlock()
	v := Judge(side, bars, btc, r, news)
	if !slices.Contains(tested, coin) {
		v.Warnings, v.Size, v.Known = nil, 1, 0
	}
	return v
}

// OI4h is a symbol's latest change in open interest over four hours, percent; NaN when
// unknown.
func (d *Desk) OI4h(symbol string) float64 {
	coin, _, _ := strings.Cut(symbol, "/")
	d.mu.Lock()
	defer d.mu.Unlock()
	if r, ok := d.readings[coin]; ok && time.Since(d.at[coin]) <= staleAfter {
		return r.OI4h
	}
	return math.NaN()
}

// Lines is the desk's part of the live screen.
func (d *Desk) Lines() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	line := "Judge: noting warnings on each waiting order"
	if r, ok := d.readings["BTC"]; ok && !math.IsNaN(r.Greed) {
		line += fmt.Sprintf(" · fear & greed %.0f", r.Greed)
	}
	if d.problem != "" {
		line += " · " + d.problem
	}
	out := []string{line}
	for _, s := range d.stories {
		if time.Since(s.at) < newsFor && adverse.MatchString(s.title) && relevant(s.title) && len(out) < 3 {
			out = append(out, "📰 "+s.title)
		}
	}
	return out
}
