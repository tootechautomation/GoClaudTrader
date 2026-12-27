package monitor

import (
	"fmt"
	"time"

	"trendtraderv2025/m/v2/config"
	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/risk"
	"trendtraderv2025/m/v2/strategy"
)

const maxBars = 600

// WarmupBars is how many candles the strategy needs before it can signal.
const WarmupBars = 60

// EngineConfig is the per-symbol engine setup.
type EngineConfig struct {
	Symbol       string
	Source       string
	Test         bool
	Interval     time.Duration
	Params       strategy.Params
	StopATRMult  float64
	MinRR, MaxRR float64
	CooldownBars int
	Strategy     string                                // StrategyTrend (default) or StrategySwing
	Timeframe    string                                // label stored on ideas, e.g. "4h"
	Swing        *strategy.BreakoutRetestParams        // set for the swing strategy
	Trail        *strategy.TrailParams                 // set for the trailing-stop strategy
	Limit        *LimitRules                           // how entries fill; nil enters at the signal close
	Fees         config.FeeConfig                      // taken off every result; zero leaves results before costs
	Account      config.AccountConfig                  // sizes positions; zero equity leaves them unsized
	Live         func() (config.AccountConfig, string) // current account settings and market state, in place of Account; may be nil
	Blocked      func() string                         // why no trade may be opened now, or ""; nil means never
	NextID       func() int
	Now          func() time.Time
}

// LimitRules say how limit orders behave.
type LimitRules struct {
	OffsetATR     float64 // trend: limit this far better than the signal close
	ValidBars     int     // candles an order stays open
	FillBufferPct float64 // price must trade this percent through a limit to count as filled
}

// Engine follows one symbol. It holds at most one open idea at a time, like the
// strategy's one-position rule, and decides on closed candles only.
type Engine struct {
	cfg       EngineConfig
	bars      []strategy.Bar
	last      float64
	forming   *strategy.Bar
	open      *Idea
	eval      strategy.Evaluation
	hasEval   bool
	riskSnap  risk.Snapshot
	detector  *risk.SellOffDetector
	warmed    bool
	cooldown  int
	lastBlock string
	breakHigh float64 // a close beyond these would open a Trail trade; 0 = that side is off
	breakLow  float64
	waited    int // closed candles a pending order has waited
}

// NewEngine creates an engine. If resume is non-nil, that idea is picked up again
// and its stop and target are checked against candles that closed in the meantime.
func NewEngine(cfg EngineConfig, resume *Idea) *Engine {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	e := &Engine{cfg: cfg, detector: risk.NewSellOffDetector(risk.DefaultConfigFor(cfg.Symbol))}
	if resume != nil {
		cp := *resume
		e.open = &cp
	}
	return e
}

// position is what the strategy sees: a limit order isn't a position until it fills.
func (e *Engine) position() string {
	if e.open == nil || e.open.Status == StatusPending {
		return "flat"
	}
	return e.open.Side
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
	} else {
		for _, b := range snap.Closed {
			if len(e.bars) > 0 && !b.Time.After(e.bars[len(e.bars)-1].Time) {
				continue
			}
			events = append(events, e.onClosedBar(b)...)
		}
	}

	// Stops and targets also trigger inside the candle still forming, so an exit
	// is reported straight away rather than when the candle closes.
	if f := snap.Forming; f != nil {
		events = append(events, e.followOrder(*f, e.cfg.Now(), false)...)
	}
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
		if e.cfg.Swing == nil && e.cfg.Trail == nil {
			e.detector.Update(toMinuteBar(b))
		}
		e.bars = append(e.bars, b)
		events = append(events, e.raiseTrail(b, at)...)
	}
	e.trim()
	e.riskSnap = e.detector.Last()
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
	var events []Event
	closeTime := b.Time.Add(e.cfg.Interval)

	events = append(events, e.followOrder(b, closeTime, true)...)
	e.bars = append(e.bars, b)
	e.trim()
	if e.cooldown > 0 {
		e.cooldown--
	}
	if e.cfg.Swing != nil {
		return e.onSwingBar(b, closeTime, events)
	}
	if e.cfg.Trail != nil {
		return e.onTrailBar(b, closeTime, events)
	}
	e.riskSnap, _ = e.detector.Update(toMinuteBar(b))

	ev, ok := strategy.Evaluate(e.bars, e.cfg.Params, e.position())
	if !ok {
		return events
	}
	e.eval, e.hasEval = ev, true
	if ev.To == "" || ev.To == e.position() {
		return events
	}

	// A pending order on the same side stays as posted. One on the other side is now
	// wrong, so it is cancelled.
	if e.open != nil && e.open.Status == StatusPending {
		if e.open.Side == ev.To {
			return events
		}
		events = append(events, e.missOpen(closeTime, "cancelled: strategy reversed"))
	}
	// The strategy wants to change position: finish the current idea first.
	if e.open != nil {
		e.open.close(closeTime, b.Close, ExitReversal, "strategy reversed: "+ev.Why)
		e.takeCosts()
		events = append(events, Event{Type: EventClose, Idea: *e.open})
		e.open = nil
	}
	if e.cooldown > 0 {
		return events
	}
	if (ev.To == "long" && !e.riskSnap.Gates.AllowLong) || (ev.To == "short" && !e.riskSnap.Gates.AllowShort) {
		e.lastBlock = fmt.Sprintf("%s blocked by sell-off filter", ev.To)
		return events
	}
	if e.blocked() {
		return events
	}
	if idea, ok := e.newIdea(ev.To, ev.Why, b, closeTime, ev); ok {
		events = append(events, Event{Type: EventOpen, Idea: idea})
	}
	return events
}

// onSwingBar handles a closed candle for the breakout-and-retest strategy. Unlike the
// trend strategy it never reverses: an idea ends at its stop or its target. The
// sell-off filter is not applied either, since it is built around 1-minute candles.
func (e *Engine) onSwingBar(b strategy.Bar, at time.Time, events []Event) []Event {
	scan := e.scanSwing()
	if scan.Signal == nil || e.position() != "flat" || e.cooldown > 0 {
		return events
	}
	s := scan.Signal
	if e.open != nil { // a pending order
		if e.open.Side == s.Side {
			return events
		}
		events = append(events, e.missOpen(at, "cancelled: price broke out the other way"))
	}
	if e.blocked() {
		return events
	}
	idea := e.makeIdea(s.Side, s.Reason, b, at, 0)
	idea.Stop, idea.Target, idea.RiskReward = s.Levels.Stop, s.Levels.Target, s.Levels.RiskReward
	e.postOrder(&idea, s.Limit, at)
	e.open = &idea
	return append(events, Event{Type: EventOpen, Idea: idea})
}

func (e *Engine) scanSwing() strategy.BreakoutScan {
	scan := strategy.ScanBreakoutRetest(e.bars, *e.cfg.Swing)
	if scan.ATR > 0 {
		e.eval, e.hasEval = strategy.Evaluation{Bias: scan.Trend, ATR: scan.ATR}, true
	}
	e.lastBlock = scan.Skipped
	return scan
}

// onTrailBar handles a closed candle for the trailing-stop strategy: it moves the stop of
// an open position, or looks for a breakout when there is nothing open or waiting.
func (e *Engine) onTrailBar(b strategy.Bar, at time.Time, events []Event) []Event {
	events = append(events, e.raiseTrail(b, at)...)
	scan := e.scanTrail()
	if scan.Signal == nil || e.open != nil || e.cooldown > 0 || !e.cfg.Trail.InEntryHours(at) {
		return events
	}
	if e.blocked() {
		return events
	}
	idea := e.makeIdea(scan.Signal.Side, scan.Signal.Reason, b, at, 0)
	idea.Stop, idea.InitialStop = scan.Signal.Stop, scan.Signal.Stop
	if e.cfg.Trail.MarketEntry {
		// In from this candle's close. Marking it as the fill candle keeps it from
		// counting toward the stop.
		idea.Entry, idea.Peak, idea.FilledAt, idea.FillBar = scan.Signal.Limit, scan.Signal.Limit, at, b.Time
		e.size(&idea)
	} else {
		e.postOrder(&idea, scan.Signal.Limit, at)
	}
	e.open = &idea
	return append(events, Event{Type: EventOpen, Idea: idea})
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
	if e.cfg.Trail == nil || i == nil || i.Status != StatusOpen || !i.Trailing() || !b.Time.After(i.FillBar) {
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
// a position from the signal close. The swing strategy's window is its own setting.
func (e *Engine) postOrder(idea *Idea, limit float64, at time.Time) {
	if e.cfg.Limit == nil {
		idea.Entry = limit
		return
	}
	valid := e.cfg.Limit.ValidBars
	if e.cfg.Swing != nil {
		valid = e.cfg.Swing.RetestWindowBars
	}
	if e.cfg.Trail != nil {
		valid = e.cfg.Trail.ValidBars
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

// followOrder applies one candle to the open idea: fills, expiries, stops and targets.
// closed is false for the candle still forming, which can't count toward expiry.
func (e *Engine) followOrder(b strategy.Bar, at time.Time, closed bool) []Event {
	if e.open == nil || !b.Time.After(e.open.SignalBar) {
		return nil
	}
	var events []Event
	if e.open.Status == StatusPending {
		if !e.tryFill(b, at) {
			// Not filled. Price reaching the target first means the move happened
			// without the order; it shouldn't be left to catch a later reversal.
			switch {
			case e.touchedTarget(b):
				return []Event{e.missOpen(at, "cancelled: reached the target before filling")}
			case closed:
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

func (e *Engine) touchedTarget(b strategy.Bar) bool {
	if e.open.Trailing() {
		return false
	}
	if e.open.Side == "long" {
		return b.High >= e.open.Target
	}
	return b.Low <= e.open.Target
}

// Inject opens a scheduled test idea at the latest closed candle. It does nothing
// if the engine isn't on a test feed, is warming up, or already has an open idea.
func (e *Engine) Inject() (Event, bool) {
	if !e.cfg.Test || e.open != nil || len(e.bars) < WarmupBars {
		return Event{}, false
	}
	if e.cfg.Swing != nil {
		return e.injectSwing()
	}
	if e.cfg.Trail != nil {
		return e.injectTrail()
	}
	ev, ok := strategy.Evaluate(e.bars, e.cfg.Params, "flat")
	if !ok {
		return Event{}, false
	}
	side := ev.Bias
	if side != "long" && side != "short" {
		side = "long"
	}
	b := e.bars[len(e.bars)-1]
	idea, ok := e.newIdea(side, "scheduled test entry", b, b.Time.Add(e.cfg.Interval), ev)
	if !ok {
		return Event{}, false
	}
	return Event{Type: EventOpen, Idea: idea}, true
}

// injectSwing posts a swing test order near the current price, so the swing screens
// can be seen without waiting for a real breakout. Real breakouts are rare.
func (e *Engine) injectSwing() (Event, bool) {
	scan := e.scanSwing()
	if scan.ATR <= 0 {
		return Event{}, false
	}
	b := e.bars[len(e.bars)-1]
	side, d := "long", 1.0
	if b.Close < b.Open {
		side, d = "short", -1.0
	}
	limit := b.Close - d*0.5*scan.ATR
	risk := 1.5 * scan.ATR
	if limit-d*risk <= 0 {
		return Event{}, false
	}
	idea := e.makeIdea(side, "scheduled test entry", b, b.Time.Add(e.cfg.Interval), 0)
	idea.Stop, idea.Target, idea.RiskReward = limit-d*risk, limit+d*2*risk, 2
	e.postOrder(&idea, limit, idea.OpenedAt)
	e.open = &idea
	return Event{Type: EventOpen, Idea: idea}, true
}

// injectTrail posts a test order for the trailing-stop strategy near the current price.
func (e *Engine) injectTrail() (Event, bool) {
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
	idea := e.makeIdea("long", "scheduled test entry", b, b.Time.Add(e.cfg.Interval), 0)
	idea.Stop, idea.InitialStop = stop, stop
	e.postOrder(&idea, limit, idea.OpenedAt)
	e.open = &idea
	return Event{Type: EventOpen, Idea: idea}, true
}

func (e *Engine) newIdea(side, why string, b strategy.Bar, at time.Time, ev strategy.Evaluation) (Idea, bool) {
	if ev.ATR <= 0 {
		return Idea{}, false
	}
	mult := strategy.StopMultiplier(e.bars, e.cfg.Params.ATRPeriod, ev.ATR, e.cfg.StopATRMult)
	entry := b.Close
	if e.cfg.Limit != nil { // a better price than the close: below it to buy, above it to sell
		if side == "long" {
			entry -= e.cfg.Limit.OffsetATR * ev.ATR
		} else {
			entry += e.cfg.Limit.OffsetATR * ev.ATR
		}
	}
	lv, ok := strategy.PlanLevels(side, entry, mult*ev.ATR, ev.Upper, ev.Lower, e.cfg.MinRR, e.cfg.MaxRR)
	if !ok {
		return Idea{}, false
	}
	idea := e.makeIdea(side, why, b, at, ev.Confidence)
	idea.Stop, idea.Target, idea.RiskReward = lv.Stop, lv.Target, lv.RiskReward
	e.postOrder(&idea, entry, at)
	e.open = &idea
	e.lastBlock = ""
	return idea, true
}

func (e *Engine) makeIdea(side, why string, b strategy.Bar, at time.Time, confidence float64) Idea {
	return Idea{
		ID: e.cfg.NextID(), Symbol: e.cfg.Symbol, Side: side, Source: e.cfg.Source, Test: e.cfg.Test,
		Strategy: e.cfg.Strategy, Timeframe: e.cfg.Timeframe,
		Status: StatusOpen, OpenedAt: at, SignalBar: b.Time,
		Entry: b.Close, Confidence: confidence, Reason: why,
	}
}

// checkExit closes the open position if the candle reached its stop or target.
// If one candle touched both, the order inside it is unknown, so the stop is
// assumed to come first. A candle that opens beyond the stop exits at that worse
// open price, which is what a real stop would get.
//
// In the candle an order filled, only the stop is checked. That candle's high or low may
// have come before the fill, so it can't prove the target was reached afterwards. The
// target is itself a resting limit order, so it also has to be traded through.
func (e *Engine) checkExit(b strategy.Bar, at time.Time) (Event, bool) {
	i := e.open
	var hitStop, hitTarget bool
	stopFill := i.Stop
	buf := i.Target * e.fillBuffer()
	if i.Side == "long" {
		hitStop, hitTarget = b.Low <= i.Stop, b.High >= i.Target+buf
		if b.Open < i.Stop {
			stopFill = b.Open
		}
	} else {
		hitStop, hitTarget = b.High >= i.Stop, b.Low <= i.Target-buf
		if b.Open > i.Stop {
			stopFill = b.Open
		}
	}
	if i.Trailing() {
		hitTarget = false
	}
	if !i.FillBar.IsZero() && i.FillBar.Equal(b.Time) {
		hitTarget = false
		// The fill came at or after the open, so a gap past the stop can't be the exit price.
		if hitStop {
			stopFill = i.Stop
			if (i.Entry-i.Stop)*i.direction() < 0 { // filled beyond the stop on a gap
				stopFill = i.Entry
			}
		}
	}
	switch {
	case hitStop:
		reason := "stop loss hit"
		if i.Trailing() {
			reason = "trailing stop hit"
		}
		i.close(at, stopFill, ExitStop, reason)
		e.takeCosts()
		e.cooldown = e.cfg.CooldownBars
	case hitTarget:
		i.close(at, i.Target, ExitTarget, "take profit hit")
		e.takeCosts()
	default:
		return Event{}, false
	}
	ev := Event{Type: EventClose, Idea: *i}
	e.open = nil
	return ev, true
}

func (e *Engine) refreshEval() {
	if e.cfg.Trail != nil {
		e.scanTrail()
		return
	}
	if e.cfg.Swing != nil {
		e.scanSwing()
		return
	}
	if ev, ok := strategy.Evaluate(e.bars, e.cfg.Params, e.position()); ok {
		e.eval, e.hasEval = ev, true
	}
}

// keepBars is how many candles the engine holds: more where the daily average of the
// trailing-stop strategy reaches further back than the usual amount.
func (e *Engine) keepBars() int {
	if p := e.cfg.Trail; p != nil && p.RegimeDays > 0 && e.cfg.Interval > 0 {
		return max(maxBars, (p.RegimeDays+3)*int(24*time.Hour/e.cfg.Interval))
	}
	return maxBars
}

func (e *Engine) trim() {
	if keep := e.keepBars(); len(e.bars) > keep {
		e.bars = e.bars[len(e.bars)-keep:]
	}
}

func toMinuteBar(b strategy.Bar) risk.MinuteBar {
	return risk.MinuteBar{T: b.Time, Open: b.Open, High: b.High, Low: b.Low, Close: b.Close, Volume: b.Volume}
}
