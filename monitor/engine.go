package monitor

import (
	"fmt"
	"time"

	"trendtraderv2025/m/v2/config"
	"trendtraderv2025/m/v2/judge"
	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/strategy"
)

const maxBars = 600

// WarmupBars is how many candles the strategy needs before it can signal.
const WarmupBars = 60

// EngineConfig is the per-symbol engine setup.
type EngineConfig struct {
	Symbol    string
	Source    string
	Test      bool
	Interval  time.Duration
	Strategy  string                                // StrategyTrail or StrategyLine
	Timeframe string                                // label stored on ideas, e.g. "4h"
	Trail     *strategy.TrailParams                 // the breakout rules
	Limit     *LimitRules                           // how entries fill; nil enters at the signal close
	Fees      config.FeeConfig                      // taken off every result; zero leaves results before costs
	Account   config.AccountConfig                  // sizes positions; zero equity leaves them unsized
	Live      func() (config.AccountConfig, string) // current account settings and market state, in place of Account; may be nil
	Blocked   func() string                         // why no trade may be opened now, or ""; nil means never
	NextID    func() int
	Judge     func(side string, bars []strategy.Bar) *judge.Verdict // sizes an order by the market's condition; may be nil
	Room      func() float64                                        // dollars not already in other orders and positions
	Now       func() time.Time
	Reprice   time.Duration // how often a pullback order is reworked within a candle; 0 = only at the close
}

// LimitRules say how limit orders fill.
type LimitRules struct {
	FillBufferPct float64 // price must trade this percent through a limit to count as filled
}

// Engine follows one symbol. It holds at most one open idea at a time, and decides on
// closed candles only.
type Engine struct {
	cfg       EngineConfig
	bars      []strategy.Bar
	last      float64
	forming   *strategy.Bar
	open      *Idea
	eval      strategy.Evaluation
	hasEval   bool
	warmed    bool
	lastBlock string
	breakHigh float64 // a close beyond these would open a trade; 0 = that side is off
	breakLow  float64
	waited    int       // closed candles a pending order has waited
	priced    time.Time // the last reworking of a pullback order within a candle
	// joined is the candle already under way when an order was posted at start-up. What it
	// did before then can't fill the order.
	joined time.Time
}

// NewEngine creates an engine. If resume is non-nil, that idea is picked up again
// and its stop is checked against candles that closed in the meantime.
func NewEngine(cfg EngineConfig, resume *Idea) *Engine {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	e := &Engine{cfg: cfg}
	if resume != nil {
		cp := *resume
		e.open = &cp
	}
	return e
}

// Update ingests a feed snapshot and returns whatever changed, oldest first.
func (e *Engine) Update(snap market.Snapshot) []Event {
	var events []Event
	if snap.Last > 0 {
		e.last = snap.Last
	}
	e.forming = snap.Forming

	if !e.warmed {
		events = append(events, e.loadHistory(snap.Closed)...)
		e.warmed = true
		events = append(events, e.joinPullback()...)
	} else {
		for _, b := range snap.Closed {
			if len(e.bars) > 0 && !b.Time.After(e.bars[len(e.bars)-1].Time) {
				continue
			}
			events = append(events, e.onClosedBar(b)...)
		}
	}

	// Stops also trigger inside the candle still forming, so an exit
	// is reported straight away rather than when the candle closes.
	if f := snap.Forming; f != nil {
		events = append(events, e.followOrder(*f, e.cfg.Now(), false)...)
		events = append(events, e.reprice(*f)...) // after the old level has had its chance
	}
	events = append(events, e.rejudge()...)
	return events
}

// loadHistory takes the first batch of candles. History never produces new ideas,
// since a signal from hours ago is not actionable; it only prepares the indicators
// and settles any idea resumed from the journal.
func (e *Engine) loadHistory(closed []strategy.Bar) []Event {
	var events []Event
	if e.open != nil {
		switch {
		case e.cfg.Test:
			// The simulator restarts at a new price, so the old idea can't be followed.
			events = append(events, e.voidOpen("test session restarted"))
		case !e.historyCovers(closed, e.open.SignalBar):
			events = append(events, e.voidOpen("monitor was offline too long to know the outcome"))
		}
	}
	for _, b := range closed {
		at := b.Time.Add(e.cfg.Interval)
		events = append(events, e.followOrder(b, at, true)...)
		e.bars = append(e.bars, b)
		events = append(events, e.raiseTrail(b, at)...)
	}
	e.trim()
	e.refreshEval()
	return events
}

// historyCovers reports whether the candles reach back to the given signal time,
// leaving no unseen candles in between.
func (e *Engine) historyCovers(closed []strategy.Bar, signal time.Time) bool {
	return len(closed) > 0 && !closed[0].Time.After(signal.Add(e.cfg.Interval))
}

func (e *Engine) voidOpen(reason string) Event {
	e.open.void(e.cfg.Now(), reason)
	ev := Event{Type: EventClose, Idea: *e.open}
	e.open = nil
	return ev
}

func (e *Engine) onClosedBar(b strategy.Bar) []Event {
	closeTime := b.Time.Add(e.cfg.Interval)
	events := e.followOrder(b, closeTime, true)
	e.bars = append(e.bars, b)
	e.trim()
	return e.onTrailBar(b, closeTime, events)
}

// onTrailBar moves the stop of an open position, or looks for a breakout when there is
// nothing open or waiting.
func (e *Engine) onTrailBar(b strategy.Bar, at time.Time, events []Event) []Event {
	events = append(events, e.raiseTrail(b, at)...)
	scan := e.scanTrail()
	if e.cfg.Trail.PullbackAverage > 0 && e.open != nil && e.open.Status == StatusPending {
		if ev, kept := e.moveOrder(scan, b, at); kept {
			return append(events, ev)
		} else {
			events = append(events, ev)
		}
	}
	if scan.Signal == nil || e.open != nil || !e.cfg.Trail.InEntryHours(at) {
		return events
	}
	if e.blocked() {
		return events
	}
	idea := e.makeIdea(scan.Signal.Side, scan.Signal.Reason, b, at)
	idea.Stop, idea.InitialStop = scan.Signal.Stop, scan.Signal.Stop
	if e.cfg.Trail.MarketEntry {
		// In from this candle's close. Marking it as the fill candle keeps it from
		// counting toward the stop.
		idea.Entry, idea.Peak, idea.FilledAt, idea.FillBar = scan.Signal.Limit, scan.Signal.Limit, at, b.Time
		e.size(&idea)
	} else {
		e.postOrder(&idea, scan.Signal.Limit, at)
	}
	if e.cfg.Trail.PullbackAverage > 0 && idea.Status == StatusPending {
		idea.ExpiresAt = at.Add(e.cfg.Interval) // when it is next worked out
	}
	e.open = &idea
	return append(events, Event{Type: EventOpen, Idea: idea})
}

// moveOrder brings a waiting pullback order up to date. If the setup has gone or changed
// sides, or the account no longer allows it, the order is cancelled and kept is false.
func (e *Engine) moveOrder(scan strategy.TrailScan, b strategy.Bar, at time.Time) (ev Event, kept bool) {
	s := scan.Signal
	if s == nil || s.Side != e.open.Side {
		return e.missOpen(at, "cancelled: the setup ended"), false
	}
	i := e.open
	e.open = nil // so the order doesn't count against itself
	blocked := e.blocked()
	e.open = i
	if blocked {
		return e.missOpen(at, "cancelled: "+e.lastBlock), false
	}
	i.Entry, i.Limit, i.Stop, i.InitialStop = s.Limit, s.Limit, s.Stop, s.Stop
	i.SignalBar, i.Reason, i.ExpiresAt = b.Time, s.Reason, at.Add(e.cfg.Interval)
	e.size(i)
	e.waited = 0
	return Event{Type: EventMove, Idea: *i}, true
}

// joinPullback posts or updates the order at start-up, so it is on the chart at once rather
// than after the next candle closes. Breakouts don't do this: an old one can't be acted on,
// while a pullback order is still waiting at its level.
func (e *Engine) joinPullback() []Event {
	if e.cfg.Trail == nil || e.cfg.Trail.PullbackAverage <= 0 || e.forming == nil || len(e.bars) == 0 {
		return nil
	}
	if e.open != nil && e.open.Status != StatusPending {
		return nil
	}
	scan := e.scanTrail()
	// Already at or through the level: it may have traded there while the app was off.
	if s := scan.Signal; s != nil && (s.Side == "long" && e.forming.Close <= s.Limit || s.Side == "short" && e.forming.Close >= s.Limit) {
		return nil
	}
	b := e.bars[len(e.bars)-1]
	if b.Time.Add(e.cfg.Interval).Before(e.forming.Time) {
		return nil // the history stops short of the present
	}
	e.joined = e.forming.Time
	return e.onTrailBar(b, b.Time.Add(e.cfg.Interval), nil)
}

// reprice moves the pullback order toward where price is now, once in each Reprice period
// of the candle still forming, and places one if there is none. An order price has already
// passed the new level of stays where it is until the candle closes.
func (e *Engine) reprice(f strategy.Bar) []Event {
	every := e.cfg.Reprice
	if every <= 0 || e.cfg.Trail == nil || e.cfg.Trail.PullbackAverage <= 0 || len(e.bars) == 0 {
		return nil
	}
	at := e.cfg.Now()
	period := at.Truncate(every)
	last := e.bars[len(e.bars)-1]
	// Not in the first period, which the close has just dealt with, nor when candles are missing.
	if !period.After(f.Time) || !period.After(e.priced) || !f.Time.Equal(last.Time.Add(e.cfg.Interval)) {
		return nil
	}
	e.priced = period
	if e.open != nil && e.open.Status != StatusPending {
		return nil
	}
	scan := strategy.RepricePullback(e.bars, f.Close, *e.cfg.Trail)
	s := scan.Signal
	if s == nil || e.open != nil && s.Side != e.open.Side || !e.cfg.Trail.InEntryHours(at) {
		return nil
	}
	end := f.Time.Add(e.cfg.Interval)
	if i := e.open; i != nil {
		if i.Limit == s.Limit {
			return nil
		}
		i.Entry, i.Limit, i.Stop, i.InitialStop = s.Limit, s.Limit, s.Stop, s.Stop
		i.Reason, i.ExpiresAt = s.Reason, end
		i.MovedBar, i.MovedHigh, i.MovedLow = f.Time, f.High, f.Low
		e.size(i)
		return []Event{{Type: EventMove, Idea: *i}}
	}
	if e.blocked() {
		return nil
	}
	idea := e.makeIdea(s.Side, s.Reason, last, at)
	idea.Stop, idea.InitialStop = s.Stop, s.Stop
	e.postOrder(&idea, s.Limit, at)
	idea.ExpiresAt = end
	idea.MovedBar, idea.MovedHigh, idea.MovedLow = f.Time, f.High, f.Low
	e.open = &idea
	return []Event{{Type: EventOpen, Idea: idea}}
}

func (e *Engine) scanTrail() strategy.TrailScan {
	scan := strategy.ScanTrailBreakout(e.bars, *e.cfg.Trail)
	if scan.ATR > 0 {
		e.eval, e.hasEval = strategy.Evaluation{ATR: scan.ATR, Bias: scan.Regime, Choppy: scan.Choppy}, true
		if scan.Signal != nil {
			e.eval.Bias = scan.Signal.Side
		}
		e.breakHigh, e.breakLow = scan.High, scan.Low
		if p := e.cfg.Trail; p.RegimeDays > 0 && scan.Regime != "long" {
			e.breakHigh = 0
		}
		if p := e.cfg.Trail; !p.Shorts || p.RegimeDays > 0 && scan.Regime != "short" {
			e.breakLow = 0
		}
		e.lastBlock = scan.Skipped
		if p := *e.cfg.Trail; len(e.bars) > 0 && !p.InEntryHours(e.bars[len(e.bars)-1].Time.Add(2*e.cfg.Interval)) {
			// The candle now forming closes outside the entry hours.
			e.breakHigh, e.breakLow = 0, 0
			if e.lastBlock == "" {
				e.lastBlock = fmt.Sprintf("new entries %02d:00-%02d:00 UTC only", p.EntryHours[0], p.EntryHours[1])
			}
		}
		if e.lastBlock == "" {
			e.lastBlock = trailWaiting(scan, *e.cfg.Trail)
		}
	}
	return scan
}

// trailWaiting says what the strategy needs to see next.
func trailWaiting(s strategy.TrailScan, p strategy.TrailParams) string {
	long, short := true, p.Shorts && !p.Trendline
	if p.RegimeDays > 0 {
		long, short = s.Regime == "long", short && s.Regime == "short"
	}
	switch {
	case long && p.Trendline && s.High == 0:
		return "waiting for a falling trendline"
	case long && short:
		return fmt.Sprintf("long above %.6g, short below %.6g", s.High, s.Low)
	case long:
		return fmt.Sprintf("long on a close above %.6g", s.High)
	case short:
		return fmt.Sprintf("short on a close below %.6g", s.Low)
	case s.Regime == "":
		return fmt.Sprintf("needs %d days of history", p.RegimeDays)
	}
	return "standing aside: the longer trend is down"
}

// blocked reports whether the account's limits rule out a new trade, and notes why.
func (e *Engine) blocked() bool {
	if e.cfg.Blocked == nil {
		return false
	}
	why := e.cfg.Blocked()
	if why != "" {
		e.lastBlock = "trade skipped: " + why
	}
	return why != ""
}

// size sets a new idea's position from the account and market as they are now.
func (e *Engine) size(i *Idea) {
	a := e.cfg.Account
	if e.cfg.Live != nil {
		a, i.Market = e.cfg.Live()
	}
	i.setSize(a)
	if e.cfg.Judge == nil {
		return
	}
	v := e.cfg.Judge(i.Side, e.bars)
	if v == nil {
		return
	}
	i.Judgement = v
	by := v.Size
	// A bigger order never takes the account past its leverage limit.
	if by > 1 && e.cfg.Room != nil && i.Notional > 0 {
		by = max(1, min(by, e.cfg.Room()/i.Notional))
	}
	i.Size, i.Notional, i.RiskPct = i.Size*by, i.Notional*by, i.RiskPct*by
}

// rejudge resizes a waiting order when the judgement changes between candles.
func (e *Engine) rejudge() []Event {
	i := e.open
	if e.cfg.Judge == nil || i == nil || i.Status != StatusPending {
		return nil
	}
	v := e.cfg.Judge(i.Side, e.bars)
	if v == nil || i.Judgement != nil && v.Size == i.Judgement.Size {
		return nil
	}
	e.size(i)
	return []Event{{Type: EventMove, Idea: *i}}
}

// takeCosts removes fees from the result of the trade that just closed.
func (e *Engine) takeCosts() {
	i := e.open
	i.CostPct = i.RoundTripPct(e.cfg.Fees)
	i.ResultPct -= i.CostPct
	if risk := i.RiskAmount(); risk > 0 {
		i.ResultR -= i.CostPct / 100 * i.Entry / risk
	}
}

// raiseTrail applies a closed candle to a trailing stop. The stop only ever tightens, and the
// new level takes effect from the next candle, so a candle can't be judged against a
// stop that was set using its own close.
func (e *Engine) raiseTrail(b strategy.Bar, at time.Time) []Event {
	i := e.open
	if i == nil || i.Status != StatusOpen || !i.Trailing() || !b.Time.After(i.FillBar) {
		return nil
	}
	if !i.TrailBar.IsZero() && !b.Time.After(i.TrailBar) {
		return nil
	}
	i.TrailBar = b.Time
	d := i.direction()
	if (b.Close-i.Peak)*d > 0 {
		i.Peak = b.Close
	}
	atr := strategy.BarsATR(e.bars, len(e.bars)-1, e.cfg.Trail.ATRPeriod)
	from := i.Peak
	if e.cfg.Trail.TrailLatest {
		from = b.Close
	}
	next, ok := from-d*e.cfg.Trail.TrailATR*atr, atr > 0
	if n := e.cfg.Trail.ExitLowBars; n > 0 {
		next, ok = strategy.ExitLevel(e.bars, n, d < 0)
	}
	if ok && (next-i.Stop)*d > 0 {
		i.Stop = next
		i.StopMovedAt = at
		return []Event{{Type: EventStop, Idea: *i}}
	}
	return nil
}

// postOrder turns an idea into a pending limit order. With no limit rules the idea is
// a position from the signal close.
func (e *Engine) postOrder(idea *Idea, limit float64, at time.Time) {
	if e.cfg.Limit == nil {
		idea.Entry = limit
		return
	}
	valid := e.cfg.Trail.ValidBars
	if e.cfg.Trail.PullbackAverage > 0 {
		valid = 2 // it is moved at the next close, before this can expire it
	}
	idea.Status = StatusPending
	idea.Entry, idea.Limit, idea.ValidBars = limit, limit, valid
	idea.ExpiresAt = at.Add(time.Duration(valid) * e.cfg.Interval)
	e.size(idea)
	e.waited = 0
}

func (e *Engine) missOpen(at time.Time, reason string) Event {
	e.open.miss(at, reason)
	ev := Event{Type: EventClose, Idea: *e.open}
	e.open = nil
	return ev
}

// followOrder applies one candle to the open idea: fills, expiries and stops.
// closed is false for the candle still forming, which can't count toward expiry.
func (e *Engine) followOrder(b strategy.Bar, at time.Time, closed bool) []Event {
	if e.open == nil || !b.Time.After(e.open.SignalBar) {
		return nil
	}
	// In the candle under way at start-up, only the price now counts, both to fill and to
	// stop out; once it has closed there is no telling what traded after the order went in.
	if b.Time.Equal(e.joined) {
		if closed {
			return nil
		}
		b.High, b.Low, b.Open = b.Close, b.Close, b.Close
		if e.open.Status == StatusPending {
			b.Open = e.open.Limit // a resting order fills at its limit, not better
		}
	}
	// In a candle the order was moved in, count only what has traded since: the price now,
	// and any new high or low.
	if i := e.open; b.Time.Equal(i.MovedBar) {
		if b.High <= i.MovedHigh {
			b.High = b.Close
		}
		if b.Low >= i.MovedLow {
			b.Low = b.Close
		}
		if i.Status == StatusPending {
			b.Open = i.Limit
		}
	}
	var events []Event
	if e.open.Status == StatusPending {
		if !e.tryFill(b, at) {
			if closed {
				e.waited++
				if e.waited >= e.open.ValidBars {
					return []Event{e.missOpen(at, "expired: price never traded through the limit")}
				}
			}
			return nil
		}
		events = append(events, Event{Type: EventFill, Idea: *e.open})
	}
	// After a restart, candles are replayed from the signal. Those before the fill, or
	// already applied to a trailing stop, can't trigger the stop the position has now.
	if b.Time.Before(e.open.FillBar) || (!e.open.TrailBar.IsZero() && !b.Time.After(e.open.TrailBar)) {
		return events
	}
	if ev, ok := e.checkExit(b, at); ok {
		events = append(events, ev)
	}
	return events
}

func (e *Engine) fillBuffer() float64 {
	if e.cfg.Limit == nil {
		return 0
	}
	return e.cfg.Limit.FillBufferPct / 100
}

// tryFill fills a pending order if the candle traded through its limit. Merely touching
// the limit isn't enough: in a real market, orders ahead of yours in the queue fill first.
// A candle opening beyond the limit fills at that open, a better price, as a real limit would.
func (e *Engine) tryFill(b strategy.Bar, at time.Time) bool {
	i := e.open
	buf := i.Limit * e.fillBuffer()
	price := i.Limit
	if i.Side == "long" {
		if b.Low > i.Limit-buf {
			return false
		}
		price = min(price, b.Open)
	} else {
		if b.High < i.Limit+buf {
			return false
		}
		price = max(price, b.Open)
	}
	i.fill(at, b.Time, price)
	return true
}

// Inject posts a scheduled test order near the current price. It does nothing if the
// engine isn't on a test feed, is warming up, or already has an open idea.
func (e *Engine) Inject() (Event, bool) {
	if !e.cfg.Test || e.open != nil || len(e.bars) < WarmupBars {
		return Event{}, false
	}
	scan := e.scanTrail()
	if scan.ATR <= 0 {
		return Event{}, false
	}
	b := e.bars[len(e.bars)-1]
	limit := b.Close - e.cfg.Trail.LimitOffsetATR*scan.ATR
	stop := limit - e.cfg.Trail.TrailATR*scan.ATR
	if stop <= 0 {
		return Event{}, false
	}
	idea := e.makeIdea("long", "scheduled test entry", b, b.Time.Add(e.cfg.Interval))
	idea.Stop, idea.InitialStop = stop, stop
	e.postOrder(&idea, limit, idea.OpenedAt)
	e.open = &idea
	return Event{Type: EventOpen, Idea: idea}, true
}

func (e *Engine) makeIdea(side, why string, b strategy.Bar, at time.Time) Idea {
	return Idea{
		ID: e.cfg.NextID(), Symbol: e.cfg.Symbol, Side: side, Source: e.cfg.Source, Test: e.cfg.Test,
		Strategy: e.cfg.Strategy, Timeframe: e.cfg.Timeframe,
		Status: StatusOpen, OpenedAt: at, SignalBar: b.Time,
		Entry: b.Close, Reason: why,
	}
}

// checkExit closes the open position if the candle reached its stop. A candle that opens
// beyond the stop exits at that worse open price, which is what a real stop would get.
func (e *Engine) checkExit(b strategy.Bar, at time.Time) (Event, bool) {
	i := e.open
	var hit bool
	stopFill := i.Stop
	if i.Side == "long" {
		hit = b.Low <= i.Stop
		if b.Open < i.Stop {
			stopFill = b.Open
		}
	} else {
		hit = b.High >= i.Stop
		if b.Open > i.Stop {
			stopFill = b.Open
		}
	}
	if !hit {
		return Event{}, false
	}
	// In the candle an order filled, the fill came at or after the open, so a gap past the
	// stop can't be the exit price.
	if !i.FillBar.IsZero() && i.FillBar.Equal(b.Time) {
		stopFill = i.Stop
		if (i.Entry-i.Stop)*i.direction() < 0 { // filled beyond the stop on a gap
			stopFill = i.Entry
		}
	}
	reason := "stop loss hit"
	if i.Trailing() {
		reason = "trailing stop hit"
	}
	i.close(at, stopFill, ExitStop, reason)
	e.takeCosts()
	ev := Event{Type: EventClose, Idea: *i}
	e.open = nil
	return ev, true
}

func (e *Engine) refreshEval() { e.scanTrail() }

// keepBars is how many candles the engine holds: more where the daily average reaches
// further back than the usual amount.
func (e *Engine) keepBars() int {
	if p := e.cfg.Trail; p.RegimeDays > 0 && e.cfg.Interval > 0 {
		return max(maxBars, (p.RegimeDays+3)*int(24*time.Hour/e.cfg.Interval))
	}
	return maxBars
}

func (e *Engine) trim() {
	if keep := e.keepBars(); len(e.bars) > keep {
		e.bars = e.bars[len(e.bars)-keep:]
	}
}
