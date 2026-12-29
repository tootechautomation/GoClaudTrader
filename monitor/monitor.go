package monitor

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"trendtraderv2025/m/v2/config"
	"trendtraderv2025/m/v2/judge"
	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/strategy"
)

// SymbolView is a read-only picture of one symbol for display.
type SymbolView struct {
	Key        string // unique per strategy, symbol and timeframe
	Symbol     string
	Strategy   string
	Timeframe  string
	Interval   time.Duration
	Last       float64
	Bars       []strategy.Bar // closed candles, oldest first
	Forming    *strategy.Bar
	Eval       strategy.Evaluation
	HasEval    bool
	Open       *Idea
	Notice     string    // e.g. a blocked signal
	WatchOnly  bool      // no new orders are placed on this symbol
	BreakHigh  float64   // a close above this opens a Trail trade; 0 = not looking for one
	BreakLow   float64   // the same for a close below
	Err        string    // latest feed error; empty when healthy
	LastUpdate time.Time // last successful fetch
}

// View is a read-only picture of the whole monitor.
type View struct {
	SourceName string
	Simulated  bool
	Symbols    []SymbolView
	Ideas      []Idea // every idea in the journal, oldest first
	JournalErr string
	Warnings   []string
	Panel      []Section // the side features' output, sorted into dashboard pages
	CSVPath    string
	Account    Capital
	Fees       config.FeeConfig // what a trade costs on this source
	OpenTrades int
	Market     string  // "calm", "normal", "wild" or "" if unknown
	RiskPct    float64 // for the next trade
	Limits     config.AccountConfig
	Levels     map[string]strategy.DayLevels
	Readings   map[string]map[string]strategy.Reading // by symbol, then timeframe
	Chart      *ChartData                             // candles for a chart no strategy is already reading
	Guides     func(symbol string) []strategy.Guide   // longer-term lines for the chart; may be nil
}

// ChartData is a timeframe loaded only for viewing on the chart.
type ChartData struct {
	Symbol, Timeframe string
	Interval          time.Duration
	Bars              []strategy.Bar
	Forming           *strategy.Bar
	Last              float64
	Err               string
	Loaded            bool
}

// stream is one strategy watching one symbol on one timeframe.
type stream struct {
	key, symbol, strategy, timeframe string
	feed                             market.Feed
	engine                           *Engine
}

// Monitor runs the feeds, the engines and the journal together.
type Monitor struct {
	cfg     config.MonitorConfig
	feed    market.Feed
	journal *Journal
	streams []*stream
	testGap time.Duration

	mu         sync.Mutex
	errs       map[string]string
	updated    map[string]time.Time
	journalErr string
	lastIdea   time.Time
	nextInject int

	events  chan Event
	updates chan struct{}

	// Candles for a chart that no strategy is reading.
	feeds       market.Set
	viewFeeds   map[string]market.Feed
	charts      map[string]*ChartData
	watchSymbol string
	watchTF     string
	watchWake   chan struct{}
	watchCancel context.CancelFunc

	extraWarnings func() []string
	alert         func(Event)
	panel         func() []Section
	judge         func(symbol, side string, bars, btc []strategy.Bar) judge.Verdict
	guides        func(string) []strategy.Guide
	levels        map[string]strategy.DayLevels
	readings      map[string]map[string]strategy.Reading // by symbol, then timeframe
	account       Capital
	marketState   string // Bitcoin's volatility: see strategy.VolatilityState
	marketAt      time.Time
	accountAt     time.Time
	background    sync.Mutex // reference data takes turns, so it can't crowd out the strategies' requests
}

// fetchBackground fetches reference data, one request at a time.
func (m *Monitor) fetchBackground(ctx context.Context, feed market.Feed, symbol string) (market.Snapshot, error) {
	m.background.Lock()
	defer m.background.Unlock()
	fetchCtx, cancel := context.WithTimeout(ctx, queueAndRequest)
	defer cancel()
	return feed.Fetch(fetchCtx, symbol)
}

// SetGuides supplies longer-term trendlines for the chart. Call it before Run.
func (m *Monitor) SetGuides(f func(symbol string) []strategy.Guide) { m.guides = f }

// SetJudge supplies the judge of pullback orders. Call it before Run.
func (m *Monitor) SetJudge(f func(symbol, side string, bars, btc []strategy.Bar) judge.Verdict) {
	m.judge = f
}

// judgeFor is the judge as one symbol's engine sees it. Engines call it while the monitor
// is locked.
func (m *Monitor) judgeFor(symbol string) func(string, []strategy.Bar) *judge.Verdict {
	return func(side string, bars []strategy.Bar) *judge.Verdict {
		if m.judge == nil {
			return nil
		}
		var btc []strategy.Bar
		for _, st := range m.streams {
			if st.strategy == StrategyPullback && st.symbol == marketSymbol {
				btc = st.engine.bars
			}
		}
		if symbol == marketSymbol {
			btc = bars
		}
		v := m.judge(symbol, side, bars, btc)
		if !m.cfg.JudgeSizes {
			v = v.RecordOnly()
		}
		return &v
	}
}

// room is the money the leverage limit leaves beside every order and position but own's.
func (m *Monitor) room(own string) float64 {
	left := m.capital(true).Sizing() * m.cfg.Account.MaxLeverage
	for _, st := range m.streams {
		if i := st.engine.open; i != nil && st.key != own {
			left -= i.Notional
		}
	}
	return left
}

// Held lists the orders waiting and the positions running.
func (m *Monitor) Held() []Idea {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Idea
	for _, st := range m.streams {
		if i := st.engine.open; i != nil {
			out = append(out, *i)
		}
	}
	return out
}

// Page is the dashboard page a section belongs on.
type Page int

// Pages.
const (
	PageMain Page = iota
	PageSignals
	PageBooks
)

// Section is one side feature's part of the dashboard.
type Section struct {
	Page  Page
	Title string
	Lines []string
	Brief string // a few words for the main page, if any
}

// SetPanel adds sections to the dashboard. Call it before Run.
func (m *Monitor) SetPanel(f func() []Section) { m.panel = f }

// SetAlert is called with every event once it is saved. It must not block. Call it before Run.
func (m *Monitor) SetAlert(f func(Event)) { m.alert = f }

// SetWarnings adds a source of messages to show alongside the journal's. Call it before Run.
func (m *Monitor) SetWarnings(f func() []string) { m.extraWarnings = f }

const (
	// minRequestGap spreads out the first requests to a public API.
	minRequestGap = time.Second
	// maxBackoff caps the wait between retries when a feed is failing.
	maxBackoff = time.Minute
	// queueAndRequest allows for waiting behind every other chart's requests.
	queueAndRequest = 90 * time.Second
)

// New wires a monitor up from config.
func New(cfg *config.Config, feeds market.Set, journal *Journal) *Monitor {
	mc := cfg.Monitor.WithDefaults()
	coins := mc.Symbols // the breakout rules were tested on these
	mc.Symbols = append(slices.Clone(mc.Symbols), mc.PerpSymbols...)
	m := &Monitor{
		cfg: mc, feed: feeds.Price, journal: journal,
		errs:     map[string]string{},
		updated:  map[string]time.Time{},
		testGap:  time.Duration(mc.TestEntryEverySeconds) * time.Second,
		lastIdea: time.Now(),
		events:   make(chan Event, 256),
		updates:  make(chan struct{}, 1),

		feeds:     feeds,
		viewFeeds: map[string]market.Feed{},
		charts:    map[string]*ChartData{},
		levels:    map[string]strategy.DayLevels{},
		readings:  map[string]map[string]strategy.Reading{},
		watchWake: make(chan struct{}, 1),
	}
	resume := map[string]*Idea{}
	for _, i := range journal.Ideas() {
		if i.Status == StatusOpen || i.Status == StatusPending {
			cp := i
			resume[streamKey(i.StrategyName(), i.Symbol, i.Timeframe)] = &cp
		}
	}
	rules := &LimitRules{FillBufferPct: mc.Limit.FillBufferPct}
	add := func(strat, sym, tf string, feed market.Feed, ec EngineConfig) {
		ec.Limit = rules
		ec.Fees, ec.Account = mc.SourceFees(), mc.Account
		ec.Blocked = func() string { return m.blocked(sym) }
		if !mc.Trades(sym) { // what is already open is still followed to its stop
			ec.Blocked = func() string { return "new orders are off for this coin" }
		}
		ec.Live = func() (config.AccountConfig, string) {
			a := mc.Account
			a.Equity, a.RiskPct = m.capital(true).Sizing(), a.RiskFor(m.market())
			return a, m.market()
		}
		key := streamKey(strat, sym, tf)
		ec.Symbol, ec.Source, ec.Test, ec.Interval = sym, mc.Source, feed.Simulated(), feed.Interval()
		ec.Strategy, ec.Timeframe, ec.NextID = strat, tf, journal.NextID
		if strat == StrategyPullback { // the only rule the judge was tested on
			ec.Judge, ec.Room = m.judgeFor(sym), func() float64 { return m.room(key) }
		}
		m.streams = append(m.streams, &stream{key: key, symbol: sym, strategy: strat, timeframe: tf, feed: feed, engine: NewEngine(ec, resume[key])})
	}
	trail := TrailParamsFromConfig(mc.Trail)
	for _, tf := range mc.Trail.Timeframes {
		feed := feeds.Trail[tf]
		if feed == nil {
			continue
		}
		for _, sym := range coins {
			p := trail
			p.EntryHours = mc.Trail.EntryHoursUTC[tf]
			add(StrategyTrail, sym, tf, feed, EngineConfig{Trail: &p})
		}
	}
	for _, tf := range mc.Trail.LineTimeframes {
		feed := feeds.Line[tf]
		if feed == nil {
			continue
		}
		for _, sym := range coins {
			p := trail
			p.Trendline = true
			add(StrategyLine, sym, tf, feed, EngineConfig{Trail: &p})
		}
	}
	if pc := mc.Pullback; pc.Enabled {
		if feed, err := feeds.Build(pc.Timeframe, time.Duration(mc.Trail.PollSeconds)*time.Second); err != nil {
			m.journalErr = "pullback: " + err.Error()
		} else {
			for _, sym := range mc.Symbols {
				p := PullbackParams(pc)
				add(StrategyPullback, sym, pc.Timeframe, feed, EngineConfig{Trail: &p, Reprice: time.Duration(pc.RepriceMinutes) * time.Minute})
			}
		}
	}
	return m
}

// PullbackParams builds the pullback strategy's settings from config.
func PullbackParams(c config.PullbackConfig) strategy.TrailParams {
	p := strategy.DefaultTrail()
	p.PullbackAverage, p.StopATR, p.TrendAverage = c.Average, c.StopATR, c.TrendAverage
	p.TrailATR, p.Shorts = c.TrailATR, c.Shorts
	return p
}

// capital works out the account from the journal and the files the sweep and review commands
// write, so those take effect while the monitor runs. The screen asks many times a second, so
// it gets a copy up to 30 seconds old unless fresh is set. Call it while the monitor is locked.
func (m *Monitor) capital(fresh bool) Capital {
	if !fresh && time.Since(m.accountAt) < 30*time.Second {
		return m.account
	}
	sweeps, err := LoadSweeps(SweepPath(m.cfg.JournalDir, m.cfg.Source))
	resumes, err2 := LoadSweeps(ResumePath(m.cfg.JournalDir, m.cfg.Source))
	if err = errors.Join(err, err2); err != nil {
		m.journalErr = "account records: " + err.Error()
	}
	m.account = ComputeCapital(m.cfg.Account, m.journal.Ideas(), sweeps, resumes)
	m.account.recordsBad = err != nil
	m.account.Compound = !m.cfg.Savings.Enabled
	m.accountAt = time.Now()
	return m.account
}

// blocked says why the account's limits don't allow a new trade on symbol, or "" if they
// do. The engines call it while the monitor is locked.
func (m *Monitor) blocked(symbol string) string {
	c := m.capital(true)
	switch {
	case c.recordsBad:
		return "the account records can't be read"
	case c.Stopped:
		return "the drawdown cut-off was reached"
	}
	all, others := m.openTrades()
	switch {
	case all >= m.cfg.Account.MaxOpenTrades:
		return fmt.Sprintf("%d trades are already open", all)
	case m.cfg.HeldForFirst > 0 && !m.cfg.First(symbol) && others >= m.cfg.Account.MaxOpenTrades-m.cfg.HeldForFirst:
		return fmt.Sprintf("the last %d slots are kept for first-choice coins", m.cfg.HeldForFirst)
	}
	return ""
}

// openTrades counts the slots in use, and how many of them are held by coins that don't
// come first. What is left open on a coin with new orders off takes no slot.
func (m *Monitor) openTrades() (all, others int) {
	for _, st := range m.streams {
		if st.engine.open == nil || !m.cfg.Trades(st.symbol) {
			continue
		}
		all++
		if !m.cfg.First(st.symbol) {
			others++
		}
	}
	return all, others
}

func streamKey(strat, symbol, timeframe string) string {
	return strat + "|" + symbol + "|" + timeframe
}

// TrailParamsFromConfig builds the trailing-stop strategy's settings from config.
func TrailParamsFromConfig(tc config.TrailConfig) strategy.TrailParams {
	p := strategy.DefaultTrail()
	if tc.LookbackBars > 0 {
		p.LookbackBars = tc.LookbackBars
	}
	if tc.LimitOffsetATR > 0 {
		p.LimitOffsetATR = tc.LimitOffsetATR
	}
	if tc.ValidBars > 0 {
		p.ValidBars = tc.ValidBars
	}
	if tc.TrailATR > 0 {
		p.TrailATR = tc.TrailATR
	}
	p.MarketEntry, p.Shorts = tc.MarketEntry, tc.Shorts
	p.RegimeDays, p.MinEfficiency = tc.RegimeDays, tc.MinEfficiency
	p.TrailLatest = tc.TrailLatest
	p.ExitLowBars = tc.ExitLowBars
	return p
}

// Events delivers entries and exits as they happen. The channel closes when Run ends.
func (m *Monitor) Events() <-chan Event { return m.events }

// Updates signals that new data is available, so the screen can redraw at once
// instead of waiting for a timer. Signals merge: one wake-up may cover many changes.
func (m *Monitor) Updates() <-chan struct{} { return m.updates }

func (m *Monitor) notify() {
	select {
	case m.updates <- struct{}{}:
	default:
	}
}

// Run polls the feed until ctx is cancelled. Each symbol has its own poller, so a
// slow or failing symbol never holds up the others.
func (m *Monitor) Run(ctx context.Context) {
	defer close(m.events)
	if !m.feed.Simulated() {
		go m.runMarketState(ctx)
		go m.runLevels(ctx)
		go m.runReadings(ctx)
	}
	var wg sync.WaitGroup
	for n, st := range m.streams {
		every := st.feed.PollEvery()
		wg.Add(1)
		go func() {
			defer wg.Done()
			m.pollLoop(ctx, st, n, every)
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		m.chartLoop(ctx)
	}()
	if m.feed.Simulated() && m.testGap > 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tick := time.NewTicker(time.Second)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					m.maybeInject()
				}
			}
		}()
	}
	wg.Wait()
}

// nextDelay returns the wait before the next poll. Failures back off exponentially
// up to maxBackoff. When healthy, it wakes early to catch a candle right as it
// closes, so a signal is posted moments after the close, not up to a poll later.
func nextDelay(now time.Time, every, interval time.Duration, failures, index int) time.Duration {
	if failures > 0 {
		d := every
		for i := 0; i < failures && d < maxBackoff; i++ {
			d *= 2
		}
		return min(d, maxBackoff)
	}
	if interval <= 0 {
		return every
	}
	untilClose := now.Truncate(interval).Add(interval + market.CloseGrace).Sub(now)
	if untilClose > interval {
		untilClose -= interval
	}
	untilClose += time.Duration(index) * 200 * time.Millisecond // spread the burst at the close
	if untilClose < every {
		return untilClose
	}
	return every
}

func (m *Monitor) pollLoop(ctx context.Context, st *stream, index int, every time.Duration) {
	failures := 0
	if !st.feed.Simulated() && index > 0 {
		// Spread first requests out so they don't all hit the API at once.
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Duration(index) * minRequestGap):
		}
	}
	for ctx.Err() == nil {
		if m.pollStream(ctx, st) {
			failures = 0
		} else {
			failures++
		}
		interval := st.feed.Interval()
		if st.feed.Simulated() {
			interval = 0
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(nextDelay(time.Now(), every, interval, failures, index)):
		}
	}
}

func (m *Monitor) pollStream(ctx context.Context, st *stream) bool {
	// Time is allowed for queueing behind other requests as well as for the request.
	fetchCtx, cancel := context.WithTimeout(ctx, queueAndRequest)
	defer cancel()
	snap, err := st.feed.Fetch(fetchCtx, st.symbol)
	if err != nil {
		if ctx.Err() == nil {
			m.mu.Lock()
			m.errs[st.key] = err.Error()
			m.mu.Unlock()
			m.notify()
		}
		return false
	}
	m.mu.Lock()
	delete(m.errs, st.key)
	m.updated[st.key] = time.Now()
	evs := st.engine.Update(snap)
	m.mu.Unlock()
	for _, ev := range evs {
		m.publish(ev)
	}
	m.notify()
	return true
}

// Watch selects the chart to keep up to date. Timeframes a strategy is already
// reading need nothing extra; any other is loaded and refreshed only while on screen.
func (m *Monitor) Watch(symbol, tf string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, st := range m.streams {
		if st.symbol == symbol && st.timeframe == tf {
			symbol, tf = "", ""
			break
		}
	}
	if symbol == m.watchSymbol && tf == m.watchTF {
		return
	}
	m.watchSymbol, m.watchTF = symbol, tf
	if m.watchCancel != nil {
		m.watchCancel() // drop a request for the old chart so this one loads now
	}
	select {
	case m.watchWake <- struct{}{}:
	default:
	}
}

func chartInterval(feed market.Feed) time.Duration {
	every := 15 * time.Second
	switch {
	case feed.Simulated():
		every = time.Second
	case feed.Interval() <= 5*time.Minute:
		every = 5 * time.Second
	}
	return every
}

func (m *Monitor) chartLoop(ctx context.Context) {
	for ctx.Err() == nil {
		wait := time.Hour // nothing to watch until Watch wakes this up
		m.mu.Lock()
		symbol, tf := m.watchSymbol, m.watchTF
		m.mu.Unlock()
		if symbol != "" {
			wait = m.refreshChart(ctx, symbol, tf)
		}
		select {
		case <-ctx.Done():
			return
		case <-m.watchWake:
		case <-time.After(wait):
		}
	}
}

func (m *Monitor) refreshChart(ctx context.Context, symbol, tf string) time.Duration {
	const retry = 10 * time.Second
	key := symbol + "|" + tf
	m.mu.Lock()
	data := m.charts[key]
	if data == nil {
		data = &ChartData{Symbol: symbol, Timeframe: tf}
		m.charts[key] = data
	}
	feed := m.viewFeeds[tf]
	m.mu.Unlock()
	if feed == nil {
		var err error
		if feed, err = m.feeds.Build(tf, 5*time.Second); err != nil {
			m.setChartErr(data, err.Error())
			return retry
		}
		m.mu.Lock()
		m.viewFeeds[tf] = feed
		m.mu.Unlock()
	}

	fetchCtx, cancel := context.WithTimeout(ctx, queueAndRequest)
	defer cancel()
	m.mu.Lock()
	// Only cancel a chart that's still selected: it may have changed a moment ago.
	if m.watchSymbol != symbol || m.watchTF != tf {
		m.mu.Unlock()
		return 0
	}
	m.watchCancel = cancel
	m.mu.Unlock()

	snap, err := feed.Fetch(fetchCtx, symbol)
	if err != nil {
		if fetchCtx.Err() == context.Canceled {
			return 0 // the user moved to another chart
		}
		m.setChartErr(data, err.Error())
		return retry
	}
	m.mu.Lock()
	data.Interval = feed.Interval()
	for _, b := range snap.Closed {
		if n := len(data.Bars); n == 0 || b.Time.After(data.Bars[n-1].Time) {
			data.Bars = append(data.Bars, b)
		}
	}
	if n := len(data.Bars); n > maxBars {
		data.Bars = data.Bars[n-maxBars:]
	}
	data.Forming = snap.Forming
	if snap.Last > 0 {
		data.Last = snap.Last
	}
	data.Err, data.Loaded = "", true
	m.mu.Unlock()
	m.notify()
	return chartInterval(feed)
}

func (m *Monitor) setChartErr(data *ChartData, msg string) {
	m.mu.Lock()
	data.Err = msg
	m.mu.Unlock()
	m.notify()
}

// maybeInject posts a test idea when the strategy has been quiet for a while, so
// test mode always has something to show. It only ever runs on the test feed.
func (m *Monitor) maybeInject() {
	if !m.feed.Simulated() || m.testGap <= 0 {
		return
	}
	m.mu.Lock()
	if time.Since(m.lastIdea) < m.testGap {
		m.mu.Unlock()
		return
	}
	var out *Event
	for n := range m.streams {
		st := m.streams[(m.nextInject+n)%len(m.streams)]
		if ev, ok := st.engine.Inject(); ok {
			out = &ev
			m.nextInject = (m.nextInject + n + 1) % len(m.streams)
			break
		}
	}
	m.mu.Unlock()
	if out != nil {
		m.publish(*out)
	}
}

func (m *Monitor) publish(ev Event) {
	err := m.journal.Record(ev)
	m.mu.Lock()
	if err != nil {
		m.journalErr = fmt.Sprintf("could not save idea #%d: %v", ev.Idea.ID, err)
	} else {
		m.journalErr = ""
	}
	if ev.Type == EventOpen {
		m.lastIdea = time.Now()
	}
	m.mu.Unlock()
	if ev.Type == EventMove { // the chart shows the new level; no message every candle
		m.notify()
		return
	}
	if m.alert != nil {
		m.alert(ev)
	}
	select {
	case m.events <- ev:
	default: // nobody is reading fast enough; the journal still has it
	}
	m.notify()
}

// marketSymbol sets the risk level for every coin: they move together, and it leads.
const marketSymbol = "BTC/USD"

// market is the current volatility state, or "" if it isn't known or is over two days old.
// Risk is then the normal amount.
func (m *Monitor) market() string {
	if time.Since(m.marketAt) > 48*time.Hour {
		return ""
	}
	return m.marketState
}

// runMarketState reads Bitcoin's volatility from finished days, once an hour.
func (m *Monitor) runMarketState(ctx context.Context) {
	feed, err := m.feeds.Build("1d", time.Hour)
	if err != nil {
		return
	}
	var bars []strategy.Bar
	wait := 5 * time.Second
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		snap, err := m.fetchBackground(ctx, feed, marketSymbol)
		if err != nil {
			wait = time.Minute
			continue
		}
		wait = time.Hour
		for _, b := range snap.Closed {
			if n := len(bars); n == 0 || b.Time.After(bars[n-1].Time) {
				bars = append(bars, b)
			}
		}
		if n := len(bars); n > maxBars {
			bars = append([]strategy.Bar(nil), bars[n-maxBars:]...)
		}
		closes := make([]float64, len(bars))
		for i, b := range bars {
			closes[i] = b.Close
		}
		state, _ := strategy.VolatilityState(closes)
		m.mu.Lock()
		m.marketState = state
		if n := len(bars); n > 0 {
			m.marketAt = bars[n-1].Time.Add(24 * time.Hour) // when the newest day finished
		}
		m.mu.Unlock()
		m.notify()
	}
}

// runLevels keeps the reference levels current, one symbol at a time.
func (m *Monitor) runLevels(ctx context.Context) {
	const every = 5 * time.Minute
	feed, err := m.feeds.Build("15m", every)
	if err != nil {
		return
	}
	bars := map[string][]strategy.Bar{}
	wait := 15 * time.Second // let the strategies load first
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = every
		for _, sym := range m.cfg.Symbols {
			snap, err := m.fetchBackground(ctx, feed, sym)
			if err != nil {
				continue // the strategy feeds report connection problems
			}
			for _, b := range snap.Closed {
				if n := len(bars[sym]); n == 0 || b.Time.After(bars[sym][n-1].Time) {
					bars[sym] = append(bars[sym], b)
				}
			}
			if n := len(bars[sym]); n > maxBars {
				bars[sym] = append([]strategy.Bar(nil), bars[sym][n-maxBars:]...)
			}
			l := strategy.ComputeDayLevels(bars[sym])
			m.mu.Lock()
			m.levels[sym] = l
			m.mu.Unlock()
		}
		m.notify()
	}
}

// ReadingTimeframes are the timeframes in the alignment view, longest first.
var ReadingTimeframes = []string{"4h", "1h", "15m", "5m"}

// runReadings keeps the alignment view current. Each timeframe is refreshed at about a fifth of its
// candle size, which keeps this to a few requests a minute.
func (m *Monitor) runReadings(ctx context.Context) {
	var wg sync.WaitGroup
	for n, tf := range ReadingTimeframes {
		size, _ := market.TimeframeDuration(tf)
		every := min(max(size/5, time.Minute), 15*time.Minute)
		feed, err := m.feeds.Build(tf, every)
		if err != nil {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			bars := map[string][]strategy.Bar{}
			wait := 20*time.Second + time.Duration(n)*3*time.Second // let the strategies load first
			for {
				select {
				case <-ctx.Done():
					return
				case <-time.After(wait):
				}
				wait = every
				for _, sym := range m.cfg.Symbols {
					snap, err := m.fetchBackground(ctx, feed, sym)
					if err != nil {
						continue // the strategy feeds report connection problems
					}
					for _, b := range snap.Closed {
						if k := len(bars[sym]); k == 0 || b.Time.After(bars[sym][k-1].Time) {
							bars[sym] = append(bars[sym], b)
						}
					}
					if k := len(bars[sym]); k > maxBars {
						bars[sym] = append([]strategy.Bar(nil), bars[sym][k-maxBars:]...)
					}
					if r, ok := strategy.ReadTimeframe(bars[sym]); ok {
						m.mu.Lock()
						if m.readings[sym] == nil {
							m.readings[sym] = map[string]strategy.Reading{}
						}
						m.readings[sym][tf] = r
						m.mu.Unlock()
					}
				}
				m.notify()
			}
		}()
	}
	wg.Wait()
}

// View returns the current state for display.
func (m *Monitor) View() View {
	m.mu.Lock()
	defer m.mu.Unlock()
	v := View{
		SourceName: m.feed.Name(), Simulated: m.feed.Simulated(),
		Ideas: m.journal.Ideas(), JournalErr: m.journalErr, Warnings: m.journal.Warnings, CSVPath: m.journal.CSVPath(),
	}
	v.Account, v.Limits = m.capital(false), m.cfg.Account
	v.OpenTrades, _ = m.openTrades()
	v.Market = m.market()
	v.Fees = m.cfg.SourceFees()
	v.RiskPct = m.cfg.Account.RiskFor(v.Market)
	v.Levels = make(map[string]strategy.DayLevels, len(m.levels))
	for k, l := range m.levels {
		v.Levels[k] = l
	}
	v.Readings = make(map[string]map[string]strategy.Reading, len(m.readings))
	for sym, byTF := range m.readings {
		cp := make(map[string]strategy.Reading, len(byTF))
		for tf, r := range byTF {
			cp[tf] = r
		}
		v.Readings[sym] = cp
	}
	v.Guides = m.guides
	if m.panel != nil {
		v.Panel = m.panel()
	}
	if m.extraWarnings != nil {
		v.Warnings = append(append([]string(nil), v.Warnings...), m.extraWarnings()...)
	}
	if m.watchSymbol != "" {
		if c := m.charts[m.watchSymbol+"|"+m.watchTF]; c != nil {
			cp := *c
			cp.Bars = append([]strategy.Bar(nil), c.Bars...)
			v.Chart = &cp
		}
	}
	for _, st := range m.streams {
		e := st.engine
		sv := SymbolView{
			Key: st.key, Symbol: st.symbol, Strategy: st.strategy, Timeframe: st.timeframe, Interval: st.feed.Interval(),
			Last: e.last, Bars: append([]strategy.Bar(nil), e.bars...), Forming: e.forming,
			Eval: e.eval, HasEval: e.hasEval, WatchOnly: !m.cfg.Trades(st.symbol), Notice: e.lastBlock, BreakHigh: e.breakHigh, BreakLow: e.breakLow,
			Err: m.errs[st.key], LastUpdate: m.updated[st.key],
		}
		if e.open != nil {
			cp := *e.open
			sv.Open = &cp
		}
		v.Symbols = append(v.Symbols, sv)
	}
	return v
}
