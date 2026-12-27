package news

import (
	"strings"
	"testing"
	"time"

	"trendtraderv2025/m/v2/config"
)

func TestWarnsOnceWithinADay(t *testing.T) {
	list := []config.NewsEvent{{Name: "Fed rate decision", Time: "2027-01-27T14:00:00-05:00"}}
	dir := t.TempDir()
	at := time.Date(2027, 1, 27, 19, 0, 0, 0, time.UTC)
	var got []string
	run := func(now time.Time) {
		c, err := New(list, dir) // a new one each time, as after a restart
		if err != nil {
			t.Fatal(err)
		}
		c.now, c.Notify = func() time.Time { return now }, func(s string) { got = append(got, s) }
		if err := c.Check(); err != nil {
			t.Fatal(err)
		}
	}
	run(at.Add(-30 * time.Hour))
	if len(got) != 0 {
		t.Fatalf("warned too early: %v", got)
	}
	run(at.Add(-23 * time.Hour))
	run(at.Add(-time.Hour))
	if len(got) != 1 || !strings.Contains(got[0], "Fed rate decision") {
		t.Fatalf("want one warning, got %v", got)
	}
}

func TestBadTimeIsReported(t *testing.T) {
	if _, err := New([]config.NewsEvent{{Name: "CPI", Time: "2027-01-13 8:30"}}, t.TempDir()); err == nil {
		t.Fatal("want an error for a time that can't be read")
	}
}
