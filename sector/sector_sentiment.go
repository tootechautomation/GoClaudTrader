package sector

import (
	"fmt"
	"math"
	"sort"
	"time"
)

/*
   --------------------------------------------------------------------
   BASIC DATA TYPES
   --------------------------------------------------------------------
*/

// Bar is a minimal daily bar representation (you can adapt your own type into this).
type Bar struct {
	Time  time.Time
	Close float64
}

// SectorID is a logical ID, not a symbol.
type SectorID string

const (
	SectorSemis         SectorID = "SEMIS"
	SectorTech          SectorID = "TECH"
	SectorIndustrials   SectorID = "INDUSTRIALS"
	SectorFinancials    SectorID = "FINANCIALS"
	SectorEnergy        SectorID = "ENERGY"
	SectorUtilities     SectorID = "UTILITIES"
	SectorHealthcare    SectorID = "HEALTHCARE"
	SectorStaples       SectorID = "STAPLES"
	SectorDiscretionary SectorID = "DISCRETIONARY"
	SectorMaterials     SectorID = "MATERIALS"
	SectorRealEstate    SectorID = "REALESTATE"
)

// SectorRole is a high-level “bucket” to help rotation logic.
type SectorRole string

const (
	RoleSemiCore  SectorRole = "SEMI_CORE"
	RoleOffensive SectorRole = "OFFENSIVE"
	RoleDefensive SectorRole = "DEFENSIVE"
	RoleInflation SectorRole = "INFLATION"
)

// SectorConfig describes an ETF you want to track.
type SectorConfig struct {
	ID        SectorID
	Name      string
	ETFSymbol string
	Role      SectorRole
}

// Default universe of sector ETFs (you can edit/extend).
var DefaultSectors = []SectorConfig{
	{ID: SectorSemis, Name: "Semicndcrs", ETFSymbol: "SOXX", Role: RoleSemiCore},
	{ID: SectorTech, Name: "Technology", ETFSymbol: "XLK", Role: RoleOffensive},
	{ID: SectorIndustrials, Name: "Industrial", ETFSymbol: "XLI", Role: RoleOffensive},
	{ID: SectorFinancials, Name: "Financials", ETFSymbol: "XLF", Role: RoleOffensive},
	{ID: SectorEnergy, Name: "Energy", ETFSymbol: "XLE", Role: RoleInflation},
	{ID: SectorUtilities, Name: "Utilities", ETFSymbol: "XLU", Role: RoleDefensive},
	{ID: SectorHealthcare, Name: "Healthcare", ETFSymbol: "XLV", Role: RoleDefensive},
	{ID: SectorStaples, Name: "Cnsmr Stpl", ETFSymbol: "XLP", Role: RoleDefensive},
	{ID: SectorDiscretionary, Name: "Cnsmr Disc.", ETFSymbol: "XLY", Role: RoleOffensive},
	{ID: SectorMaterials, Name: "Materials", ETFSymbol: "XLB", Role: RoleOffensive},
	{ID: SectorRealEstate, Name: "Real Estate", ETFSymbol: "XLRE", Role: RoleDefensive},
}

/*
   --------------------------------------------------------------------
   SENTIMENT OUTPUT
   --------------------------------------------------------------------
*/

// SentimentScore is in range [-2, +2].
type SentimentScore int

// SectorSentiment is what you show in your “dashboard”.
type SectorSentiment struct {
	Config SectorConfig
	AsOf   time.Time

	Price      float64
	EMA20      float64
	AboveEMA20 bool

	RS           float64 // relative strength vs benchmark (sector / SPY)
	RSEMA20      float64
	RSAboveEMA20 bool

	Score   SentimentScore // -2 .. +2
	Role    SectorRole
	Comment string // short human-readable explanation
}

/*
   --------------------------------------------------------------------
   PUBLIC API
   --------------------------------------------------------------------
*/

// ComputeDashboard builds sentiment for each sector given:
//   - sectorCloses: map[etfSymbol][]Bar (daily, sorted by Time ascending)
//   - benchmarkCloses: []Bar for SPY (or some benchmark) used for RS
//
// Requirements:
//   - sectorCloses[ETFSymbol] and benchmarkCloses must have overlapping dates
//   - We use last 40 bars max per symbol to keep things light.
func ComputeDashboard(
	sectors []SectorConfig,
	sectorCloses map[string][]Bar,
	benchmarkCloses []Bar,
) ([]SectorSentiment, error) {
	if len(benchmarkCloses) == 0 {
		return nil, fmt.Errorf("ComputeDashboard: benchmarkCloses is empty (need SPY series)")
	}

	// Ensure sorted by time
	sort.Slice(benchmarkCloses, func(i, j int) bool {
		return benchmarkCloses[i].Time.Before(benchmarkCloses[j].Time)
	})

	// Trim benchmark to last 60 bars
	benchmarkCloses = trimToLastN(benchmarkCloses, 60)

	results := make([]SectorSentiment, 0, len(sectors))

	for _, cfg := range sectors {
		bars := sectorCloses[cfg.ETFSymbol]
		if len(bars) == 0 {
			// skip silently so your bot doesn’t crash if a symbol is missing
			continue
		}
		sort.Slice(bars, func(i, j int) bool {
			return bars[i].Time.Before(bars[j].Time)
		})
		bars = trimToLastN(bars, 60)

		sent, err := computeSectorSentiment(cfg, bars, benchmarkCloses)
		if err != nil {
			return nil, err
		}
		results = append(results, sent)
	}

	// Sort by Score desc, then by RS desc (strongest at top)
	sort.Slice(results, func(i, j int) bool {
		if results[i].Score == results[j].Score {
			return results[i].RS > results[j].RS
		}
		return results[i].Score > results[j].Score
	})

	return results, nil
}

/*
   --------------------------------------------------------------------
   INTERNALS
   --------------------------------------------------------------------
*/

func computeSectorSentiment(cfg SectorConfig, sectorBars, benchmarkBars []Bar) (SectorSentiment, error) {
	alignedSector, alignedBenchmark := alignByDate(sectorBars, benchmarkBars)
	if len(alignedSector) < 20 || len(alignedBenchmark) < 20 {
		return SectorSentiment{}, fmt.Errorf("not enough overlapping bars for %s", cfg.ETFSymbol)
	}

	// Build RS time series: sectorClose / benchmarkClose
	rs := make([]float64, len(alignedSector))
	prices := make([]float64, len(alignedSector))
	for i := range alignedSector {
		if alignedBenchmark[i].Close <= 0 {
			return SectorSentiment{}, fmt.Errorf("invalid benchmark close at %v", alignedBenchmark[i].Time)
		}
		prices[i] = alignedSector[i].Close
		rs[i] = alignedSector[i].Close / alignedBenchmark[i].Close
	}

	ema20Prices := ema(prices, 20)
	ema20RS := ema(rs, 20)

	lastIdx := len(prices) - 1
	lastPrice := prices[lastIdx]
	lastEMA := ema20Prices[lastIdx]
	lastRS := rs[lastIdx]
	lastRSEMA := ema20RS[lastIdx]

	priceAbove := lastPrice > lastEMA
	rsAbove := lastRS > lastRSEMA

	priceScore := 0
	if priceAbove {
		priceScore = 1
	} else {
		priceScore = -1
	}

	rsScore := 0
	if rsAbove {
		rsScore = 1
	} else {
		rsScore = -1
	}

	total := SentimentScore(priceScore + rsScore) // range -2..+2

	comment := buildComment(cfg, total, priceAbove, rsAbove)

	return SectorSentiment{
		Config:       cfg,
		AsOf:         alignedSector[lastIdx].Time,
		Price:        lastPrice,
		EMA20:        lastEMA,
		AboveEMA20:   priceAbove,
		RS:           lastRS,
		RSEMA20:      lastRSEMA,
		RSAboveEMA20: rsAbove,
		Score:        total,
		Role:         cfg.Role,
		Comment:      comment,
	}, nil
}

// ema computes an N-period EMA over the provided slice.
// It returns a same-length slice (leading values use a simple seed).
func ema(values []float64, period int) []float64 {
	out := make([]float64, len(values))
	if len(values) == 0 || period <= 1 {
		copy(out, values)
		return out
	}

	alpha := 2.0 / float64(period+1)

	// Seed EMA with simple average of first period
	sum := 0.0
	n := int(math.Min(float64(period), float64(len(values))))
	for i := 0; i < n; i++ {
		sum += values[i]
	}
	prev := sum / float64(n)
	for i := 0; i < len(values); i++ {
		if i < n {
			out[i] = prev
			continue
		}
		prev = alpha*values[i] + (1-alpha)*prev
		out[i] = prev
	}
	return out
}

// alignByDate aligns two series by date (day granularity).
// Returns slices where indices correspond to the same date.
func alignByDate(a, b []Bar) ([]Bar, []Bar) {
	var outA, outB []Bar
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		da := day(a[i].Time)
		db := day(b[j].Time)
		if da.Equal(db) {
			outA = append(outA, a[i])
			outB = append(outB, b[j])
			i++
			j++
		} else if da.Before(db) {
			i++
		} else {
			j++
		}
	}
	return outA, outB
}

func day(t time.Time) time.Time {
	year, month, day := t.Date()
	return time.Date(year, month, day, 0, 0, 0, 0, t.Location())
}

func trimToLastN(bars []Bar, n int) []Bar {
	if len(bars) <= n {
		return bars
	}
	return bars[len(bars)-n:]
}

func buildComment(cfg SectorConfig, score SentimentScore, priceAbove, rsAbove bool) string {
	switch score {
	case 2:
		return fmt.Sprintf("%s: strong uptrend (price & RS above 20d EMA)", cfg.Name)
	case 1:
		if priceAbove && !rsAbove {
			return fmt.Sprintf("%s: price strong, but lagging benchmark", cfg.Name)
		}
		if !priceAbove && rsAbove {
			return fmt.Sprintf("%s: outperforming benchmark, but in pullback", cfg.Name)
		}
		return fmt.Sprintf("%s: mildly bullish", cfg.Name)
	case 0:
		return fmt.Sprintf("%s: neutral / no clear edge", cfg.Name)
	case -1:
		if !priceAbove && rsAbove {
			return fmt.Sprintf("%s: under EMA, but still beating benchmark", cfg.Name)
		}
		if priceAbove && !rsAbove {
			return fmt.Sprintf("%s: above EMA, but losing to benchmark", cfg.Name)
		}
		return fmt.Sprintf("%s: mild downtrend", cfg.Name)
	case -2:
		return fmt.Sprintf("%s: strong downtrend (price & RS below 20d EMA)", cfg.Name)
	default:
		return cfg.Name
	}
}
