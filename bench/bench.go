// Package bench is one fixed test of the whole pullback bot: the engine and judge the
// monitor runs, replayed 15 minutes at a time over the same coins and years, with the
// account's sizing and limit on open trades. Run it before and after a change.
package bench

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"trendtraderv2025/m/v2/config"
	"trendtraderv2025/m/v2/judge"
	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/monitor"
	"trendtraderv2025/m/v2/strategy"
)

// The two sets of coins, each run as its own account. The bot trades the first. Bitcoin is
// loaded either way: it sets the market's state.
var Groups = []struct {
	Name  string
	Coins []string
}{
	{"bot coins", strings.Fields("ETH SOL ZEC")},
	{"other coins", strings.Fields("ADA ATOM AVAX BCH DOT LINK LTC UNI XLM XRP")},
}

// Periods are reported separately: a change has to help in both.
var Periods = []string{"2021-23", "2024-26"}

var split = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)

const (
	step   = 15 * time.Minute
	block  = 4 * time.Hour
	warmup = 400 // 4h candles of history before a coin's first order
)

// Cell is one group's result over one period.
type Cell struct {
	Trades int     `json:"trades"`
	Wins   int     `json:"wins"`
	Profit float64 `json:"profit"` // dollars, after fees and funding
	Fall   float64 `json:"fall"`   // largest fall of the closed-trade total, dollars
	R      float64 `json:"r"`      // average result in multiples of the risk
}

// Result holds a cell for each group and period.
type Result [2][2]Cell

// Data is the loaded history.
type Data struct {
	coins map[string]Coin
	greed map[int64]float64
}

// Load reads the history from dir, downloading what is missing.
func Load(ctx context.Context, dir string, progress func(string)) (*Data, error) {
	d := &Data{coins: map[string]Coin{}}
	var err error
	if d.greed, err = cached(dir, "greed", func() (map[int64]float64, error) { return greed(ctx) }); err != nil {
		return nil, err
	}
	names := []string{"BTC"}
	for _, g := range Groups {
		names = append(names, g.Coins...)
	}
	for _, name := range names {
		c, err := cached(dir, name, func() (Coin, error) {
			progress("downloading " + name + " (once; a few minutes)")
			return download(ctx, name)
		})
		if err != nil {
			return nil, err
		}
		d.coins[name] = c
	}
	return d, nil
}

// Options are what a run can change from config.json.
type Options struct {
	Monitor config.MonitorConfig
	NoJudge bool
}

// Run replays both groups.
func Run(d *Data, o Options) Result {
	var out Result
	var wg sync.WaitGroup
	for g := range Groups {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[g] = run(d, o, Groups[g].Coins)
		}()
	}
	wg.Wait()
	return out
}

type stream struct {
	name     string
	coin     Coin
	engine   *monitor.Engine
	next     int            // 15m candle to feed
	history  []strategy.Bar // before the first order
	forming  []strategy.Bar // the 4h candle building up
	met      int
	fund     int
	started  bool
	notional float64 // of its order or position; 0 = none
}

type closed struct {
	at     time.Time
	profit float64
	r      float64
}

func add(four []strategy.Bar, x Bar) []strategy.Bar {
	at := time.Unix(x.T, 0).UTC().Truncate(block)
	if n := len(four); n > 0 && four[n-1].Time.Equal(at) {
		b := &four[n-1]
		b.High, b.Low, b.Close = math.Max(b.High, x.H), math.Min(b.Low, x.L), x.C
		b.Volume += x.V
		return four
	}
	return append(four, strategy.Bar{Time: at, Open: x.O, High: x.H, Low: x.L, Close: x.C, Volume: x.V})
}

// volatility is Bitcoin's state on each day, from the days before it.
func volatility(btc Coin) map[int64]string {
	var days []int64
	var closes []float64
	for _, x := range btc.Bars {
		d := x.T / 86400
		if n := len(days); n > 0 && days[n-1] == d {
			closes[n-1] = x.C
			continue
		}
		days, closes = append(days, d), append(closes, x.C)
	}
	out := map[int64]string{}
	for i := 1; i < len(days); i++ {
		out[days[i]], _ = strategy.VolatilityState(closes[max(0, i-200):i])
	}
	return out
}

func run(d *Data, o Options, coins []string) [2]Cell {
	mc := o.Monitor
	account := mc.Account
	states := volatility(d.coins["BTC"])
	var now time.Time
	var btc []strategy.Bar // Bitcoin's finished 4h candles, for the judge
	id := 0
	streams := make([]*stream, len(coins))
	params := monitor.PullbackParams(mc.Pullback)
	for n, name := range coins {
		s := &stream{name: name, coin: d.coins[name]}
		p := params
		others := func() (count int, money float64) {
			for _, x := range streams {
				if x != s && x.notional > 0 {
					count, money = count+1, money+x.notional
				}
			}
			return
		}
		cfg := monitor.EngineConfig{
			Symbol: name + "/USD", Source: mc.Source, Interval: block, Strategy: monitor.StrategyPullback, Timeframe: "4h",
			Trail: &p, Limit: &monitor.LimitRules{FillBufferPct: mc.Limit.FillBufferPct}, Fees: mc.SourceFees(),
			Reprice: time.Duration(mc.Pullback.RepriceMinutes) * time.Minute,
			Now:     func() time.Time { return now },
			NextID:  func() int { id++; return id },
			Live: func() (config.AccountConfig, string) {
				a, state := account, states[now.Unix()/86400]
				a.RiskPct = a.RiskFor(state)
				return a, state
			},
			Blocked: func() string {
				if n, _ := others(); n >= account.MaxOpenTrades {
					return "full"
				}
				return ""
			},
			Room: func() float64 {
				_, money := others()
				return account.Equity*account.MaxLeverage - money
			},
		}
		if !o.NoJudge && mc.Judge {
			cfg.Judge = func(side string, bars []strategy.Bar) *judge.Verdict {
				market := btc
				if s.name == "BTC" {
					market = bars
				}
				v := judge.Judge(side, bars, market, s.readings(d.greed, now), nil)
				if !mc.JudgeSizes {
					v = v.RecordOnly()
				}
				return &v
			}
		}
		s.engine = monitor.NewEngine(cfg, nil)
		streams[n] = s
	}

	var trades []closed
	record := func(s *stream, events []monitor.Event) {
		for _, ev := range events {
			i := ev.Idea
			switch ev.Type {
			case monitor.EventClose:
				s.notional = 0
				if i.Status != monitor.StatusClosed || i.Notional <= 0 {
					continue
				}
				profit := i.Notional * i.ResultPct / 100
				funding := 0.0
				side := 1.0
				if i.Side == "short" {
					side = -1
				}
				for k := sort.Search(len(s.coin.Fund), func(k int) bool { return s.coin.Fund[k].T > i.FilledAt.Unix() }); k < len(s.coin.Fund) && s.coin.Fund[k].T <= i.ClosedAt.Unix(); k++ {
					funding += side * s.coin.Fund[k].R * i.Notional
				}
				profit -= funding
				r := 0.0
				if risk := i.RiskAmount() * i.Size; risk > 0 {
					r = profit / risk
				}
				trades = append(trades, closed{i.ClosedAt, profit, r})
			default:
				s.notional = i.Notional
			}
		}
	}

	var all []strategy.Bar // Bitcoin's 4h candles
	for _, x := range d.coins["BTC"].Bars {
		all = add(all, x)
	}
	finished := 0
	for t := From; t.Before(To); t = t.Add(step) {
		now = t.Add(step) // the moment this 15m candle has finished
		for finished < len(all) && !all[finished].Time.Add(block).After(now) {
			finished++
		}
		btc = all[max(0, finished-1500):finished]
		for _, s := range streams {
			for s.next < len(s.coin.Bars) && s.coin.Bars[s.next].T < t.Unix() {
				s.next++
			}
			if s.next >= len(s.coin.Bars) || s.coin.Bars[s.next].T != t.Unix() {
				continue // not listed yet, or a gap
			}
			x := s.coin.Bars[s.next]
			s.next++
			record(s, s.feed(x, now))
		}
	}
	return summarise(trades)
}

// feed gives the engine one finished 15m candle, the way polling a live feed would: the 4h
// candle building up, then that candle closed.
func (s *stream) feed(x Bar, now time.Time) []monitor.Event {
	at := time.Unix(x.T, 0).UTC().Truncate(block)
	if !s.started {
		// Gather history until there is enough, and start at the beginning of a candle.
		if len(s.history) < warmup || !at.Equal(time.Unix(x.T, 0)) {
			s.history = add(s.history, x)
			return nil
		}
		s.started = true
		events := s.engine.Update(market.Snapshot{Closed: s.history})
		s.history = nil
		return append(events, s.feed(x, now)...)
	}
	var events []monitor.Event
	if len(s.forming) > 0 && !s.forming[0].Time.Equal(at) { // a gap cut the last candle short
		events = s.engine.Update(market.Snapshot{Closed: s.forming})
		s.forming = nil
	}
	s.forming = add(s.forming, x)
	snap := market.Snapshot{Last: x.C}
	if now.Truncate(block).Equal(now) {
		snap.Closed, s.forming = s.forming, nil
	} else {
		f := s.forming[0]
		snap.Forming = &f
	}
	return append(events, s.engine.Update(snap)...)
}

// readings are what the desk would have shown the judge: the newest figures at the time.
func (s *stream) readings(greed map[int64]float64, now time.Time) judge.Readings {
	r := judge.Unknown()
	t := now.Unix()
	for s.met < len(s.coin.Met) && s.coin.Met[s.met].T <= t {
		s.met++
	}
	for s.fund < len(s.coin.Fund) && s.coin.Fund[s.fund].T <= t {
		s.fund++
	}
	if s.fund > 0 {
		r.Funding = s.coin.Fund[s.fund-1].R
	}
	if v, ok := greed[t/86400]; ok {
		r.Greed = v
	}
	if i := s.met - 1; i >= 0 && t-s.coin.Met[i].T <= 3600 {
		m := s.coin.Met[i]
		if m.AllRatio > 0 {
			r.Crowd = m.AllRatio/(1+m.AllRatio) - 0.5
		}
		change := func(ago time.Duration) float64 {
			then := m.T - int64(ago/time.Second)
			k := sort.Search(i, func(k int) bool { return s.coin.Met[k].T >= then })
			if k >= i || s.coin.Met[k].T-then > 3600 || s.coin.Met[k].OI <= 0 {
				return math.NaN()
			}
			return (m.OI/s.coin.Met[k].OI - 1) * 100
		}
		r.OI4h, r.OI24h = change(4*time.Hour), change(24*time.Hour)
	}
	if s.name != "BNB" { // the live desk has no taker figures for it
		bought := func(n int) float64 {
			if s.next < n {
				return math.NaN()
			}
			buy, all := 0.0, 0.0
			for _, x := range s.coin.Bars[s.next-n : s.next] {
				buy, all = buy+x.B, all+x.V
			}
			if all <= 0 {
				return math.NaN()
			}
			return (buy/all - 0.5) * 100
		}
		r.Taker4h, r.Taker24 = bought(16), bought(96)
	}
	return r
}

func summarise(trades []closed) (out [2]Cell) {
	slices.SortStableFunc(trades, func(a, b closed) int { return a.at.Compare(b.at) })
	var total, peak [2]float64
	for _, t := range trades {
		p := 0
		if !t.at.Before(split) {
			p = 1
		}
		c := &out[p]
		c.Trades++
		if t.profit > 0 {
			c.Wins++
		}
		c.Profit += t.profit
		c.R += t.r
		total[p] += t.profit
		peak[p] = math.Max(peak[p], total[p])
		c.Fall = math.Max(c.Fall, peak[p]-total[p])
	}
	for p := range out {
		if out[p].Trades > 0 {
			out[p].R /= float64(out[p].Trades)
		}
	}
	return out
}

// Line formats one result.
func (c Cell) Line() string {
	win := 0.0
	if c.Trades > 0 {
		win = 100 * float64(c.Wins) / float64(c.Trades)
	}
	return fmt.Sprintf("%5d trades  %3.0f%% wins  %+9.0f$  %+.3fR  worst fall %6.0f$", c.Trades, win, c.Profit, c.R, c.Fall)
}
