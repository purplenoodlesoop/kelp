// The endpoints of examples/uptime that the load test uses, in plain Go: the
// same JSON, one owner goroutine, an atomic view for reads, a file per change.
package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

type Site struct {
	ID           int    `json:"id"`
	URL          string `json:"url"`
	EverySeconds int    `json:"everySeconds"`
}
type Report struct {
	Site   Site  `json:"site"`
	Checks []any `json:"checks"`
}
type Check struct {
	At           time.Time `json:"at"`
	Milliseconds int       `json:"milliseconds"`
	Outcome      any       `json:"outcome"`
}
type event struct {
	add   *Site
	hurry int
	reply chan *Report
}

func write(w http.ResponseWriter, status int, v any) {
	b, _ := json.Marshal(v)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(b)
}

func main() {
	var view atomic.Pointer[[]Report]
	view.Store(&[]Report{})
	events := make(chan event)
	go func() {
		next := 1
		for e := range events {
			old := *view.Load()
			if e.add == nil {
				var found *Report
				for i := range old {
					if old[i].Site.ID == e.hurry {
						found = &old[i]
					}
				}
				e.reply <- found
				continue
			}
			e.add.ID = next
			next++
			r := Report{*e.add, []any{Check{time.Now().UTC(), 0, map[string]any{"Down": map[string]string{
				"reason": "Get \"" + e.add.URL + "\": dial tcp 127.0.0.1:1: connect: connection refused"}}}}}
			all := append(old[:len(old):len(old)], r)
			view.Store(&all)
			b, _ := json.Marshal(all)
			os.WriteFile(os.Getenv("UPTIME_FILE")+".new", b, 0o644)
			os.Rename(os.Getenv("UPTIME_FILE")+".new", os.Getenv("UPTIME_FILE"))
			e.reply <- &r
		}
	}()
	ask := func(e event) *Report {
		e.reply = make(chan *Report, 1)
		events <- e
		return <-e.reply
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		write(w, 200, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /sites", func(w http.ResponseWriter, r *http.Request) { write(w, 200, *view.Load()) })
	mux.HandleFunc("POST /sites", func(w http.ResponseWriter, r *http.Request) {
		var s Site
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&s); err != nil || !strings.HasPrefix(s.URL, "http") {
			write(w, 400, map[string]string{"error": "bad"})
			return
		}
		write(w, 201, ask(event{add: &s}))
	})
	mux.HandleFunc("DELETE /sites/{id}", func(w http.ResponseWriter, r *http.Request) {
		if ask(event{hurry: -1}) == nil {
			write(w, 404, map[string]string{"error": "there is no site 0"})
		}
	})
	srv := &http.Server{Addr: os.Getenv("UPTIME_LISTEN"), ReadTimeout: 30 * time.Second, WriteTimeout: 90 * time.Second}
	srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		mux.ServeHTTP(w, r.WithContext(ctx))
	})
	srv.ListenAndServe()
}
