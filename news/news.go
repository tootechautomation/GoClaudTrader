// Package news warns ahead of scheduled releases that tend to move prices, such as Federal
// Reserve rate decisions. It knows only when they happen, not which way price will go, and
// it neither places nor blocks trades.
package news

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"trendtraderv2025/m/v2/config"
)

const (
	warnBefore = 24 * time.Hour
	showAfter  = 2 * time.Hour
	checkEvery = 5 * time.Minute
)

// Event is one scheduled release.
type Event struct {
	Name string
	At   time.Time
}

// Calendar warns about the events listed in config.json.
type Calendar struct {
	events []Event
	path   string // which warnings have been sent, so a restart doesn't repeat them
	now    func() time.Time
	Notify func(text string) // may be nil

	mu   sync.Mutex
	sent map[string]bool
}

// New reads the configured events and the record of warnings already sent.
func New(list []config.NewsEvent, journalDir string) (*Calendar, error) {
	c := &Calendar{path: filepath.Join(journalDir, "news_sent.json"), now: time.Now, sent: map[string]bool{}}
	for _, e := range list {
		at, err := time.Parse(time.RFC3339, e.Time)
		if err != nil {
			return nil, fmt.Errorf("newsEvents: %q has time %q; write it like 2027-01-27T14:00:00-05:00", e.Name, e.Time)
		}
		c.events = append(c.events, Event{Name: e.Name, At: at})
	}
	sort.Slice(c.events, func(i, j int) bool { return c.events[i].At.Before(c.events[j].At) })
	raw, err := os.ReadFile(c.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		if err := json.Unmarshal(raw, &c.sent); err != nil {
			return nil, fmt.Errorf("%s is unreadable: %w", c.path, err)
		}
	}
	return c, nil
}

func (c *Calendar) due(now time.Time) []Event {
	var out []Event
	for _, e := range c.events {
		if now.After(e.At.Add(-warnBefore)) && now.Before(e.At.Add(showAfter)) {
			out = append(out, e)
		}
	}
	return out
}

func text(e Event, now time.Time) string {
	when := e.At.UTC().Format("Mon 15:04 UTC")
	if left := e.At.Sub(now); left > 0 {
		return fmt.Sprintf("⚠️ %s at %s, in %s. Expect bigger moves; direction unknown.", e.Name, when, strings.TrimSuffix(left.Round(time.Minute).String(), "0s"))
	}
	return fmt.Sprintf("⚠️ %s was released at %s. Price may still be swinging.", e.Name, when)
}

// Lines is the calendar's part of the live screen.
func (c *Calendar) Lines() []string {
	now := c.now()
	var out []string
	for _, e := range c.due(now) {
		out = append(out, text(e, now))
	}
	if n := len(c.events); n == 0 || c.events[n-1].At.Before(now) {
		out = append(out, "News calendar has no future dates: add them under newsEvents in config.json.")
	}
	return out
}

// Check sends one warning for each event that has come within a day.
func (c *Calendar) Check() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	for _, e := range c.due(now) {
		key := e.At.UTC().Format(time.RFC3339) + " " + e.Name
		if c.sent[key] || !now.Before(e.At) {
			continue
		}
		c.sent[key] = true
		if c.Notify != nil {
			c.Notify(text(e, now))
		}
		raw, err := json.Marshal(c.sent)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(c.path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(c.path, raw, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// Run checks until ctx ends.
func (c *Calendar) Run(ctx context.Context) {
	for {
		_ = c.Check() // a failed write only means the warning may repeat after a restart
		select {
		case <-ctx.Done():
			return
		case <-time.After(checkEvery):
		}
	}
}
