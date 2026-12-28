// Package strength keeps a paper book that holds the coins that have risen most against
// those that have risen least: long the strongest, short the weakest. It places no orders.
//
// The book is cut into seven slices and one is chosen afresh each day, so each is held a
// week. Testing showed that rebalancing everything on one weekday made the result depend
// heavily on which day was picked.
package strength

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/strategy"
)

const (
	slicesN   = 7
	day       = 24 * time.Hour
	bar       = 4 * time.Hour
	pollEvery = 5 * time.Minute
)

// Settings say what to rank and how much to hold.
type Settings struct {
	Coins        []string // such as "BTC/USD"
	LookbackDays int      // the move that ranks them
	Each         int      // how many on each side
	Dollars      float64  // bought and sold short together, across all seven slices
	CostPct      float64  // fee and slippage on each dollar traded, as a percent
}

// Position is one coin held in one slice.
type Position struct {
	Symbol string  `json:"symbol"`
	Side   int     `json:"side"` // 1 long, -1 short
	Entry  float64 `json:"entry"`
	Units  float64 `json:"units"`
}

// Slice is a seventh of the book.
type Slice struct {
	Ranked    time.Time  `json:"ranked"` // the midnight its ranking was made from
	Positions []Position `json:"positions"`
}

// State is what is kept in the journal.
type State struct {
	Started time.Time      `json:"started"`
	Slices  [slicesN]Slice `json:"slices"`
	Banked  float64        `json:"banked"` // closed results, after fees
	Fees    float64        `json:"fees"`
	Daily   []Mark         `json:"daily"` // the book's worth at each day's change
}

// Mark is the total result at a time.
type Mark struct {
	At     time.Time `json:"at"`
	Result float64   `json:"result"`
}

// Book runs the paper book.
type Book struct {
	Notify func(string)

	cfg  Settings
	feed market.Feed // 4h candles
	path string
	now  func() time.Time

	mu      sync.Mutex
	state   State
	bars    map[string][]strategy.Bar
	price   map[string]float64
	problem string
}

// Path is where the book is kept.
func Path(journalDir string) string { return filepath.Join(journalDir, "strength.json") }

func load(path string) (State, error) {
	var s State
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return s, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

// Open reads the book, or starts an empty one.
func Open(journalDir string, cfg Settings, feed market.Feed) (*Book, error) {
	if cfg.Each <= 0 || len(cfg.Coins) < 2*cfg.Each || cfg.LookbackDays <= 0 || cfg.Dollars <= 0 {
		return nil, fmt.Errorf("strength: needs a look-back, a size, and at least %d coins", 2*max(cfg.Each, 1))
	}
	path := Path(journalDir)
	state, err := load(path)
	return &Book{cfg: cfg, feed: feed, path: path, state: state, now: time.Now, Notify: func(string) {},
		bars: map[string][]strategy.Bar{}, price: map[string]float64{}}, err
}

// Run keeps the book until ctx ends.
func (b *Book) Run(ctx context.Context) {
	for {
		problem := ""
		for _, sym := range b.cfg.Coins {
			if err := b.fetch(ctx, sym); err != nil && ctx.Err() == nil {
				problem = sym + ": " + err.Error()
			}
		}
		if ctx.Err() != nil {
			return
		}
		note, err := b.update()
		if err != nil {
			problem = err.Error()
		}
		b.mu.Lock()
		b.problem = problem
		b.mu.Unlock()
		if note != "" {
			b.Notify(note)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pollEvery):
		}
	}
}

func (b *Book) fetch(ctx context.Context, sym string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	snap, err := b.feed.Fetch(ctx, sym)
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	have := b.bars[sym]
	for _, c := range snap.Closed {
		if n := len(have); n == 0 || c.Time.After(have[n-1].Time) {
			have = append(have, c)
		}
	}
	b.bars[sym] = have[max(len(have)-1000, 0):]
	if snap.Last > 0 {
		b.price[sym] = snap.Last
	}
	return nil
}

// closeAt is the price at a midnight: the close of the candle that ended then.
func closeAt(bars []strategy.Bar, at time.Time) (float64, bool) {
	i, ok := slices.BinarySearchFunc(bars, at.Add(-bar), func(c strategy.Bar, t time.Time) int { return c.Time.Compare(t) })
	if !ok {
		return 0, false
	}
	return bars[i].Close, true
}

// rank gives the strongest and weakest coins as of a midnight. It needs every coin, so a
// feed that is missing one can't quietly change the choice.
func (b *Book) rank(at time.Time) (strong, weak []string, ok bool) {
	move := map[string]float64{}
	for _, sym := range b.cfg.Coins {
		now, ok1 := closeAt(b.bars[sym], at)
		then, ok2 := closeAt(b.bars[sym], at.Add(-time.Duration(b.cfg.LookbackDays)*day))
		if !ok1 || !ok2 || then <= 0 || b.price[sym] <= 0 {
			return nil, nil, false
		}
		move[sym] = now/then - 1
	}
	order := slices.Clone(b.cfg.Coins)
	slices.SortStableFunc(order, func(x, y string) int {
		switch {
		case move[x] > move[y]:
			return -1
		case move[x] < move[y]:
			return 1
		}
		return 0
	})
	return order[:b.cfg.Each], order[len(order)-b.cfg.Each:], true
}

// due is the newest midnight that falls to slice s.
func due(s int, now time.Time) time.Time {
	today := now.Unix() / int64(day/time.Second)
	back := ((today-int64(s))%slicesN + slicesN) % slicesN
	return time.Unix((today-back)*int64(day/time.Second), 0).UTC()
}

// update chooses afresh any slice whose day has come, and saves.
func (b *Book) update() (note string, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now().UTC()
	before := b.net()
	changed := 0
	for s := range b.state.Slices {
		sl := &b.state.Slices[s]
		at := due(s, now)
		if !at.After(sl.Ranked) {
			continue
		}
		strong, weak, ok := b.rank(at)
		if !ok {
			return "", fmt.Errorf("waiting for candles for every coin before choosing")
		}
		b.turn(sl, strong, weak)
		sl.Ranked = at
		changed++
	}
	if changed == 0 {
		return "", nil
	}
	if b.state.Started.IsZero() {
		b.state.Started = now
	}
	total := b.state.Banked + b.open()
	b.state.Daily = append(b.state.Daily, Mark{now, total})
	if err := b.save(); err != nil {
		return "", err
	}
	var moves []string
	after := b.net()
	for _, sym := range b.cfg.Coins {
		if d := after[sym] - before[sym]; math.Abs(d) >= 1 {
			verb := "bought"
			if d < 0 {
				verb = "sold"
			}
			coin, _, _ := strings.Cut(sym, "/")
			moves = append(moves, fmt.Sprintf("%s $%.0f %s", verb, math.Abs(d), coin))
		}
	}
	if len(moves) == 0 {
		return "", nil
	}
	return fmt.Sprintf("💪 STRENGTH book, paper\n%s\n%s\nResult since %s: %+.2f$", strings.Join(moves, ", "), holdings(after), b.state.Started.Format("01-02"), total), nil
}

// turn changes a slice to hold the chosen coins. A coin staying on the same side is left
// alone, so it costs nothing.
func (b *Book) turn(sl *Slice, strong, weak []string) {
	want := map[string]int{}
	for _, s := range strong {
		want[s] = 1
	}
	for _, s := range weak {
		want[s] = -1
	}
	size := b.cfg.Dollars / slicesN / float64(2*b.cfg.Each)
	var kept []Position
	for _, p := range sl.Positions {
		if want[p.Symbol] == p.Side {
			kept = append(kept, p)
			delete(want, p.Symbol)
			continue
		}
		price := b.price[p.Symbol]
		if price <= 0 {
			price = p.Entry // no longer followed
		}
		fee := p.Units * price * b.cfg.CostPct / 100
		b.state.Banked += float64(p.Side)*(price-p.Entry)*p.Units - fee
		b.state.Fees += fee
	}
	for _, sym := range b.cfg.Coins {
		if side, ok := want[sym]; ok {
			fee := size * b.cfg.CostPct / 100
			b.state.Banked -= fee
			b.state.Fees += fee
			kept = append(kept, Position{Symbol: sym, Side: side, Entry: b.price[sym], Units: size / b.price[sym]})
		}
	}
	sl.Positions = kept
}

// open is the result of what is held, at the latest prices.
func (b *Book) open() float64 {
	total := 0.0
	for _, sl := range b.state.Slices {
		for _, p := range sl.Positions {
			if price := b.price[p.Symbol]; price > 0 {
				total += float64(p.Side) * (price - p.Entry) * p.Units
			}
		}
	}
	return total
}

// net is the dollars held in each coin across the slices; negative is short.
func (b *Book) net() map[string]float64 {
	out := map[string]float64{}
	for _, sl := range b.state.Slices {
		for _, p := range sl.Positions {
			price := b.price[p.Symbol]
			if price <= 0 {
				price = p.Entry
			}
			out[p.Symbol] += float64(p.Side) * p.Units * price
		}
	}
	return out
}

func holdings(net map[string]float64) string {
	var long, short []string
	syms := make([]string, 0, len(net))
	for s := range net {
		syms = append(syms, s)
	}
	slices.SortFunc(syms, func(x, y string) int {
		if d := math.Abs(net[y]) - math.Abs(net[x]); d != 0 {
			return int(math.Copysign(1, d))
		}
		return strings.Compare(x, y)
	})
	for _, s := range syms {
		coin, _, _ := strings.Cut(s, "/")
		switch v := net[s]; {
		case v >= 1:
			long = append(long, fmt.Sprintf("%s $%.0f", coin, v))
		case v <= -1:
			short = append(short, fmt.Sprintf("%s $%.0f", coin, -v))
		}
	}
	return "Long: " + strings.Join(long, ", ") + "\nShort: " + strings.Join(short, ", ")
}

func (b *Book) save() error {
	raw, err := json.MarshalIndent(b.state, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(b.path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(b.path+".tmp", raw, 0o644); err != nil {
		return err
	}
	return os.Rename(b.path+".tmp", b.path)
}

// Brief is the book's result in a few words.
func (b *Book) Brief() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state.Started.IsZero() {
		return ""
	}
	return fmt.Sprintf("strength %+.0f$", b.state.Banked+b.open())
}

// Lines is the book's part of the live screen.
func (b *Book) Lines() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	head := "Strength book (paper, apart from the account)"
	switch {
	case b.state.Started.IsZero() && b.problem != "":
		return []string{head + " · " + b.problem}
	case b.state.Started.IsZero():
		return []string{head + ": loading prices"}
	}
	open := b.open()
	head += fmt.Sprintf(": %+.2f$ since %s (%+.2f$ still open) · go run . strength", b.state.Banked+open, b.state.Started.Format("01-02"), open)
	if b.problem != "" {
		head += " · " + b.problem
	}
	return append([]string{head}, strings.Split(holdings(b.net()), "\n")...)
}

// Report prints the book as last saved.
func Report(out io.Writer, path string) error {
	s, err := load(path)
	if err != nil {
		return err
	}
	if s.Started.IsZero() {
		fmt.Fprintln(out, "The strength book hasn't started yet: run the monitor.")
		return nil
	}
	net := map[string]float64{}
	for _, sl := range s.Slices {
		for _, p := range sl.Positions {
			net[p.Symbol] += float64(p.Side) * p.Units * p.Entry
		}
	}
	fmt.Fprintf(out, "Strength book, paper, started %s. Fees paid so far %.2f$; closed results after fees %+.2f$.\n\n", s.Started.Format("2006-01-02"), s.Fees, s.Banked)
	fmt.Fprintf(out, "Held (at the prices paid):\n%s\n\nWorth at each day's change, open trades included:\n", holdings(net))
	for _, m := range s.Daily[max(len(s.Daily)-14, 0):] {
		fmt.Fprintf(out, "  %s  %+9.2f$\n", m.At.Format("01-02 15:04"), m.Result)
	}
	fmt.Fprintln(out, "\nTesting made about 12-16% a year with falls of 26-37%. Funding is not counted here. A few weeks tell nothing.")
	return nil
}
