// Package search is Searcho's Engine facade: one object wiring storage,
// live index, and the vault indexer, shared by every frontend (TUI CLI
// today, HTTP server + fsnotify watcher in later milestones).
package search

import (
	"fmt"
	"strings"
	"time"

	"searcho/internal/index"
	"searcho/internal/storage"
	"searcho/internal/tokenizer"
	"searcho/internal/vaultindex"
)

// Result is a fully rendered hit: doc, score, and the match-anchored
// snippet with byte-relative highlight spans (for TUI/JSON styling).
type Result struct {
	Doc     *index.Doc
	Score   float64
	Terms   []string
	Snippet string
	Spans   [][2]int // byte ranges into Snippet that matched query terms
}

// Coverage is the user-facing trust signal.
type Coverage struct {
	Docs          int
	Terms         int
	Files         int
	Failed        int
	Failures      []storage.FailedFile
	LastReconcile time.Time
}

// Engine coordinates everything.
type Engine struct {
	store *storage.Store
	ix    *index.Index
	vault *vaultindex.Indexer
	tok   *tokenizer.Tokenizer
	roots []string // remembered roots for reconcile-all operations
	watch *vaultindex.Watcher
}

// Open loads storage, restores the postings checkpoint and change-detection
// cache. Startup is O(metadata), not O(corpus): content loads lazily per hit.
func Open(storagePath string) (*Engine, error) {
	store, err := storage.Open(storagePath)
	if err != nil {
		return nil, err
	}
	return newEngine(store)
}

// OpenReadOnly loads the same state but never writes — the CLI query/stats
// path. Databases that were never indexed fail with ErrNothingIndexed-like
// guidance (see storage.OpenReadOnly).
func OpenReadOnly(storagePath string) (*Engine, error) {
	store, err := storage.OpenReadOnly(storagePath)
	if err != nil {
		return nil, err
	}
	return newEngine(store)
}

// newEngine restores index state onto an open store.
func newEngine(store *storage.Store) (*Engine, error) {
	ix := index.New()
	if err := store.LoadCheckpoint(ix); err != nil {
		store.Close()
		return nil, fmt.Errorf("restore index: %w", err)
	}
	vault, err := vaultindex.New(store, ix)
	if err != nil {
		store.Close()
		return nil, err
	}
	return &Engine{store: store, ix: ix, vault: vault, tok: tokenizer.New()}, nil
}

// SetRoots records the configured roots (used by batch reconcile and the
// upcoming watcher).
func (e *Engine) SetRoots(roots []string) { e.roots = roots }

// Roots returns the configured roots.
func (e *Engine) Roots() []string { return e.roots }

// StartWatcher turns on live indexing over the configured roots (M2).
// Idempotent per engine; runs its event loop in a goroutine. Call after
// the startup reconcile so the change-detection cache is populated
// (fresh-vs-update latching in the watcher relies on it).
func (e *Engine) StartWatcher() error {
	if e.watch != nil {
		return nil
	}
	w, err := vaultindex.NewWatcher(e.vault)
	if err != nil {
		return fmt.Errorf("watcher: %w", err)
	}
	for _, root := range e.roots {
		if err := w.WatchRoot(root); err != nil {
			// a missing root here is the sweep's failure domain too; don't
			// block the other roots from going live.
			continue
		}
	}
	go w.Run()
	e.watch = w
	return nil
}

// WatchRoot live-registers an additional root (TUI ctrl+n path).
func (e *Engine) WatchRoot(root string) error {
	if e.watch == nil {
		return nil
	}
	return e.watch.WatchRoot(root)
}

// LiveEvents streams applied live-change flashes (added/updated/removed
// per path). Nil until StartWatcher; consumers must drain fast — a slow
// reader drops flashes by design.
func (e *Engine) LiveEvents() <-chan vaultindex.WatchEvent {
	if e.watch == nil {
		return nil
	}
	return e.watch.Activity
}

// StopWatcher releases the fsnotify handle (process exit does it anyway;
// this keeps long-lived server mode tidy).
func (e *Engine) StopWatcher() {
	if e.watch != nil {
		e.watch.Stop()
		e.watch = nil
	}
}

// ReconcileAll runs the reconcile sweep over all configured roots,
// collapsing per-root summaries and writing ONE aggregated coverage record.
// Each root failure is recorded, not fatal.
func (e *Engine) ReconcileAll() ([]vaultindex.ReconcileSummary, []error) {
	var sums []vaultindex.ReconcileSummary
	var errs []error
	for _, root := range e.roots {
		sum, err := e.vault.Reconcile(root)
		sums = append(sums, sum)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", root, err))
		}
	}

	// Aggregate coverage across all roots — otherwise the last root's
	// sweep overwrites the persisted counters (a real bug caught in the
	// first smoke test).
	combined := storage.Coverage{Roots: append([]string(nil), e.roots...), LastReconcile: time.Now().Unix()}
	for _, s := range sums {
		if s.Root == "" {
			continue // root failed to open; error already recorded
		}
		combined.Files += s.Files
		combined.Indexed += s.Skipped + s.Updated + s.Added
		combined.Failed += len(s.Failures)
		combined.Failures = append(combined.Failures, s.Failures...)
	}
	if err := e.vault.SaveCoverage(combined); err != nil {
		errs = append(errs, err)
	}
	return sums, errs
}

// Search tokenizes the query with the same pipeline as the body (stems,
// stop words, unicode) and returns ranked, snippet-anchored results.
func (e *Engine) Search(query string, fuzzy bool, maxDistance int) ([]Result, error) {
	terms := dedupe(e.tok.TokenTexts(query))
	if len(terms) == 0 {
		return nil, nil
	}
	now := time.Now()
	hits := e.ix.Search(terms, fuzzy, maxDistance, now)

	results := make([]Result, 0, len(hits))
	for _, h := range hits {
		res := Result{Doc: h.Doc, Score: h.Score, Terms: h.Terms}
		content, err := e.store.GetContent(h.Doc.ID)
		if err != nil {
			// Content drifted (should not happen); degrade, don't fail.
			res.Snippet = "(content unavailable)"
		} else {
			res.Snippet, res.Spans = anchoredSnippet(string(content), h, e.tok)
		}
		results = append(results, res)
		if len(results) >= 50 { // TUI renders a page; don't over-render
			break
		}
	}
	return results, nil
}

// Coverage merges live index stats with persisted reconcile accounting —
// the "did it really index everything" answer.
func (e *Engine) Coverage() Coverage {
	st := e.ix.Stats()
	cov := Coverage{Docs: st.Docs, Terms: st.Terms}
	if persisted, err := e.store.GetCoverage(); err == nil {
		cov.Files = persisted.Files
		cov.Failed = persisted.Failed
		cov.Failures = persisted.Failures
		cov.LastReconcile = time.Unix(persisted.LastReconcile, 0)
	}
	return cov
}

// Vocabulary exposes the body-term set (debugging/reporting aid).
func (e *Engine) Vocabulary() ([]string, error) {
	return e.ix.Terms(), nil
}

// Close flushes nothing (saves are explicit at reconcile time) and closes
// the DB.
func (e *Engine) Close() error { return e.store.Close() }

// anchoredSnippet extracts a snippet centered on the strongest match and
// returns byte spans (relative to the snippet) covering every query-term
// occurrence inside the window. Compact, honest highlighting — not the
// studied repo's "first N chars" prefix.
func anchoredSnippet(content string, h index.Hit, tok *tokenizer.Tokenizer) (string, [][2]int) {
	const beforeRunes = 60
	const afterRunes = 120

	// Anchor: first non-negative offset across terms, term-priority order.
	anchor := -1
	for _, off := range h.Anchors {
		if off >= 0 {
			anchor = off
			break
		}
	}
	if anchor < 0 {
		// Title-only match: fall back to the document start.
		runes := []rune(content)
		if len(runes) > beforeRunes+afterRunes {
			return strings.Join(strings.Fields(string(runes[:beforeRunes+afterRunes])), " ") + "…", nil
		}
		return strings.Join(strings.Fields(content), " "), nil
	}

	// Byte-safe window expansion to whitespace/run boundaries.
	start := max(0, anchor-beforeRunes)
	end := min(len(content), anchor+afterRunes)
	for start > 0 && !isSpaceByte(content[start-1]) {
		start--
		for !isBoundaryByte(content[start]) && start > 0 {
			start-- // don't split a multi-byte rune
		}
	}
	for end < len(content) && !isSpaceByte(content[end]) {
		end++
	}
	// Flatten whitespace: the window is rendered as ONE line (result cards
	// are single-row; a trailing newline or an embedded \n would smear the
	// layout). Token Start/End are computed on this flattened text, so
	// spans stay correct.
	text := strings.Join(strings.Fields(content[start:end]), " ")

	// Spans: re-tokenize the snippet (same pipeline as indexing) and mark
	// every token matching a query term. Handles stemming mismatch safely:
	// the stemmed term vocabulary is what both sides share.
	termSet := make(map[string]bool, len(h.Terms))
	for _, t := range h.Terms {
		termSet[t] = true
	}
	var spans [][2]int
	for _, tokn := range tok.Tokenize(text) {
		if termSet[tokn.Text] {
			spans = append(spans, [2]int{tokn.Start, tokn.End})
		}
	}

	if end < len(content) {
		text += "…"
	}
	if start > 0 {
		const ellipsis = "…"
		text = ellipsis + text
		for i := range spans {
			spans[i][0] += len(ellipsis)
			spans[i][1] += len(ellipsis)
		}
	}
	return text, spans
}

func isSpaceByte(b byte) bool {
	return b == ' ' || b == '\n' || b == '\t' || b == '\r'
}

// isBoundaryByte reports whether byte b is the first byte of a UTF-8 rune
// (continuation bytes are 0b10xxxxxx).
func isBoundaryByte(b byte) bool { return b&0xC0 != 0x80 }

func dedupe(terms []string) []string {
	seen := make(map[string]bool, len(terms))
	out := terms[:0]
	for _, t := range terms {
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}
