package judge

import (
	"testing"
	"time"

	"trendtraderv2025/m/v2/strategy"
)

func flat(n int) []strategy.Bar {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	out := make([]strategy.Bar, n)
	for i := range out {
		out[i] = strategy.Bar{Time: start.Add(time.Duration(i) * 4 * time.Hour), Open: 100, High: 101, Low: 99, Close: 100, Volume: 10}
	}
	return out
}

func TestSizeFollowsTheWarnings(t *testing.T) {
	calm := Readings{Greed: 50}
	if v := Judge("long", flat(400), flat(400), calm, nil); v.Size != 1.5 || v.Known != Tested || len(v.Warnings) != 0 {
		t.Errorf("a quiet market with every reading: %+v", v)
	}
	// Missing figures are not good news.
	if v := Judge("long", flat(400), flat(400), Unknown(), nil); v.Size != 1 {
		t.Errorf("unknown readings must not enlarge an order: %+v", v)
	}
	crowded := Readings{Funding: 0.0003, Crowd: 0.2, Taker4h: -3, Taker24: -3, Greed: 90}
	if v := Judge("long", flat(400), flat(400), crowded, nil); v.Size != 0.5 || len(v.Warnings) != 5 {
		t.Errorf("a crowded buy: %+v", v)
	}
	// The same figures are no warning against selling.
	if v := Judge("short", flat(400), flat(400), crowded, nil); len(v.Warnings) != 0 {
		t.Errorf("the short side: %+v", v)
	}
	hack := []Headline{{Title: "Major exchange hacked", Adverse: true}}
	if v := Judge("long", flat(400), flat(400), calm, hack); v.Size != 0.5 {
		t.Errorf("adverse news must shrink a buy: %+v", v)
	}
}

func TestHeadlinesAreMatchedToWhatTheyAbout(t *testing.T) {
	for _, c := range []struct {
		title, coin string
		want        bool
	}{
		{"Solana wallet exploit drains funds", "SOL", true},
		{"Solana wallet exploit drains funds", "BTC", false},
		{"Banks hit by coordinated hack", "BTC", true},
		{"New export controls on Nvidia chips", "SOXL", true},
		{"New export controls on Nvidia chips", "ETH", false},
	} {
		if got := about(c.title, c.coin); got != c.want {
			t.Errorf("%q about %s = %v", c.title, c.coin, got)
		}
	}
}
