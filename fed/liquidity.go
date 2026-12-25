package liquidity

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"trendtraderv2025/m/v2/config"
)

// ===== Defaults (overridable via config.json → liquidity block) =====

const (
	defaultRocLookbackWeeks    = 12    // 3 months (12 weeks)
	defaultMaLookbackWeeks     = 10    // ~50 trading days of weekly data
	defaultRocBullThreshold    = 0.03  // +3%
	defaultRocBearThreshold    = -0.03 // -3%
	defaultMinConsecutiveWeeks = 3     // "3+ weeks" rising/falling
	changeEpsilon              = 1e-6  // small tolerance for float comparisons

	fredBaseURL     = "https://api.stlouisfed.org/fred/series/observations"
	seriesWALCL     = "WALCL"     // Fed total assets
	seriesWTREGEN   = "WTREGEN"   // Treasury General Account
	seriesRRPONTSYD = "RRPONTSYD" // Reverse Repo
)

// ===== Types =====

type LiquidityRegime string

const (
	RegimeLongBias  LiquidityRegime = "LONG_BIAS"
	RegimeNeutral   LiquidityRegime = "NEUTRAL"
	RegimeShortBias LiquidityRegime = "SHORT_BIAS"
)

// ModelParams represents all tunable knobs (ROC windows, thresholds, etc.)
type ModelParams struct {
	RocLookbackWeeks    int
	MaLookbackWeeks     int
	RocBullThreshold    float64
	RocBearThreshold    float64
	MinConsecutiveWeeks int
}

type LiquidityFlags struct {
	Roc                  float64
	NetLiquidity         float64
	NetLiqMA             float64
	RocLookbackWeeks     int
	MaLookbackWeeks      int
	ConsecutiveUpWeeks   int
	ConsecutiveDownWeeks int
	RRPTrendingUp        bool
	TGATrendingUp        bool
	MATrendingUp         bool
	MATrendingDown       bool
}

type LiquiditySnapshot struct {
	AsOf            time.Time
	RegimeNow       LiquidityRegime
	ProjectedRegime LiquidityRegime
	Flags           LiquidityFlags
}

// FRED API response types

type fredObservation struct {
	Date  string `json:"date"`
	Value string `json:"value"`
}

type fredResponse struct {
	Observations []fredObservation `json:"observations"`
}

// Time series point after processing

type timePoint struct {
	Date  time.Time
	Value float64
}

// ===== Simple in-process cache so we don't hammer FRED =====

var (
	cacheMu    sync.RWMutex
	cachedSnap *LiquiditySnapshot
	cachedAt   time.Time
	cacheTTL   = 1 * time.Hour // weekly data; 1h refresh is overkill but safe
)

// ===== Macro Bias (derived from LiquiditySnapshot) =====

type MacroBiasLabel string

const (
	BiasStrongShort MacroBiasLabel = "STRONG_SHORT"
	BiasShort       MacroBiasLabel = "SHORT"
	BiasNeutral     MacroBiasLabel = "NEUTRAL"
	BiasLong        MacroBiasLabel = "LONG"
	BiasStrongLong  MacroBiasLabel = "STRONG_LONG"
)

// MacroBias is a compact, strategy-friendly summary of the Fed / liquidity regime.
// Score is in [-1, +1] where:
//
//	-1   = strong short bias (risk-off)
//	-0.5 = short tilt
//	 0   = neutral / choppy
//	+0.5 = long tilt
//	+1   = strong long bias (liquidity tailwind)
//
// WindowNote is used to flag special windows like the expected
// January correction phase (even when liquidity is positive).
type MacroBias struct {
	Score      float64        // -1 .. +1
	Label      MacroBiasLabel // categorical bucket for UI / logs
	Rationale  []string       // human explanation bullets
	WindowNote string         // e.g. "JAN_CORRECTION_WINDOW"
}

// ComputeMacroBias converts a LiquiditySnapshot into a normalized bias score
// and explanation. It bakes in:
//   - current liquidity regime
//   - projected 4–8 week regime
//   - ROC magnitude / streaks
//   - RRP/TGA drains
//   - January correction window (dampens extremes)
func ComputeMacroBias(snap *LiquiditySnapshot, now time.Time) MacroBias {
	if snap == nil {
		return MacroBias{
			Score:     0,
			Label:     BiasNeutral,
			Rationale: []string{"no liquidity snapshot available"},
		}
	}

	mb := MacroBias{
		Rationale: make([]string, 0, 6),
	}
	score := 0.0

	// 1) Base: current regime
	switch snap.RegimeNow {
	case RegimeLongBias:
		score += 0.5
		mb.Rationale = append(mb.Rationale, "Liquidity regime NOW = LONG_BIAS")
	case RegimeShortBias:
		score -= 0.5
		mb.Rationale = append(mb.Rationale, "Liquidity regime NOW = SHORT_BIAS")
	default:
		mb.Rationale = append(mb.Rationale, "Liquidity regime NOW = NEUTRAL")
	}

	// 2) Projection 4–8w
	switch snap.ProjectedRegime {
	case RegimeLongBias:
		score += 0.2
		mb.Rationale = append(mb.Rationale, "Projected regime (4–8w) = LONG_BIAS")
	case RegimeShortBias:
		score -= 0.2
		mb.Rationale = append(mb.Rationale, "Projected regime (4–8w) = SHORT_BIAS")
	}

	// 3) ROC magnitude (how aggressive the change in net liquidity is)
	roc := snap.Flags.Roc
	if roc > 0.04 { // > +4% over lookback
		score += 0.15
		mb.Rationale = append(mb.Rationale, "Net liquidity ROC strongly positive")
	} else if roc < -0.04 { // < -4%
		score -= 0.15
		mb.Rationale = append(mb.Rationale, "Net liquidity ROC strongly negative")
	}

	// 4) Streaks (3+ weeks same direction)
	if snap.Flags.ConsecutiveUpWeeks >= 3 {
		score += 0.10
		mb.Rationale = append(mb.Rationale, "3+ consecutive UP weeks in net liquidity")
	} else if snap.Flags.ConsecutiveDownWeeks >= 3 {
		score -= 0.10
		mb.Rationale = append(mb.Rationale, "3+ consecutive DOWN weeks in net liquidity")
	}

	// 5) Penalize drains when regime is nominally bullish
	if snap.RegimeNow == RegimeLongBias && (snap.Flags.RRPTrendingUp || snap.Flags.TGATrendingUp) {
		score -= 0.10
		mb.Rationale = append(mb.Rationale, "RRP/TGA trending up (liquidity drain vs WALCL)")
	}

	// 6) January correction window overlay:
	// We expect higher odds of a shakeout even in a bullish liquidity regime.
	if now.Month() == time.January {
		mb.WindowNote = "JAN_CORRECTION_WINDOW"
		mb.Rationale = append(mb.Rationale, "January correction window: dampening macro bias")

		if score > 0 {
			score -= 0.25
		} else if score < 0 {
			score += 0.25
		}
	}

	// Clamp
	if score > 1 {
		score = 1
	}
	if score < -1 {
		score = -1
	}

	mb.Score = score

	switch {
	case score >= 0.6:
		mb.Label = BiasStrongLong
	case score >= 0.2:
		mb.Label = BiasLong
	case score <= -0.6:
		mb.Label = BiasStrongShort
	case score <= -0.2:
		mb.Label = BiasShort
	default:
		mb.Label = BiasNeutral
	}

	return mb
}

// ===== Public Entrypoint =====

// GetLiquiditySnapshot fetches FRED data (with caching), computes Net Liquidity,
// ROC, MA, and classifies the current + projected regime.
//
// It pulls config from config.GetConfig().Liquidity:
//
//	{
//	  "liquidity": {
//	    "fredApiKey": "YOUR_KEY",
//	    "rocLookbackWeeks": 12,
//	    "maLookbackWeeks": 10,
//	    "rocBullThreshold": 0.03,
//	    "rocBearThreshold": -0.03,
//	    "minConsecutiveWeeks": 3
//	  }
//	}
func GetLiquiditySnapshot() (*LiquiditySnapshot, error) {
	now := time.Now()

	// ---- Cache check ----
	cacheMu.RLock()
	if cachedSnap != nil && now.Sub(cachedAt) < cacheTTL {
		// shallow copy to avoid accidental mutation outside
		cp := *cachedSnap
		cacheMu.RUnlock()
		return &cp, nil
	}
	cacheMu.RUnlock()

	// ---- Load config ----
	cfg := config.GetConfig()
	lp := cfg.Liquidity // you will define Liquidity field in your Config struct

	params := ModelParams{
		RocLookbackWeeks:    lp.RocLookbackWeeks,
		MaLookbackWeeks:     lp.MaLookbackWeeks,
		RocBullThreshold:    lp.RocBullThreshold,
		RocBearThreshold:    lp.RocBearThreshold,
		MinConsecutiveWeeks: lp.MinConsecutiveWeeks,
	}

	// Apply defaults if not set
	if params.RocLookbackWeeks <= 0 {
		params.RocLookbackWeeks = defaultRocLookbackWeeks
	}
	if params.MaLookbackWeeks <= 0 {
		params.MaLookbackWeeks = defaultMaLookbackWeeks
	}
	if params.RocBullThreshold == 0 {
		params.RocBullThreshold = defaultRocBullThreshold
	}
	if params.RocBearThreshold == 0 {
		params.RocBearThreshold = defaultRocBearThreshold
	}
	if params.MinConsecutiveWeeks <= 0 {
		params.MinConsecutiveWeeks = defaultMinConsecutiveWeeks
	}

	apiKey := strings.TrimSpace(lp.FredApiKey)
	if apiKey == "" {
		// optional fallback: env var for dev
		apiKey = os.Getenv("FRED_API_KEY")
	}
	if apiKey == "" {
		return nil, fmt.Errorf("FRED API key missing: set liquidity.fredApiKey in config.json or FRED_API_KEY env")
	}

	// ---- Fetch data ----

	// Pull last ~2 years of data to ensure we have enough history
	end := time.Now().UTC()
	start := end.AddDate(-2, 0, 0)

	walcl, err := fetchSeriesWeekly(apiKey, seriesWALCL, start, end)
	if err != nil {
		return nil, fmt.Errorf("fetch WALCL: %w", err)
	}
	tga, err := fetchSeriesWeekly(apiKey, seriesWTREGEN, start, end)
	if err != nil {
		return nil, fmt.Errorf("fetch WTREGEN: %w", err)
	}
	rrp, err := fetchSeriesWeekly(apiKey, seriesRRPONTSYD, start, end)
	if err != nil {
		return nil, fmt.Errorf("fetch RRPONTSYD: %w", err)
	}

	if len(walcl) == 0 || len(tga) == 0 || len(rrp) == 0 {
		return nil, fmt.Errorf("one or more liquidity series has no data")
	}

	// Align by date and compute Net Liquidity
	netLiq := computeNetLiquiditySeries(walcl, tga, rrp)
	if len(netLiq) < params.RocLookbackWeeks+params.MaLookbackWeeks+5 {
		return nil, fmt.Errorf("not enough history to compute liquidity indicators")
	}

	// Compute indicators
	flags := computeIndicators(netLiq, rrp, tga, params)

	// Classify current & projected regimes
	regimeNow := classifyRegime(flags, params)
	projected := projectRegime(flags, params)

	asOf := netLiq[len(netLiq)-1].Date

	snap := &LiquiditySnapshot{
		AsOf:            asOf,
		RegimeNow:       regimeNow,
		ProjectedRegime: projected,
		Flags:           flags,
	}

	// ---- Update cache ----
	cacheMu.Lock()
	cachedSnap = snap
	cachedAt = now
	cacheMu.Unlock()

	// Return a copy so callers don't mutate cached struct
	cp := *snap
	return &cp, nil
}

// ===== Core Computations =====

func computeNetLiquiditySeries(
	walcl, tga, rrp []timePoint,
) []timePoint {
	// Align by ISO week (year, week), not exact date.
	type weekKey struct {
		Year int
		Week int
	}

	tgaWeek := make(map[weekKey]float64)
	for _, p := range tga {
		y, w := p.Date.ISOWeek()
		tgaWeek[weekKey{Year: y, Week: w}] = p.Value
	}

	rrpWeek := make(map[weekKey]float64)
	for _, p := range rrp {
		y, w := p.Date.ISOWeek()
		rrpWeek[weekKey{Year: y, Week: w}] = p.Value
	}

	var result []timePoint
	for _, wpt := range walcl {
		y, wk := wpt.Date.ISOWeek()
		key := weekKey{Year: y, Week: wk}

		t, okT := tgaWeek[key]
		r, okR := rrpWeek[key]
		if !okT || !okR {
			// if any component missing for that week, skip it
			continue
		}

		net := wpt.Value - t - r
		result = append(result, timePoint{
			Date:  wpt.Date, // use WALCL date as the anchor
			Value: net,
		})
	}

	return result
}

func computeIndicators(netLiq, rrp, tga []timePoint, p ModelParams) LiquidityFlags {
	n := len(netLiq)

	roc := computeROC(netLiq, p.RocLookbackWeeks)
	ma := computeSMA(netLiq, p.MaLookbackWeeks)

	up, down := computeConsecutiveMoves(netLiq)

	// RRP/TGA trend signals: compare last value vs 4 weeks ago
	rrpUp := seriesTrendingUp(rrp, 4)
	tgaUp := seriesTrendingUp(tga, 4)

	maUp, maDown := maTrend(netLiq, p.MaLookbackWeeks)

	return LiquidityFlags{
		Roc:                  roc,
		NetLiquidity:         netLiq[n-1].Value,
		NetLiqMA:             ma,
		RocLookbackWeeks:     p.RocLookbackWeeks,
		MaLookbackWeeks:      p.MaLookbackWeeks,
		ConsecutiveUpWeeks:   up,
		ConsecutiveDownWeeks: down,
		RRPTrendingUp:        rrpUp,
		TGATrendingUp:        tgaUp,
		MATrendingUp:         maUp,
		MATrendingDown:       maDown,
	}
}

func computeROC(series []timePoint, lookback int) float64 {
	n := len(series)
	if n <= lookback || lookback <= 0 {
		return 0
	}
	cur := series[n-1].Value
	past := series[n-1-lookback].Value
	if past == 0 {
		return 0
	}
	return (cur - past) / past
}

func computeSMA(series []timePoint, lookback int) float64 {
	n := len(series)
	if lookback <= 0 {
		return 0
	}
	if n < lookback {
		lookback = n
	}
	sum := 0.0
	for i := n - lookback; i < n; i++ {
		sum += series[i].Value
	}
	if lookback == 0 {
		return 0
	}
	return sum / float64(lookback)
}

func computeConsecutiveMoves(series []timePoint) (upStreak, downStreak int) {
	n := len(series)
	if n < 2 {
		return 0, 0
	}
	// from newest backward until trend breaks
	for i := n - 1; i > 0; i-- {
		diff := series[i].Value - series[i-1].Value
		if diff > changeEpsilon {
			if downStreak > 0 {
				break
			}
			upStreak++
		} else if diff < -changeEpsilon {
			if upStreak > 0 {
				break
			}
			downStreak++
		} else {
			// flat; stop both
			break
		}
	}
	return
}

func seriesTrendingUp(series []timePoint, lookback int) bool {
	n := len(series)
	if n <= lookback || lookback <= 0 {
		return false
	}
	cur := series[n-1].Value
	prev := series[n-1-lookback].Value
	return cur-prev > 0
}

func maTrend(series []timePoint, lookback int) (up, down bool) {
	n := len(series)
	if lookback <= 0 || n < 2*lookback {
		return false, false
	}
	curMA := computeSMA(series[n-lookback:], lookback)
	prevMA := computeSMA(series[n-2*lookback:n-lookback], lookback)
	diff := curMA - prevMA
	if diff > changeEpsilon {
		return true, false
	}
	if diff < -changeEpsilon {
		return false, true
	}
	return false, false
}

// ===== Regime Classification =====

func classifyRegime(flags LiquidityFlags, p ModelParams) LiquidityRegime {
	roc := flags.Roc

	switch {
	case roc > p.RocBullThreshold &&
		flags.ConsecutiveUpWeeks >= p.MinConsecutiveWeeks &&
		flags.MATrendingUp &&
		!flags.RRPTrendingUp &&
		!flags.TGATrendingUp:
		return RegimeLongBias

	case roc < p.RocBearThreshold &&
		flags.ConsecutiveDownWeeks >= p.MinConsecutiveWeeks &&
		(flags.RRPTrendingUp || flags.TGATrendingUp) &&
		flags.MATrendingDown:
		return RegimeShortBias

	default:
		return RegimeNeutral
	}
}

// projectRegime is a simple "next 4-8 weeks" bias projection
// based on current ROC direction and trends.
func projectRegime(flags LiquidityFlags, p ModelParams) LiquidityRegime {
	roc := flags.Roc

	// If ROC is rising and positive and MA is turning up, bias up.
	if roc > 0 && flags.MATrendingUp && flags.ConsecutiveUpWeeks > 0 &&
		!flags.RRPTrendingUp && !flags.TGATrendingUp {
		if roc > p.RocBullThreshold {
			return RegimeLongBias
		}
		return RegimeNeutral
	}

	// If ROC is negative and MA turning down and RRP/TGA rising, bias down.
	if roc < 0 && flags.MATrendingDown &&
		(flags.RRPTrendingUp || flags.TGATrendingUp) &&
		flags.ConsecutiveDownWeeks > 0 {
		if roc < p.RocBearThreshold {
			return RegimeShortBias
		}
		return RegimeNeutral
	}

	// Otherwise, neutral projection.
	return RegimeNeutral
}

// ===== FRED Fetching =====

// fetchSeriesWeekly pulls daily observations and aggregates them to weekly
// (using the last observation of each week, usually Friday/Thursday depending on series).
func fetchSeriesWeekly(apiKey, seriesID string, start, end time.Time) ([]timePoint, error) {
	raw, err := fetchFredSeries(apiKey, seriesID, start, end)
	if err != nil {
		return nil, err
	}
	// Parse dates & values
	var daily []timePoint
	for _, obs := range raw {
		if obs.Value == "." {
			continue // missing
		}
		v, err := strconv.ParseFloat(obs.Value, 64)
		if err != nil {
			continue
		}
		d, err := time.Parse("2006-01-02", obs.Date)
		if err != nil {
			continue
		}
		daily = append(daily, timePoint{
			Date:  d,
			Value: v,
		})
	}
	if len(daily) == 0 {
		return nil, fmt.Errorf("no numeric observations for %s", seriesID)
	}

	// Aggregate to weekly by taking last observation per ISO week
	type weekKey struct {
		Year int
		Week int
	}
	weeklyMap := make(map[weekKey]timePoint)
	for _, p := range daily {
		year, week := p.Date.ISOWeek()
		key := weekKey{Year: year, Week: week}
		if existing, ok := weeklyMap[key]; !ok || p.Date.After(existing.Date) {
			weeklyMap[key] = p
		}
	}

	var weekly []timePoint
	for _, v := range weeklyMap {
		weekly = append(weekly, v)
	}
	sort.Slice(weekly, func(i, j int) bool {
		return weekly[i].Date.Before(weekly[j].Date)
	})

	return weekly, nil
}

func fetchFredSeries(apiKey, seriesID string, start, end time.Time) ([]fredObservation, error) {
	params := url.Values{}
	params.Set("series_id", seriesID)
	params.Set("api_key", apiKey)
	params.Set("file_type", "json")
	params.Set("observation_start", start.Format("2006-01-02"))
	params.Set("observation_end", end.Format("2006-01-02"))

	u := fredBaseURL + "?" + params.Encode()

	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "TrendTraderGo2025-Liquidity/1.0")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("FRED API status %d", resp.StatusCode)
	}

	var fr fredResponse
	if err := json.NewDecoder(resp.Body).Decode(&fr); err != nil {
		return nil, fmt.Errorf("decode fred json: %w", err)
	}

	return fr.Observations, nil
}

// ===== Pretty Printing (for logs / debug) =====

func (s *LiquiditySnapshot) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Liquidity Snapshot as of %s\n", s.AsOf.Format("2006-01-02"))
	fmt.Fprintf(&b, "  Regime Now       : %s\n", s.RegimeNow)
	fmt.Fprintf(&b, "  Projected Regime : %s\n", s.ProjectedRegime)
	fmt.Fprintf(&b, "  Net Liquidity    : %.0f\n", s.Flags.NetLiquidity)
	fmt.Fprintf(&b, "  ROC (%dw)        : %.2f%%\n", s.Flags.RocLookbackWeeks, s.Flags.Roc*100)
	fmt.Fprintf(&b, "  MA (%dw)         : %.0f\n", s.Flags.MaLookbackWeeks, s.Flags.NetLiqMA)
	fmt.Fprintf(&b, "  Up Weeks         : %d\n", s.Flags.ConsecutiveUpWeeks)
	fmt.Fprintf(&b, "  Down Weeks       : %d\n", s.Flags.ConsecutiveDownWeeks)
	fmt.Fprintf(&b, "  RRP Trending Up  : %t\n", s.Flags.RRPTrendingUp)
	fmt.Fprintf(&b, "  TGA Trending Up  : %t\n", s.Flags.TGATrendingUp)
	fmt.Fprintf(&b, "  MA Trending Up   : %t\n", s.Flags.MATrendingUp)
	fmt.Fprintf(&b, "  MA Trending Down : %t\n", s.Flags.MATrendingDown)
	return b.String()
}
