package web

import (
	"slices"
	"time"

	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/monitor"
	"trendtraderv2025/m/v2/strategy"
	"trendtraderv2025/m/v2/ui"
)

const maxTrades = 100 // closed trades listed; the statistics count all of them

type state struct {
	Version   string       `json:"version"`
	Source    string       `json:"source"`
	Simulated bool         `json:"simulated"`
	Now       int64        `json:"now"`
	Market    string       `json:"market"`
	Stopped   bool         `json:"stopped"`
	Problems  []string     `json:"problems"`
	Account   account      `json:"account"`
	Stats     stats        `json:"stats"`
	Markets   []coin       `json:"markets"`
	Positions []position   `json:"positions"`
	Trades    []trade      `json:"trades"`
	Curve     [][2]float64 `json:"curve"`
	Panels    []panel      `json:"panels"`

	Header     string    `json:"header"`
	Timeframes []string  `json:"timeframes"`
	Newest     [2]string `json:"newest"` // symbol and timeframe the chart follows on auto
	Summary    []string  `json:"summary"`
	History    []ui.Past `json:"history"`
	Totals     []string  `json:"totals"`
}

type account struct {
	Start       float64 `json:"start"`
	Balance     float64 `json:"balance"`
	Profit      float64 `json:"profit"`
	OpenNet     float64 `json:"openNet"` // open positions after fees
	AtStops     float64 `json:"atStops"` // the same if each were closed at its stop
	Slots       int     `json:"slots"`
	MaxSlots    int     `json:"maxSlots"`
	Drawdown    float64 `json:"drawdown"`
	MaxDrawdown float64 `json:"maxDrawdown"`
}

type stats struct {
	N       int     `json:"n"`
	WinRate float64 `json:"winRate"`
	AvgR    float64 `json:"avgR"`
	AvgWin  float64 `json:"avgWin"`
	AvgLoss float64 `json:"avgLoss"`
	PF      float64 `json:"pf"`
}

type coin struct {
	Symbol     string   `json:"symbol"`
	Last       float64  `json:"last"`
	Change     float64  `json:"change"` // percent over 24 hours
	Status     string   `json:"status"`
	Stale      bool     `json:"stale"`
	Timeframes []string `json:"timeframes"` // those a strategy reads
	ATR        string   `json:"atr"`
	Moving     string   `json:"moving"`
	Trend      string   `json:"trend"` // against the 50-day average
}

type position struct {
	ID       int     `json:"id"`
	Symbol   string  `json:"symbol"`
	Side     string  `json:"side"`
	TF       string  `json:"tf"`
	Strategy string  `json:"strategy"`
	Waiting  bool    `json:"waiting"`
	Opened   int64   `json:"opened"`
	Mins     int     `json:"mins"`
	Entry    float64 `json:"entry"`
	Stop     float64 `json:"stop"`
	Initial  float64 `json:"initial"` // the stop it was opened with
	Last     float64 `json:"last"`
	Notional float64 `json:"notional"`
	RiskPct  float64 `json:"riskPct"`
	R        float64 `json:"r"`
	PnL      float64 `json:"pnl"`
	AtStop   float64 `json:"atStop"`
	Reason   string  `json:"reason"`

	Flags   []string `json:"flags"`
	Setup   string   `json:"setup"`
	Target  string   `json:"target"`
	RR      string   `json:"rr"`
	Judge   string   `json:"judge"`
	Expires int      `json:"expires"` // minutes a waiting order stays good
	Away    float64  `json:"away"`    // price from a waiting order's limit, percent
	MovedAt int64    `json:"movedAt"`
}

type trade struct {
	ID     int     `json:"id"`
	Symbol string  `json:"symbol"`
	Side   string  `json:"side"`
	TF     string  `json:"tf"`
	Opened int64   `json:"opened"`
	Closed int64   `json:"closed"`
	Mins   int     `json:"mins"`
	Entry  float64 `json:"entry"`
	Exit   float64 `json:"exit"`
	R      float64 `json:"r"`
	PnL    float64 `json:"pnl"`
	Reason string  `json:"reason"`
}

type panel struct {
	Page  int      `json:"page"` // monitor.Page
	Brief string   `json:"brief"`
	Title string   `json:"title"`
	Lines []string `json:"lines"`
}

func build(v monitor.View, version string, now time.Time) state {
	s := state{
		Version: version, Source: v.SourceName, Simulated: v.Simulated, Now: now.Unix(), Market: v.Market,
		Stopped: v.Account.Stopped, Problems: []string{}, Positions: []position{}, Trades: []trade{},
		Header: ui.Header(v, now), Timeframes: market.Timeframes, Summary: ui.AccountSummary(v),
		History: ui.History(v.Ideas), Totals: ui.HistoryStats(v.Ideas),
		Markets: []coin{}, Curve: [][2]float64{}, Panels: []panel{},
		Account: account{Start: v.Account.Start, Balance: v.Account.Balance, Profit: v.Account.Profit,
			OpenNet: v.Unrealized().Net, Slots: v.OpenTrades, MaxSlots: v.Limits.MaxOpenTrades,
			Drawdown: v.Account.DrawdownPct, MaxDrawdown: v.Limits.MaxDrawdownPct},
	}
	s.Problems = append(s.Problems, ui.Problems(v, now)...)
	s.Newest[0], s.Newest[1] = ui.Newest(v)
	watch := ui.Watchlist(v)
	at := map[string]int{} // symbol to its place in s.Markets
	span := map[string]time.Duration{}
	for _, sv := range v.Symbols {
		n, seen := at[sv.Symbol]
		if !seen {
			n = len(s.Markets)
			at[sv.Symbol] = n
			w := watch[sv.Symbol]
			s.Markets = append(s.Markets, coin{Symbol: sv.Symbol, Status: w.Status, ATR: w.ATR, Moving: w.Moving, Trend: w.Trend})
		}
		m := &s.Markets[n]
		if !slices.Contains(m.Timeframes, sv.Timeframe) {
			m.Timeframes = append(m.Timeframes, sv.Timeframe)
		}
		if sv.Err != "" {
			m.Stale = true
		}
		// The price comes from the shortest candles held.
		if sv.Last > 0 && (span[sv.Symbol] == 0 || sv.Interval < span[sv.Symbol]) {
			span[sv.Symbol], m.Last = sv.Interval, sv.Last
			m.Change = change(sv.Bars, sv.Last, now)
		}
		i := sv.Open
		if i == nil {
			continue
		}
		p := position{ID: i.ID, Symbol: sv.Symbol, Side: i.Side, TF: sv.Timeframe, Strategy: i.StrategyName(),
			Waiting: i.Status == monitor.StatusPending, Opened: i.OpenedAt.Unix(), Entry: i.Entry, Stop: i.Stop, Initial: i.InitialStop,
			Last: sv.Last, Notional: i.Notional, RiskPct: i.RiskPct, Reason: i.Reason}
		d := ui.DescribeOrder(*i, sv.Interval, now)
		p.Flags, p.Setup, p.Target, p.RR, p.Judge = d.Flags, d.Setup, d.Target, d.RR, d.Judge
		if !i.StopMovedAt.IsZero() {
			p.MovedAt = i.StopMovedAt.Unix()
		}
		if p.Waiting {
			p.Expires = max(0, int(i.ExpiresAt.Sub(now).Minutes()))
			if i.Entry > 0 && sv.Last > 0 {
				p.Away = (sv.Last - i.Entry) / i.Entry * 100
			}
		}
		from := i.OpenedAt
		if !p.Waiting {
			from = i.FilledAt
			if from.IsZero() {
				from = i.OpenedAt
			}
			cost := i.RoundTripPct(v.Fees)
			if sv.Last > 0 {
				p.R, p.PnL = i.RAt(sv.Last), i.Notional*(i.PctAt(sv.Last)-cost)/100
			}
			p.AtStop = i.Notional * (i.PctAt(i.Stop) - cost) / 100
			s.Account.AtStops += p.AtStop
		}
		p.Opened, p.Mins = from.Unix(), int(now.Sub(from).Minutes())
		s.Positions = append(s.Positions, p)
	}
	s.closed(v.Ideas)
	for _, sec := range v.Panel {
		p := panel{Page: int(sec.Page), Title: sec.Title, Brief: ui.Plain(sec.Brief), Lines: []string{}}
		for _, l := range sec.Lines {
			p.Lines = append(p.Lines, ui.Plain(l))
		}
		s.Panels = append(s.Panels, p)
	}
	return s
}

// closed fills in the finished trades, newest first, with their statistics and balance.
func (s *state) closed(ideas []monitor.Idea) {
	var done []monitor.Idea
	for _, i := range ideas {
		if i.Status == monitor.StatusClosed {
			done = append(done, i)
		}
	}
	slices.SortStableFunc(done, func(a, b monitor.Idea) int { return a.ClosedAt.Compare(b.ClosedAt) })
	st := monitor.ComputeStats(done)
	s.Stats = stats{N: st.Trades, WinRate: st.WinRate(), AvgR: st.AvgR(), AvgWin: st.AvgWinR, AvgLoss: st.AvgLossR}
	if lost := -st.AvgLossR * float64(st.Losses); lost > 0 {
		s.Stats.PF = st.AvgWinR * float64(st.Wins) / lost
	}
	balance := s.Account.Start
	for n, i := range done {
		money := i.Notional * i.ResultPct / 100
		if n == 0 {
			s.Curve = append(s.Curve, [2]float64{float64(i.OpenedAt.Unix()), balance})
		}
		balance += money
		s.Curve = append(s.Curve, [2]float64{float64(i.ClosedAt.Unix()), balance})
		from := i.FilledAt
		if from.IsZero() {
			from = i.OpenedAt
		}
		s.Trades = append(s.Trades, trade{ID: i.ID, Symbol: i.Symbol, Side: i.Side, TF: i.Timeframe, Opened: from.Unix(),
			Closed: i.ClosedAt.Unix(), Mins: int(i.ClosedAt.Sub(from).Minutes()), Entry: i.Entry, Exit: i.Exit,
			R: i.ResultR, PnL: money, Reason: i.ExitReason})
	}
	slices.Reverse(s.Trades)
	s.Trades = s.Trades[:min(len(s.Trades), maxTrades)]
}

// change is the percent moved since the last candle that opened a day or more ago.
func change(bars []strategy.Bar, last float64, now time.Time) float64 {
	for n := len(bars) - 1; n >= 0; n-- {
		if now.Sub(bars[n].Time) >= 24*time.Hour && bars[n].Open > 0 {
			return (last/bars[n].Open - 1) * 100
		}
	}
	return 0
}
