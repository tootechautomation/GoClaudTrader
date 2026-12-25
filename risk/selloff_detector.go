package risk

import (
	"fmt"
	"math"
	"strings"
	"time"
)

type State int

const (
	StateNormal State = iota
	StateCaution
	StateSellOff
)

func (s State) String() string {
	switch s {
	case StateCaution:
		return "CAUTION"
	case StateSellOff:
		return "SELLOFF"
	default:
		return "NORMAL"
	}
}

// MinuteBar is a lightweight 1-minute candle for regime detection.
type MinuteBar struct {
	T                      time.Time
	Open, High, Low, Close float64
	Volume                 float64
	BidVol, AskVol         float64 // optional (0 if unknown)
}

type Gates struct {
	AllowLong  bool
	AllowShort bool
	SizeFactor float64
}

type Snapshot struct {
	Time  time.Time
	State State
	Score int
	Notes []string

	Price         float64
	VWAP          float64
	VolRatio      float64
	RedInLookback int
	LookbackN     int

	Gates Gates
}

type Alert struct {
	Text string
}

type Config struct {
	// Rolling windows (minutes)
	LookbackRedN int // red-candle count window
	VWAPWindowN  int // VWAP calc window
	VolWindowN   int // volume baseline window

	// Thresholds
	RedCountCaution int
	RedCountSellOff int
	VolRatioCaution float64
	VolRatioSellOff float64

	// Price stress (vs VWAP)
	VwapBelowPctCaution float64 // e.g. 0.003 = 0.30%
	VwapBelowPctSellOff float64 // e.g. 0.007 = 0.70%

	// Gates / sizing
	SizeNormal  float64
	SizeCaution float64
	SizeSellOff float64

	BlockLongInSellOff bool
}

func DefaultConfigFor(symbol string) Config {
	// Tuned for SOXL/SOXS “panic dips”: fast red-candle clustering + volume expansion + below VWAP.
	// You can tighten/loosen after a week of logs.
	cfg := Config{
		LookbackRedN: 15,
		VWAPWindowN:  30,
		VolWindowN:   30,

		RedCountCaution: 4,
		RedCountSellOff: 6,

		VolRatioCaution: 1.6,
		VolRatioSellOff: 2.3,

		VwapBelowPctCaution: 0.0030,
		VwapBelowPctSellOff: 0.0070,

		SizeNormal:  1.00,
		SizeCaution: 0.70,
		SizeSellOff: 0.40,

		BlockLongInSellOff: true,
	}

	// If you later add other symbols, you can branch here.
	_ = symbol
	return cfg
}

type SellOffDetector struct {
	cfg Config

	bars []MinuteBar

	lastSnap Snapshot
	hasLast  bool
}

func NewSellOffDetector(cfg Config) *SellOffDetector {
	return &SellOffDetector{cfg: cfg}
}

func (d *SellOffDetector) Last() Snapshot { return d.lastSnap }

// Update ingests ONE CLOSED 1m bar and returns a snapshot + optional alert.
func (d *SellOffDetector) Update(b MinuteBar) (Snapshot, *Alert) {
	d.bars = append(d.bars, b)
	// Keep enough history for all windows
	maxKeep := maxInt(d.cfg.VolWindowN, maxInt(d.cfg.VWAPWindowN, d.cfg.LookbackRedN)) + 5
	if len(d.bars) > maxKeep {
		d.bars = d.bars[len(d.bars)-maxKeep:]
	}

	s := Snapshot{
		Time:  b.T,
		Price: b.Close,
	}

	// --- VWAP over last N bars ---
	vwapN := minInt(d.cfg.VWAPWindowN, len(d.bars))
	var pv, vv float64
	for i := len(d.bars) - vwapN; i < len(d.bars); i++ {
		typ := (d.bars[i].High + d.bars[i].Low + d.bars[i].Close) / 3.0
		pv += typ * d.bars[i].Volume
		vv += d.bars[i].Volume
	}
	if vv > 0 {
		s.VWAP = pv / vv
	}

	// --- Volume ratio: current vol / mean(volWindow) ---
	volN := minInt(d.cfg.VolWindowN, len(d.bars))
	var sum float64
	for i := len(d.bars) - volN; i < len(d.bars); i++ {
		sum += d.bars[i].Volume
	}
	mean := sum / float64(maxInt(1, volN))
	if mean > 0 {
		s.VolRatio = b.Volume / mean
	}

	// --- Red candle count in lookback ---
	redN := minInt(d.cfg.LookbackRedN, len(d.bars))
	reds := 0
	for i := len(d.bars) - redN; i < len(d.bars); i++ {
		if d.bars[i].Close < d.bars[i].Open {
			reds++
		}
	}
	s.RedInLookback = reds
	s.LookbackN = redN

	// --- Scoring ---
	score := 0

	// price below VWAP
	if s.VWAP > 0 {
		belowPct := (s.VWAP - s.Price) / s.VWAP
		if belowPct >= d.cfg.VwapBelowPctCaution {
			score++
			s.Notes = append(s.Notes, fmt.Sprintf("belowVWAP(%.2f%%)", belowPct*100))
		}
		if belowPct >= d.cfg.VwapBelowPctSellOff {
			score++
			s.Notes = append(s.Notes, "deepBelowVWAP")
		}
	}

	// volume spike
	if s.VolRatio >= d.cfg.VolRatioCaution {
		score++
		s.Notes = append(s.Notes, fmt.Sprintf("volSpike(%.2fx)", s.VolRatio))
	}
	if s.VolRatio >= d.cfg.VolRatioSellOff {
		score++
		s.Notes = append(s.Notes, "bigVolSpike")
	}

	// red clustering
	if reds >= d.cfg.RedCountCaution {
		score++
		s.Notes = append(s.Notes, fmt.Sprintf("reds(%d/%d)", reds, redN))
	}
	if reds >= d.cfg.RedCountSellOff {
		score++
		s.Notes = append(s.Notes, "redCluster")
	}

	s.Score = score

	// --- State selection ---
	switch {
	case score >= 4:
		s.State = StateSellOff
	case score >= 2:
		s.State = StateCaution
	default:
		s.State = StateNormal
	}

	// --- Gates ---
	s.Gates = Gates{
		AllowLong:  true,
		AllowShort: true,
		SizeFactor: d.cfg.SizeNormal,
	}

	if s.State == StateCaution {
		s.Gates.SizeFactor = d.cfg.SizeCaution
	}
	if s.State == StateSellOff {
		s.Gates.SizeFactor = d.cfg.SizeSellOff
		if d.cfg.BlockLongInSellOff {
			s.Gates.AllowLong = false
		}
		// We generally want to allow shorts during selloff (SOXS side).
	}

	// Alert on state change
	var alert *Alert
	if d.hasLast && s.State != d.lastSnap.State {
		alert = &Alert{Text: fmt.Sprintf("SellOff state %s → %s | score=%d | %s",
			d.lastSnap.State.String(), s.State.String(), s.Score, strings.Join(s.Notes, ","))}
	}

	d.lastSnap = s
	d.hasLast = true
	return s, alert
}

func DashboardLine(s Snapshot) string {
	return fmt.Sprintf("State=%s Score=%d Px=%.4f VWAP=%.4f Vol=%.2fx Reds=%d/%d Size=%.2f L=%t S=%t Notes=%v",
		s.State.String(), s.Score, s.Price, s.VWAP, s.VolRatio, s.RedInLookback, s.LookbackN,
		s.Gates.SizeFactor, s.Gates.AllowLong, s.Gates.AllowShort, s.Notes)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// (kept for future expansions; avoid unused import errors if you add z-score later)
var _ = math.Abs
