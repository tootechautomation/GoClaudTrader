package trend

import (
	"sync"
	"time"
)

// Project is how many candles past the last one a line is drawn.
const Project = 12

// maxSearch keeps a long history from stalling a redraw: the search grows with its square.
const maxSearch = 2000

var cache = struct {
	sync.Mutex
	m map[string]cached
}{m: map[string]cached{}}

type cached struct {
	last  time.Time
	n     int
	found []Channel
}

// Cached is Find, worked out once per candle for each key, as the search is slow on a long history.
func Cached(key string, bars []Bar, barDur time.Duration) []Channel {
	if len(bars) == 0 {
		return nil
	}
	bars = bars[max(0, len(bars)-maxSearch):]
	last := bars[len(bars)-1].Time
	cache.Lock()
	defer cache.Unlock()
	if c, ok := cache.m[key]; ok && c.n == len(bars) && c.last.Equal(last) {
		return c.found
	}
	found := Find(bars, Project, barDur)
	cache.m[key] = cached{last, len(bars), found}
	return found
}
