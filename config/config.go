package config

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"sync"
)

/* ===============================
   Global Config Struct
   =============================== */

type Config struct {
	Monitor    MonitorConfig `json:"monitor"`
	SOXL       SOXLConfig    `json:"soxlTrend"`
	NewsEvents []NewsEvent   `json:"newsEvents"` // scheduled releases to warn about
	Plan       PlanConfig    `json:"planAlerts"`
	Score      ScoreConfig   `json:"paperScore"`
}

// ScoreConfig controls the paper trading of model-scored setups.
type ScoreConfig struct {
	Enabled bool    `json:"enabled"`
	Lines   bool    `json:"lineShorts"` // paper shorts on 8h support breaks, and longer-term lines on the chart
	CostPct float64 `json:"costPct"`    // round-trip fees and slippage charged to each paper trade
}

// SOXLConfig controls the once-a-day SOXL paper strategy.
type SOXLConfig struct {
	Enabled      bool    `json:"enabled"`
	Equity       float64 `json:"equity"`       // paper account, separate from the crypto one
	AverageDays  int     `json:"averageDays"`  // hold only above the average of this many closes
	TargetVolPct float64 `json:"targetVolPct"` // hold less when yearly volatility is above this
	BandPct      float64 `json:"bandPct"`      // ignore differences from the target smaller than this
	CostPct      float64 `json:"costPct"`      // cost of each trade
	BaseURL      string  `json:"baseUrl"`
}

// WithDefaults fills in any setting left out of config.json.
func (c SOXLConfig) WithDefaults() SOXLConfig {
	if c.Equity <= 0 {
		c.Equity = 10000
	}
	if c.AverageDays <= 0 {
		c.AverageDays = 200
	}
	if c.TargetVolPct <= 0 {
		c.TargetVolPct = 40
	}
	if c.BandPct <= 0 {
		c.BandPct = 10
	}
	if c.CostPct <= 0 {
		c.CostPct = 0.05
	}
	if c.BaseURL == "" {
		c.BaseURL = "https://query1.finance.yahoo.com"
	}
	return c
}

// PlanConfig controls the daily spot holdings alerts and their paper account.
type PlanConfig struct {
	Enabled        bool    `json:"enabled"`
	Equity         float64 `json:"equity"`         // paper account
	FeePct         float64 `json:"feePct"`         // cost of each buy or sell
	BandPct        float64 `json:"bandPct"`        // ignore differences from the target smaller than this
	MaxDrawdownPct float64 `json:"maxDrawdownPct"` // stop buying this far below the best value
	DailySummary   bool    `json:"dailySummary"`   // send a message on days with no trades too
}

// WithDefaults fills in any setting left out of config.json.
func (c PlanConfig) WithDefaults() PlanConfig {
	if c.Equity <= 0 {
		c.Equity = 10000
	}
	if c.FeePct <= 0 {
		c.FeePct = 0.25
	}
	if c.BandPct <= 0 {
		c.BandPct = 2
	}
	if c.MaxDrawdownPct <= 0 {
		c.MaxDrawdownPct = 25
	}
	return c
}

// MonitorConfig controls the live trade-idea monitor.
type MonitorConfig struct {
	Source                string   `json:"source"`                // "weex", "okx", "kalshi", "kraken" or "test"
	Symbols               []string `json:"symbols"`               // e.g. "BTC/USD"
	JournalDir            string   `json:"journalDir"`            // where past ideas are stored
	AlertBell             bool     `json:"alertBell"`             // ring the terminal bell on entries and exits
	TestBarSeconds        int      `json:"testBarSeconds"`        // test source: real seconds per candle
	TestEntryEverySeconds int      `json:"testEntryEverySeconds"` // test source: post a test idea if none for this long (0 = off)
	KrakenBaseURL         string   `json:"krakenBaseUrl"`
	WeexBaseURL           string   `json:"weexBaseUrl"`
	OKXBaseURL            string   `json:"okxBaseUrl"`
	KalshiBaseURL         string   `json:"kalshiBaseUrl"`

	TradeSymbols []string `json:"tradeSymbols"` // coins that may get new orders; empty = all. Others are still watched

	// FirstSymbols come first for the account's slots: HeldForFirst of maxOpenTrades are
	// kept for them, so other coins can never fill the account.
	FirstSymbols []string `json:"firstSymbols"`
	HeldForFirst int      `json:"heldForFirst"`

	Watch       bool           `json:"watch"`       // warn of sharp moves between candle closes, and record them
	Judge       bool           `json:"judge"`       // weigh pullback orders against the market's condition, and record it
	JudgeSizes  bool           `json:"judgeSizes"`  // let the verdict change the order's size; off since testing showed it cost money
	Fast        bool           `json:"fast"`        // paper trade big moves on 15m candles, apart from the account; needs watch
	Shadow      bool           `json:"shadow"`      // record other ways of taking profit beside the bot's trades
	NewsWatch   bool           `json:"newsWatch"`   // record what cutting longs on war news would have done; needs judge
	PerpSymbols []string       `json:"perpSymbols"` // extra contracts, such as "SOXL/USD", for the pullback orders only
	Pullback    PullbackConfig `json:"pullback"`
	Strength    StrengthConfig `json:"strength"` // paper book: long the strongest coins, short the weakest

	Limit LimitConfig `json:"limitOrders"`
	Trail TrailConfig `json:"trailingSwing"`

	Recorder RecorderConfig `json:"recorder"`
	// Fees by source, so switching source switches costs too.
	Fees    map[string]FeeConfig `json:"fees"`
	Account AccountConfig        `json:"account"`
	Savings SavingsConfig        `json:"savings"`
}

// Trades reports whether a new order may be placed on symbol.
func (m MonitorConfig) Trades(symbol string) bool {
	return len(m.TradeSymbols) == 0 || slices.Contains(m.TradeSymbols, symbol)
}

// First reports whether symbol has first call on the account's slots.
func (m MonitorConfig) First(symbol string) bool { return slices.Contains(m.FirstSymbols, symbol) }

// SavingsConfig sets how profit above the trading capital is moved into long-term spot.
type SavingsConfig struct {
	Enabled       bool               `json:"enabled"`       // false keeps profit in the trading account, where it compounds
	SweepAbovePct float64            `json:"sweepAbovePct"` // suggest a transfer once the balance is this far over the capital
	Buy           map[string]float64 `json:"buy"`           // how to split it, by symbol; any scale
}

// AccountConfig sets how large the suggested positions are.
type AccountConfig struct {
	Equity         float64 `json:"equity"`    // trading capital in dollars; profit above it is meant for savings
	RiskPct        float64 `json:"riskPct"`   // percent of equity lost if one trade hits its first stop
	AdaptRisk      bool    `json:"adaptRisk"` // use the next two when Bitcoin is calming down or getting wilder
	CalmRiskPct    float64 `json:"calmRiskPct"`
	WildRiskPct    float64 `json:"wildRiskPct"`
	CapPerSlot     bool    `json:"capPerSlot"`     // no position larger than maxLeverage x equity / maxOpenTrades
	MaxOpenTrades  int     `json:"maxOpenTrades"`  // most trades open or waiting at once, over all coins
	MaxDrawdownPct float64 `json:"maxDrawdownPct"` // stop opening trades after losing this much from the best balance
	MaxLeverage    float64 `json:"maxLeverage"`    // largest position, as a multiple of equity
}

// defaultFees are the published rates, in percent per side, at the tiers noted.
var defaultFees = map[string]FeeConfig{
	"weex":   {MakerPct: 0.018, TakerPct: 0.055, SlippagePct: 0.02}, // perps, VIP 3
	"okx":    {MakerPct: 0.02, TakerPct: 0.05, SlippagePct: 0.02},   // perps, regular user
	"kalshi": {MakerPct: 0.02, TakerPct: 0.12, SlippagePct: 0.02},   // perps, under $100K a month
	"kraken": {MakerPct: 0.40, TakerPct: 0.80, SlippagePct: 0.02},   // spot, lowest tier
}

// RiskFor returns the risk per trade for a market state from strategy.VolatilityState.
func (a AccountConfig) RiskFor(state string) float64 {
	switch {
	case a.AdaptRisk && state == "calm":
		return a.CalmRiskPct
	case a.AdaptRisk && state == "wild":
		return a.WildRiskPct
	}
	return a.RiskPct
}

// SourceFees returns the costs for the selected source.
func (m MonitorConfig) SourceFees() FeeConfig {
	if f, ok := m.Fees[m.Source]; ok {
		return f
	}
	return defaultFees[m.Source]
}

// RecorderConfig controls saving real candles to disk for later backtests.
type RecorderConfig struct {
	Enabled       bool     `json:"enabled"`
	Dir           string   `json:"dir"`           // folder used only by the recorder
	Timeframes    []string `json:"timeframes"`    // candles to save, shortest first; longer ones are built from these
	EveryMinutes  int      `json:"everyMinutes"`  // how often to save
	MaxMB         int      `json:"maxMB"`         // total size limit
	RetentionDays int      `json:"retentionDays"` // delete candles under 1h after this many days; 0 = only at maxMB
}

// FeeConfig is what the exchange charges per side, taken off journal and backtest results.
type FeeConfig struct {
	MakerPct    float64 `json:"makerPct"`    // limit orders
	TakerPct    float64 `json:"takerPct"`    // stops and market orders
	SlippagePct float64 `json:"slippagePct"` // extra cost of stops and market orders
}

// NewsEvent is a scheduled release to warn about. Time is RFC 3339, e.g. 2027-01-27T14:00:00-05:00.
type NewsEvent struct {
	Name string `json:"name"`
	Time string `json:"time"`
}

// TrailConfig controls the longer-hold swing strategy with a trailing stop.
type TrailConfig struct {
	Enabled        bool              `json:"enabled"`             // turn this strategy on or off
	Timeframes     []string          `json:"timeframes"`          // e.g. "1d"
	PollSeconds    int               `json:"pollSeconds"`         // how often each chart is refreshed
	LookbackBars   int               `json:"lookbackBars"`        // a breakout clears the high of this many candles
	LimitOffsetATR float64           `json:"limitOffsetATR"`      // limit this far below the breakout close
	ValidBars      int               `json:"validBars"`           // candles a limit order stays open
	TrailATR       float64           `json:"trailATR"`            // stop this far from the best close since entry
	TrailLatest    bool              `json:"trailLatest"`         // measure the stop from the latest close, not the best one
	EntryHoursUTC  map[string][2]int `json:"entryHoursUTC"`       // by timeframe: new entries only between these UTC hours
	LineTimeframes []string          `json:"trendlineTimeframes"` // also trade falling-trendline breaks on these
	ExitLowBars    int               `json:"exitLowBars"`         // stop follows the low of this many candles instead of trailATR; 0 = off
	MarketEntry    bool              `json:"marketEntry"`         // enter at the breakout close instead of waiting for a dip
	Shorts         bool              `json:"shorts"`              // also trade breakdowns
	RegimeDays     int               `json:"regimeDays"`          // trade only on this side of the average of this many daily closes; 0 = off
	MinEfficiency  float64           `json:"minEfficiency"`       // skip choppy markets: 0 to 1, how straight the recent move was; 0 = off
}

// PullbackConfig controls the resting limit orders at a moving average.
type PullbackConfig struct {
	Enabled      bool    `json:"enabled"`
	Timeframe    string  `json:"timeframe"`
	Average      int     `json:"average"`      // the limit sits at the average of this many closes
	StopATR      float64 `json:"stopATR"`      // first stop, this far beyond the limit
	TrailATR     float64 `json:"trailATR"`     // then it trails this far behind the best close
	TrendAverage int     `json:"trendAverage"` // trade with price's side of this average, on candles four times as long
	Shorts       bool    `json:"shorts"`
	// RepriceMinutes is how often a waiting order is reworked between candle closes, using
	// the price then; 0 = only at the close.
	RepriceMinutes int `json:"repriceMinutes"`
}

// StrengthConfig controls the paper book that ranks coins against each other.
type StrengthConfig struct {
	Enabled      bool     `json:"enabled"`
	Coins        []string `json:"coins"`
	LookbackDays int      `json:"lookbackDays"`
	Each         int      `json:"each"`    // held long, and the same number short
	Dollars      float64  `json:"dollars"` // long and short together
}

// LimitConfig says when a limit order counts as filled.
type LimitConfig struct {
	FillBufferPct float64 `json:"fillBufferPct"` // price must trade this percent through a limit to count as filled
}

// WithDefaults fills in any setting left out of config.json.
func (m MonitorConfig) WithDefaults() MonitorConfig {
	if m.Source == "" {
		m.Source = "test"
	}
	if len(m.Symbols) == 0 {
		m.Symbols = []string{"BTC/USD", "ETH/USD", "SOL/USD"}
	}
	if m.JournalDir == "" {
		m.JournalDir = "journal"
	}
	if m.TestBarSeconds <= 0 {
		m.TestBarSeconds = 5
	}
	if m.KrakenBaseURL == "" {
		m.KrakenBaseURL = "https://api.kraken.com"
	}
	if m.WeexBaseURL == "" {
		m.WeexBaseURL = "https://api-contract.weex.com"
	}
	if m.OKXBaseURL == "" {
		m.OKXBaseURL = "https://www.okx.com"
	}
	if m.KalshiBaseURL == "" {
		m.KalshiBaseURL = "https://external-api.kalshi.com/trade-api/v2"
	}
	if m.Recorder.Dir == "" {
		m.Recorder.Dir = "data/recorded"
	}
	if len(m.Recorder.Timeframes) == 0 {
		m.Recorder.Timeframes = []string{"1m", "1h"}
	}
	if m.Recorder.EveryMinutes <= 0 {
		m.Recorder.EveryMinutes = 60
	}
	if m.Recorder.MaxMB <= 0 {
		m.Recorder.MaxMB = 500
	}
	if m.Recorder.RetentionDays < 0 {
		m.Recorder.RetentionDays = 0
	}
	if m.Savings.SweepAbovePct <= 0 {
		m.Savings.SweepAbovePct = 10
	}
	if len(m.Savings.Buy) == 0 {
		m.Savings.Buy = map[string]float64{"BTC/USD": 70, "ETH/USD": 30}
	}
	if m.Account.RiskPct <= 0 {
		m.Account.RiskPct = 0.75
	}
	if m.Account.CalmRiskPct <= 0 {
		m.Account.CalmRiskPct = m.Account.RiskPct
	}
	if m.Account.WildRiskPct <= 0 {
		m.Account.WildRiskPct = m.Account.RiskPct
	}
	if m.Account.MaxOpenTrades <= 0 {
		m.Account.MaxOpenTrades = 3
	}
	if m.Account.MaxDrawdownPct <= 0 {
		m.Account.MaxDrawdownPct = 35
	}
	if m.Account.MaxLeverage <= 0 {
		m.Account.MaxLeverage = 1
	}
	if len(m.Trail.Timeframes) == 0 {
		m.Trail.Timeframes = []string{"1d"}
	}
	if m.Trail.PollSeconds <= 0 {
		m.Trail.PollSeconds = 60
	}
	if m.Pullback.Timeframe == "" {
		m.Pullback.Timeframe = "4h"
	}
	if m.Pullback.Average <= 0 {
		m.Pullback.Average = 5
	}
	if m.Pullback.StopATR <= 0 {
		m.Pullback.StopATR = 1
	}
	if m.Pullback.TrailATR <= 0 {
		m.Pullback.TrailATR = 3
	}
	if m.Pullback.TrendAverage <= 0 {
		m.Pullback.TrendAverage = 50
	}
	if m.Limit.FillBufferPct <= 0 {
		m.Limit.FillBufferPct = 0.02
	}
	return m
}

/* ===============================
   Config Singleton
   =============================== */

var (
	config     *Config
	loadOnce   sync.Once
	configPath = "config.json"
)

// LoadConfig reads config.json once and caches it globally
func LoadConfig() (*Config, error) {
	var err error
	loadOnce.Do(func() {
		data, e := os.ReadFile(configPath)
		if e != nil {
			err = fmt.Errorf("failed to read %s: %v", configPath, e)
			return
		}
		var c Config
		if e = json.Unmarshal(data, &c); e != nil {
			err = fmt.Errorf("failed to parse %s: %v", configPath, e)
			return
		}
		config = &c
	})
	return config, err
}
