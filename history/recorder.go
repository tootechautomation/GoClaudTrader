package history

import (
	"context"
	"fmt"
	"sync"
	"time"

	"trendtraderv2025/m/v2/config"
	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/strategy"
)

const (
	startDelay = 20 * time.Second // let the strategies load first
	warnAt     = 0.8              // warn when this much of the size limit is used
	maxPending = 5000             // candles held per series while the disk can't be written
)

// StoreFromConfig returns the store described in config.json.
func StoreFromConfig(rc config.RecorderConfig) Store {
	return Store{Root: rc.Dir, MaxBytes: int64(rc.MaxMB) << 20, RetentionDays: rc.RetentionDays}
}

type series struct {
	symbol, tf string
	feed       market.Feed
	pending    []strategy.Bar // fetched but not yet saved
}

// Recorder saves finished candles on a slow timer. Between saves it only sleeps, and its
// requests share the app's request limit.
type Recorder struct {
	store  Store
	source string
	every  time.Duration
	series []*series

	mu       sync.Mutex
	problems []string
}

// NewRecorder prepares a recorder for every symbol and recorded timeframe.
func NewRecorder(mc config.MonitorConfig, feeds market.Set) (*Recorder, error) {
	r := &Recorder{store: StoreFromConfig(mc.Recorder), source: mc.Source, every: time.Duration(mc.Recorder.EveryMinutes) * time.Minute}
	for _, tf := range mc.Recorder.Timeframes {
		feed, err := feeds.Build(tf, r.every)
		if err != nil {
			return nil, fmt.Errorf("recorder: %w", err)
		}
		for _, sym := range mc.Symbols {
			if _, err := r.store.seriesDir(r.source, sym, tf); err != nil {
				return nil, fmt.Errorf("recorder: %w", err)
			}
			r.series = append(r.series, &series{symbol: sym, tf: tf, feed: feed})
		}
	}
	return r, nil
}

// Run records until ctx is cancelled.
func (r *Recorder) Run(ctx context.Context) {
	wait := startDelay
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		r.Save(ctx)
		wait = r.every
	}
}

// Save fetches what is new for each series, stores it, and applies the storage limits.
func (r *Recorder) Save(ctx context.Context) {
	var problems []string
	for _, s := range r.series {
		if ctx.Err() != nil {
			return
		}
		fetchCtx, cancel := context.WithTimeout(ctx, 90*time.Second) // includes waiting behind the charts
		snap, err := s.feed.Fetch(fetchCtx, s.symbol)
		cancel()
		if err != nil {
			problems = append(problems, fmt.Sprintf("data recorder: %s %s: %v", s.symbol, s.tf, err))
		}
		// The feed won't deliver these again, so keep them until they are on disk.
		s.pending = append(s.pending, snap.Closed...)
		if err := r.store.Merge(r.source, s.symbol, s.tf, s.pending); err != nil {
			problems = append(problems, fmt.Sprintf("data recorder: cannot save %s %s: %v", s.symbol, s.tf, err))
			if n := len(s.pending); n > maxPending {
				s.pending = s.pending[n-maxPending:]
			}
			continue
		}
		s.pending = nil
	}
	_, total, err := r.store.Prune(time.Now())
	if err != nil {
		problems = append(problems, fmt.Sprintf("data recorder: cannot apply storage limits: %v", err))
	} else if limit := r.store.MaxBytes; limit > 0 && float64(total) >= warnAt*float64(limit) {
		problems = append(problems, fmt.Sprintf("recorded data is using %.0f of %.0f MB; the oldest short candles are deleted at the limit", mb(total), mb(limit)))
	}
	r.mu.Lock()
	r.problems = problems
	r.mu.Unlock()
}

// Warnings returns the problems from the latest save, for display.
func (r *Recorder) Warnings() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.problems
}

func mb(n int64) float64 { return float64(n) / (1 << 20) }

// PrintUsage shows what is stored and how close it is to the limit.
func PrintUsage(s Store) error {
	files, total, err := s.Files()
	if err != nil {
		return err
	}
	fmt.Printf("Recorded market data in %s\n", s.Root)
	if len(files) == 0 {
		fmt.Println("Nothing recorded yet. Leave the app running with -source kraken.")
		return nil
	}
	type sum struct {
		days        int
		size        int64
		first, last time.Time
	}
	sums := map[string]*sum{}
	var order []string
	for _, f := range files {
		x := sums[f.Series]
		if x == nil {
			x = &sum{first: f.Day}
			sums[f.Series] = x
			order = append(order, f.Series)
		}
		x.days++
		x.size += f.Size
		x.last = f.Day
	}
	fmt.Printf("%-26s %6s  %-10s  %-10s %9s\n", "SERIES", "DAYS", "FROM", "TO", "MB")
	for _, k := range order {
		x := sums[k]
		fmt.Printf("%-26s %6d  %-10s  %-10s %9.2f\n", k, x.days, x.first.Format(time.DateOnly), x.last.Format(time.DateOnly), mb(x.size))
	}
	if s.MaxBytes > 0 {
		fmt.Printf("Using %.2f of %.0f MB (%.1f%%).\n", mb(total), mb(s.MaxBytes), float64(total)/float64(s.MaxBytes)*100)
	} else {
		fmt.Printf("Using %.2f MB, with no size limit set.\n", mb(total))
	}
	return nil
}
