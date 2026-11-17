// Package server is M3: an HTTP/JSON facade over the same Engine the CLI
// and TUI use. Serve mode also starts the live watcher, so the browser
// dashboard, curl, and a running editor all agree with each other in
// real time. No new dependencies — stdlib net/http end to end.
package server

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"searcho/internal/search"
)

//go:embed dashboard.html
var dashboardHTML string

// searchResponse mirrors search.Result for JSON (Doc marshals its fields).
type searchResponse struct {
	Query   string       `json:"query"`
	Fuzzy   bool         `json:"fuzzy"`
	Count   int          `json:"count"`
	Results []resultJSON `json:"results"`
}

type resultJSON struct {
	Title   string   `json:"title"`
	Path    string   `json:"path"`
	Score   float64  `json:"score"`
	Pct     int      `json:"pct_of_top"`
	Snippet string   `json:"snippet"`
	Spans   [][2]int `json:"spans,omitempty"`
	Tags    []string `json:"tags,omitempty"`
	ModTime int64    `json:"mtime"`
}

type statsResponse struct {
	Docs          int      `json:"docs"`
	Terms         int      `json:"terms"`
	Files         int      `json:"files"`
	Failed        int      `json:"failed"`
	Failures      []string `json:"failures,omitempty"`
	LastReconcile string   `json:"last_reconcile,omitempty"`
}

// Run starts the API + dashboard. Blocks until the process exits.
func Run(engine *search.Engine, cfgAddr string) error {
	// One seeding sweep so a fresh `serve` searches nothing-but-safe
	// (empty is fine; an empty index must 200, not panic).
	if _, errs := engine.ReconcileAll(); len(errs) > 0 {
		fmt.Println("⌕ initial sweep:", errs[0])
	}

	if err := engine.StartWatcher(); err != nil {
		fmt.Println("⌕ live watcher unavailable (indexing still works via reindex):", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", dashboard)
	mux.HandleFunc("/api/search", withCORS(searchHandler(engine)))
	mux.HandleFunc("/api/stats", withCORS(statsHandler(engine)))
	mux.HandleFunc("/api/reindex", withCORS(reindexHandler(engine)))

	addr := cfgAddr
	if addr == "" {
		addr = ":8787"
	}
	fmt.Printf("⌕ searcho serve → http://localhost%s  (dashboard at /, API under /api)\n", addr)
	return http.ListenAndServe(addr, mux)
}

func withCORS(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		next(w, r)
	}
}

func dashboard(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(dashboardHTML))
}

func searchHandler(engine *search.Engine) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		fuzzy := r.URL.Query().Get("fuzzy") == "1" || r.URL.Query().Get("fuzzy") == "true"

		w.Header().Set("Content-Type", "application/json")
		if q == "" {
			JSON(w, http.StatusOK, searchResponse{Query: q})
			return
		}

		results, err := engine.Search(q, fuzzy, 2)
		if err != nil {
			JSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if len(results) > 50 {
			results = results[:50]
		}

		out := searchResponse{Query: q, Fuzzy: fuzzy}
		if len(results) > 0 {
			if top := results[0].Score; top > 0 {
				for _, res := range results {
					pct := int(float64(res.Score) / top * 100.0)
					out.Results = append(out.Results, resultJSON{
						Title:   res.Doc.Title,
						Path:    res.Doc.Path,
						Score:   res.Score,
						Pct:     pct,
						Snippet: res.Snippet,
						Spans:   res.Spans,
						Tags:    res.Doc.Tags,
						ModTime: res.Doc.ModTime,
					})
				}
			}
		}
		out.Count = len(out.Results)
		JSON(w, http.StatusOK, out)
	}
}

func statsHandler(engine *search.Engine) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cov := engine.Coverage()
		resp := statsResponse{
			Docs:          cov.Docs,
			Terms:         cov.Terms,
			Files:         cov.Files,
			Failed:        cov.Failed,
			LastReconcile: rfc3339Optional(cov.LastReconcile),
		}
		for _, f := range cov.Failures {
			resp.Failures = append(resp.Failures, f.Path+": "+f.Err)
		}
		JSON(w, http.StatusOK, resp)
	}
}

// rfc3339Optional avoids emitting the unix-epoch as a "real" sweep time.
func rfc3339Optional(t time.Time) string {
	if t.IsZero() || t.Unix() <= 0 {
		return ""
	}
	return t.Format("2006-01-02T15:04:05")
}

func reindexHandler(engine *search.Engine) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		sums, errs := engine.ReconcileAll()
		type summaryJSON struct {
			Root    string `json:"root"`
			Files   int    `json:"files"`
			Added   int    `json:"added"`
			Updated int    `json:"updated"`
			Skipped int    `json:"skipped"`
			Removed int    `json:"removed"`
			Failed  int    `json:"failed"`
		}
		out := struct {
			Summaries []summaryJSON `json:"summaries"`
			Errors    []string      `json:"errors,omitempty"`
		}{}
		for _, s := range sums {
			if s.Root == "" {
				continue
			}
			out.Summaries = append(out.Summaries, summaryJSON{
				Root: s.Root, Files: s.Files, Added: s.Added,
				Updated: s.Updated, Skipped: s.Skipped, Removed: s.Removed, Failed: s.Failed,
			})
		}
		for _, e := range errs {
			out.Errors = append(out.Errors, e.Error())
		}
		JSON(w, http.StatusOK, out)
	}
}

// JSON marshals pretty (demo-friendly curl output) and fails loudly.
func JSON(w http.ResponseWriter, status int, v any) {
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		fmt.Println("⌕ http encode:", err)
	}
}
