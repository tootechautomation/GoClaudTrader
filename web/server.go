// Package web serves a view-only dashboard to a browser on the same machine. It reads
// what the monitor already holds: it asks the exchange for nothing and changes nothing.
package web

import (
	"compress/gzip"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/monitor"
)

//go:embed static
var files embed.FS

// keep is how long one picture of the monitor is reused, however many pages ask.
const keep = 2 * time.Second

type server struct {
	view    func() monitor.View
	version string
	charts  loader

	mu   sync.Mutex
	last monitor.View
	at   time.Time
}

func (s *server) snapshot() monitor.View {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.at) >= keep {
		s.last, s.at = s.view(), time.Now()
	}
	return s.last
}

func (s *server) handler() http.Handler {
	static, err := fs.Sub(files, "static")
	if err != nil {
		panic(err) // impossible: the directory is embedded
	}
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServer(http.FS(static)))
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, r, build(s.snapshot(), s.version, time.Now()))
	})
	mux.HandleFunc("GET /api/candles", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		since, _ := strconv.ParseInt(q.Get("since"), 10, 64)
		v, symbol, tf := s.snapshot(), q.Get("symbol"), q.Get("tf")
		// Only what is offered, so a request can't make the app ask the exchange for anything else.
		if !slices.Contains(market.Timeframes, tf) || !slices.ContainsFunc(v.Symbols, func(sv monitor.SymbolView) bool { return sv.Symbol == symbol }) {
			http.Error(w, "unknown symbol or timeframe", http.StatusNotFound)
			return
		}
		data, ok := held(v, symbol, tf)
		if !ok {
			data = s.charts.get(r.Context(), symbol, tf)
		}
		writeJSON(w, r, draw(v, data, since))
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Only local host names, so a web page elsewhere can't reach this by DNS rebinding.
		if !local(r.Host) {
			http.Error(w, "open this as http://127.0.0.1 or http://localhost", http.StatusForbidden)
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	})
}

func local(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	ip := net.ParseIP(host)
	return host == "localhost" || (ip != nil && ip.IsLoopback())
}

func writeJSON(w http.ResponseWriter, r *http.Request, v any) {
	w.Header().Set("Content-Type", "application/json")
	if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		_ = json.NewEncoder(w).Encode(v)
		return
	}
	w.Header().Set("Content-Encoding", "gzip")
	z, _ := gzip.NewWriterLevel(w, gzip.BestSpeed) // the level is valid, so no error
	defer z.Close()
	_ = json.NewEncoder(z).Encode(v)
}

// Start serves the dashboard on addr until ctx is cancelled. Only this machine's own
// addresses are accepted: there is no password, so from elsewhere use an SSH tunnel.
// build makes feeds for the chart timeframes no strategy reads; they are the dashboard's own.
func Start(ctx context.Context, addr, version string, view func() monitor.View, build func(string, time.Duration) (market.Feed, error)) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil || !local(host) {
		return fmt.Errorf("-web %q: give a local address such as 127.0.0.1:8787", addr)
	}
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("-web: %w", err)
	}
	s := &server{view: view, version: version,
		charts: loader{build: build, feeds: map[string]market.Feed{}, data: map[string]*loaded{}}}
	srv := &http.Server{Handler: s.handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	go func() {
		if err := srv.Serve(l); !errors.Is(err, http.ErrServerClosed) {
			fmt.Println("web dashboard stopped:", err)
		}
	}()
	return nil
}
