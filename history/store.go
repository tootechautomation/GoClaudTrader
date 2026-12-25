// Package history keeps a permanent, size-limited record of real market candles, so
// strategies can be backtested on recent data. It reads public data only.
package history

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/strategy"
)

// dateLayout matches the older files under data/, but in UTC: crypto trades through the
// night, when US clock changes would make an Eastern time ambiguous.
const dateLayout = "20060102 15:04:05"

// row uses the same field names as the older files under data/.
type row struct {
	Date   string  `json:"Date"`
	Open   float64 `json:"Open"`
	High   float64 `json:"High"`
	Low    float64 `json:"Low"`
	Close  float64 `json:"Close"`
	Volume float64 `json:"Volume"`
}

// Store holds one gzipped file per symbol, timeframe and UTC day:
//
//	<root>/<source>/BTC-USD/1m/2026-12-24.json.gz
type Store struct {
	Root          string
	MaxBytes      int64 // total size limit
	RetentionDays int   // age limit for candles shorter than 1h; 0 keeps them until MaxBytes
}

var (
	dayFile    = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})\.json\.gz$`)
	safeSymbol = regexp.MustCompile(`^[A-Z0-9]+(-[A-Z0-9]+)*$`)
)

func symbolDir(symbol string) (string, error) {
	s := strings.ToUpper(strings.ReplaceAll(symbol, "/", "-"))
	if !safeSymbol.MatchString(s) {
		return "", fmt.Errorf("cannot store symbol %q", symbol)
	}
	return s, nil
}

func (s Store) seriesDir(source, symbol, tf string) (string, error) {
	sym, err := symbolDir(symbol)
	if err != nil {
		return "", err
	}
	if _, ok := market.TimeframeDuration(tf); !ok {
		return "", fmt.Errorf("unknown timeframe %q", tf)
	}
	return filepath.Join(s.Root, source, sym, tf), nil
}

// Merge adds candles to the day files. A candle already stored is replaced by the new copy.
func (s Store) Merge(source, symbol, tf string, bars []strategy.Bar) error {
	dir, err := s.seriesDir(source, symbol, tf)
	if err != nil {
		return err
	}
	days := map[string][]strategy.Bar{}
	for _, b := range bars {
		k := b.Time.UTC().Format(time.DateOnly)
		days[k] = append(days[k], b)
	}
	if len(days) == 0 {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for day, add := range days {
		path := filepath.Join(dir, day+".json.gz")
		old, err := readDay(path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			// Keep the damaged file for inspection rather than writing over it.
			if rerr := os.Rename(path, path+".damaged"); rerr != nil {
				return rerr
			}
		}
		byTime := map[int64]strategy.Bar{}
		for _, b := range append(old, add...) {
			byTime[b.Time.Unix()] = b
		}
		if err := writeDay(path, sorted(byTime)); err != nil {
			return err
		}
	}
	return nil
}

func sorted(m map[int64]strategy.Bar) []strategy.Bar {
	out := make([]strategy.Bar, 0, len(m))
	for _, b := range m {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time.Before(out[j].Time) })
	return out
}

func readDay(path string) ([]strategy.Bar, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	var rows []row
	if err := json.NewDecoder(z).Decode(&rows); err != nil {
		return nil, err
	}
	out := make([]strategy.Bar, 0, len(rows))
	for _, r := range rows {
		t, err := time.Parse(dateLayout, strings.TrimSuffix(r.Date, " UTC"))
		if err != nil {
			return nil, err
		}
		out = append(out, strategy.Bar{Time: t, Open: r.Open, High: r.High, Low: r.Low, Close: r.Close, Volume: r.Volume})
	}
	return out, nil
}

// writeDay replaces the file in one step, so a crash can't leave half a day.
func writeDay(path string, bars []strategy.Bar) error {
	rows := make([]row, len(bars))
	for i, b := range bars {
		rows[i] = row{b.Time.UTC().Format(dateLayout) + " UTC", b.Open, b.High, b.Low, b.Close, b.Volume}
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	z := gzip.NewWriter(tmp)
	err = json.NewEncoder(z).Encode(rows)
	err = errors.Join(err, z.Close(), tmp.Close())
	if err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Load returns every stored candle of a series, oldest first.
func (s Store) Load(source, symbol, tf string) ([]strategy.Bar, error) {
	dir, err := s.seriesDir(source, symbol, tf)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []strategy.Bar
	for _, e := range entries { // sorted by name, so by date
		if !dayFile.MatchString(e.Name()) {
			continue
		}
		bars, err := readDay(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Join(dir, e.Name()), err)
		}
		out = append(out, bars...)
	}
	return out, nil
}

// File is one stored day.
type File struct {
	Path, Series, Timeframe string
	Day                     time.Time
	Size                    int64
}

// Files lists the stored days, and the total size of everything under the root,
// including anything there that isn't a day file.
func (s Store) Files() (files []File, total int64, err error) {
	err = filepath.WalkDir(s.Root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil // nothing recorded yet, or a temp file that has gone
			}
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		total += info.Size()
		rel, _ := filepath.Rel(s.Root, path)
		m := dayFile.FindStringSubmatch(d.Name())
		if m == nil || len(strings.Split(rel, string(filepath.Separator))) != 4 {
			return nil
		}
		day, err := time.Parse(time.DateOnly, m[1])
		if err != nil {
			return nil
		}
		dir := filepath.Dir(rel)
		files = append(files, File{Path: path, Series: filepath.ToSlash(dir), Timeframe: filepath.Base(dir), Day: day, Size: info.Size()})
		return nil
	})
	return files, total, err
}

// Prune applies the age limit, then the size limit. It deletes only day files inside
// Root, oldest first and short candles before long ones, and always keeps each series'
// newest day. It returns how many files went and the size left.
func (s Store) Prune(now time.Time) (removed int, total int64, err error) {
	files, total, err := s.Files()
	if err != nil {
		return 0, total, err
	}
	newest := map[string]time.Time{}
	for _, f := range files {
		if f.Day.After(newest[f.Series]) {
			newest[f.Series] = f.Day
		}
	}
	short := func(f File) bool {
		d, ok := market.TimeframeDuration(f.Timeframe)
		return ok && d < time.Hour
	}
	sort.SliceStable(files, func(i, j int) bool {
		if short(files[i]) != short(files[j]) {
			return short(files[i])
		}
		return files[i].Day.Before(files[j].Day)
	})
	limit := total
	if s.MaxBytes > 0 && total > s.MaxBytes {
		limit = s.MaxBytes / 10 * 9 // leave room, so this doesn't run on every save
	}
	cutoff := now.UTC().AddDate(0, 0, -s.RetentionDays)
	for _, f := range files {
		tooOld := s.RetentionDays > 0 && short(f) && f.Day.Before(cutoff)
		if f.Day.Equal(newest[f.Series]) || (!tooOld && total <= limit) {
			continue
		}
		if err := os.Remove(f.Path); err != nil {
			return removed, total, err
		}
		removed++
		total -= f.Size
	}
	return removed, total, nil
}
