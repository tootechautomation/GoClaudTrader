package monitor

import (
	"bufio"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Journal is the permanent record of trade ideas.
//
//	<dir>/<source>.jsonl  append-only event log; the source of truth
//	<dir>/<source>.csv    the same ideas, one row each, for Excel or Sheets
//
// Each source has its own files, so test ideas never mix with real ones.
type Journal struct {
	mu       sync.Mutex
	logPath  string
	csvPath  string
	ideas    map[int]Idea
	sorted   []Idea // ideas by ID; rebuilt on change, never modified, safe to share
	nextID   int
	Warnings []string // problems found while loading
}

// JournalPaths returns the log and CSV file paths for a source.
func JournalPaths(dir, source string) (logPath, csvPath string) {
	base := filepath.Join(dir, strings.ToLower(source))
	return base + ".jsonl", base + ".csv"
}

// OpenJournal loads any existing history for the source, creating dir if needed.
func OpenJournal(dir, source string) (*Journal, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("cannot create journal folder: %w", err)
	}
	j := &Journal{ideas: map[int]Idea{}, nextID: 1}
	j.logPath, j.csvPath = JournalPaths(dir, source)
	if err := j.load(); err != nil {
		return nil, err
	}
	j.rebuild()
	return j, nil
}

func (j *Journal) load() error {
	f, err := os.Open(j.logPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("cannot read journal: %w", err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	line := 0
	for sc.Scan() {
		line++
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		var ev Event
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			j.Warnings = append(j.Warnings, fmt.Sprintf("%s line %d is unreadable and was skipped", filepath.Base(j.logPath), line))
			continue
		}
		j.ideas[ev.Idea.ID] = ev.Idea
		if ev.Idea.ID >= j.nextID {
			j.nextID = ev.Idea.ID + 1
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("cannot read journal: %w", err)
	}
	return nil
}

// NextID reserves the next idea number.
func (j *Journal) NextID() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	id := j.nextID
	j.nextID++
	return id
}

// Record saves an event to disk and refreshes the CSV.
func (j *Journal) Record(ev Event) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	line, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(j.logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, werr := f.Write(append(line, '\n'))
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return werr
	}
	j.ideas[ev.Idea.ID] = ev.Idea
	j.rebuild()
	return j.writeCSV()
}

// Ideas returns every idea, oldest first. The slice is shared: do not modify it.
// Redrawing the screen calls this constantly, so it costs nothing until an idea changes.
func (j *Journal) Ideas() []Idea {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.sorted
}

func (j *Journal) rebuild() {
	out := make([]Idea, 0, len(j.ideas))
	for _, i := range j.ideas {
		out = append(out, i)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].ID < out[b].ID })
	j.sorted = out
}

// CSVPath returns the location of the spreadsheet copy.
func (j *Journal) CSVPath() string { return j.csvPath }

var csvHeader = []string{
	"id", "symbol", "side", "status", "opened_at", "entry", "stop_loss", "take_profit", "risk_reward",
	"closed_at", "exit", "exit_type", "result_r", "result_pct", "entry_reason", "exit_reason", "source", "strategy", "timeframe", "limit", "filled_at", "initial_stop", "cost_pct", "size", "notional", "risk_pct", "market",
}

func (j *Journal) writeCSV() error {
	ideas := j.sorted

	// Write to a temp file first so a crash can't leave a half-written CSV.
	tmp, err := os.CreateTemp(filepath.Dir(j.csvPath), ".ideas-*.csv")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	w := csv.NewWriter(tmp)
	_ = w.Write(csvHeader)
	num := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	for _, i := range ideas {
		row := []string{
			strconv.Itoa(i.ID), i.Symbol, i.Side, i.Status, i.OpenedAt.Format(time.RFC3339),
			num(i.Entry), num(i.Stop), num(i.Target), strconv.FormatFloat(i.RiskReward, 'f', 2, 64),
			"", "", i.ExitKind, "", "", i.Reason, i.ExitReason, i.Source, i.StrategyName(), i.Timeframe, num(i.Limit), "", num(i.InitialStop),
			strconv.FormatFloat(i.CostPct, 'f', 3, 64), strconv.FormatFloat(i.Size, 'g', 6, 64), strconv.FormatFloat(i.Notional, 'f', 2, 64),
			num(i.RiskPct), i.Market,
		}
		if !i.FilledAt.IsZero() {
			row[20] = i.FilledAt.Format(time.RFC3339)
		}
		if i.Trailing() { // no fixed target or reward:risk
			row[7], row[8] = "", ""
		}
		if !i.ClosedAt.IsZero() {
			row[9] = i.ClosedAt.Format(time.RFC3339)
		}
		if i.Status == StatusClosed {
			row[10] = num(i.Exit)
			row[12] = strconv.FormatFloat(i.ResultR, 'f', 2, 64)
			row[13] = strconv.FormatFloat(i.ResultPct, 'f', 3, 64)
		}
		_ = w.Write(row)
	}
	w.Flush()
	if err := w.Error(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil { // CreateTemp makes it private
		return err
	}
	return os.Rename(tmp.Name(), j.csvPath)
}
