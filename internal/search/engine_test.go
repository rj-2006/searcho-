package search

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"searcho/internal/index"
	"searcho/internal/tokenizer"
)

// Regression: when a snippet is left-truncated and prefixed with "…" (3 UTF-8
// bytes), highlight spans must be shifted by len("…") so slicing Snippet[a:b]
// hits the exact matched token rather than shifting left into the ellipsis.
func TestAnchoredSnippetLeftTruncationSpans(t *testing.T) {
	prefix := strings.Repeat("background context word ", 10)
	target := "entanglement"
	suffix := " appears inside a quantum state vector description."
	content := prefix + target + suffix

	tok := tokenizer.New()
	offset := strings.Index(content, target)
	if offset <= 60 {
		t.Fatalf("expected target well past left window, got offset %d", offset)
	}

	h := index.Hit{
		Terms:   []string{target},
		Anchors: []int{offset},
	}
	snippet, spans := anchoredSnippet(content, h, tok)
	if !strings.HasPrefix(snippet, "…") {
		t.Fatalf("expected left ellipsis, got %q", snippet)
	}
	if len(spans) == 0 {
		t.Fatalf("expected at least one highlight span in %q", snippet)
	}
	for _, sp := range spans {
		a, b := sp[0], sp[1]
		if a < 0 || b > len(snippet) || a >= b {
			t.Fatalf("span [%d:%d] out of bounds for snippet len %d", a, b, len(snippet))
		}
		got := snippet[a:b]
		if !utf8.ValidString(got) {
			t.Fatalf("span [%d:%d] sliced invalid UTF-8: %q", a, b, got)
		}
		if got != target {
			t.Fatalf("span slice = %q, want %q (snippet: %q)", got, target, snippet)
		}
	}
}

func TestAnchoredSnippetMultilingualSpans(t *testing.T) {
	prefix := strings.Repeat("सामान्य पाठ जो पहले आता है ", 8)
	target := "नमस्ते"
	content := prefix + target + " दुनिया में खोज इंजन बहुत तेज है।"

	tok := tokenizer.New()
	offset := strings.Index(content, target)
	h := index.Hit{
		Terms:   tok.TokenTexts(target),
		Anchors: []int{offset},
	}
	snippet, spans := anchoredSnippet(content, h, tok)
	if len(spans) == 0 {
		t.Fatalf("expected span for Devanagari match in %q", snippet)
	}
	for _, sp := range spans {
		got := snippet[sp[0]:sp[1]]
		if !utf8.ValidString(got) || got != target {
			t.Fatalf("span slice = %q, want %q", got, target)
		}
	}
}

func TestEngineLifecycleAndReadOnly(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, "vault")
	sub := filepath.Join(root, "interview-prep")
	if err := os.MkdirAll(sub, 0755); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(tmp, "searcho.db")

	noteA := filepath.Join(sub, "distributed-locks.md")
	noteB := filepath.Join(root, "scratch.md")
	if err := os.WriteFile(noteA, []byte("---\ntitle: Distributed Locks\ntags: [systems, consensus]\n---\n\n"+
		strings.Repeat("intro filler text ", 10)+"fencing tokens prevent split brain writes.\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(noteB, []byte("quick reminder about grocery list and coffee beans"), 0644); err != nil {
		t.Fatal(err)
	}

	eng, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	eng.SetRoots([]string{root})
	sums, errs := eng.ReconcileAll()
	if len(errs) != 0 {
		t.Fatalf("reconcile errors: %v", errs)
	}
	if len(sums) != 1 || sums[0].Added != 2 {
		t.Fatalf("unexpected summaries: %+v", sums)
	}

	// Folder-path query finds the note inside interview-prep.
	hits, err := eng.Search("interview fencing", false, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Doc.Title != "Distributed Locks" {
		t.Fatalf("unexpected hits: %+v", hits)
	}
	// Verify highlighted span points to "fencing" even with left truncation.
	foundFencing := false
	for _, sp := range hits[0].Spans {
		if hits[0].Snippet[sp[0]:sp[1]] == "fencing" {
			foundFencing = true
		}
	}
	if !foundFencing {
		t.Fatalf("expected 'fencing' span in snippet %q (spans: %v)", hits[0].Snippet, hits[0].Spans)
	}

	// File extension must not match boosted title field.
	extHits, err := eng.Search("md", false, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(extHits) != 0 {
		t.Fatalf("expected 0 hits for bare extension 'md', got %d", len(extHits))
	}

	// Remove a note and reconcile deletion.
	if err := os.Remove(noteB); err != nil {
		t.Fatal(err)
	}
	sums, errs = eng.ReconcileAll()
	if len(errs) != 0 || sums[0].Removed != 1 {
		t.Fatalf("expected 1 removed, got sums=%+v errs=%v", sums, errs)
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen read-only and verify persistence.
	ro, err := OpenReadOnly(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	cov := ro.Coverage()
	if cov.Docs != 1 || cov.Files != 1 || cov.Failed != 0 {
		t.Fatalf("unexpected read-only coverage: %+v", cov)
	}
	roHits, err := ro.Search("consensus", false, 2)
	if err != nil || len(roHits) != 1 {
		t.Fatalf("expected 1 tag hit on read-only reopen, got hits=%d err=%v", len(roHits), err)
	}
}

// buildBenchCorpus generates n realistic markdown notes with frontmatter,
// folders, and varied timestamps.
func buildBenchCorpus(b *testing.B, n int) string {
	b.Helper()
	root := filepath.Join(b.TempDir(), "bench-vault")
	folders := []string{"physics", "systems", "interview-prep", "projects/searcho", "reading-notes"}
	vocab := []string{
		"quantum", "entanglement", "consensus", "raft", "boltdb", "index", "latency",
		"cache", "sharding", "unicode", "tokenizer", "levenshtein", "fuzzy", "ranking",
		"recency", "markdown", "obsidian", "frontmatter", "storage", "checkpoint",
		"goroutine", "channel", "watcher", "fsnotify", "debounce", "benchmark",
		"throughput", "memory", "allocation", "snippet", "vector", "graph",
	}
	for i := 0; i < n; i++ {
		dir := filepath.Join(root, folders[i%len(folders)])
		if err := os.MkdirAll(dir, 0755); err != nil {
			b.Fatal(err)
		}
		var sb strings.Builder
		fmt.Fprintf(&sb, "---\ntitle: Note %d %s\ntags: [%s, %s]\n---\n\n",
			i, vocab[i%len(vocab)], vocab[(i+1)%len(vocab)], vocab[(i+3)%len(vocab)])
		for j := 0; j < 60; j++ {
			sb.WriteString(vocab[(i*7+j*3)%len(vocab)])
			sb.WriteByte(' ')
			if j%12 == 11 {
				sb.WriteByte('\n')
			}
		}
		p := filepath.Join(dir, fmt.Sprintf("note-%04d.md", i))
		if err := os.WriteFile(p, []byte(sb.String()), 0644); err != nil {
			b.Fatal(err)
		}
		mod := time.Now().Add(-time.Duration(i%90) * 24 * time.Hour)
		_ = os.Chtimes(p, mod, mod)
	}
	return root
}

func BenchmarkEngineIndexCold1000(b *testing.B) {
	root := buildBenchCorpus(b, 1000)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dbPath := filepath.Join(b.TempDir(), "searcho.db")
		eng, err := Open(dbPath)
		if err != nil {
			b.Fatal(err)
		}
		eng.SetRoots([]string{root})
		if _, errs := eng.ReconcileAll(); len(errs) != 0 {
			b.Fatalf("reconcile: %v", errs)
		}
		_ = eng.Close()
	}
}

func BenchmarkEngineIndexWarm1000(b *testing.B) {
	root := buildBenchCorpus(b, 1000)
	dbPath := filepath.Join(b.TempDir(), "searcho.db")
	eng, err := Open(dbPath)
	if err != nil {
		b.Fatal(err)
	}
	defer eng.Close()
	eng.SetRoots([]string{root})
	if _, errs := eng.ReconcileAll(); len(errs) != 0 {
		b.Fatalf("seed reconcile: %v", errs)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, errs := eng.ReconcileAll(); len(errs) != 0 {
			b.Fatalf("warm reconcile: %v", errs)
		}
	}
}

func BenchmarkEngineSearchExact1000(b *testing.B) {
	root := buildBenchCorpus(b, 1000)
	dbPath := filepath.Join(b.TempDir(), "searcho.db")
	eng, err := Open(dbPath)
	if err != nil {
		b.Fatal(err)
	}
	defer eng.Close()
	eng.SetRoots([]string{root})
	if _, errs := eng.ReconcileAll(); len(errs) != 0 {
		b.Fatalf("seed reconcile: %v", errs)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := eng.Search("quantum consensus latency", false, 2); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkEngineSearchFuzzy1000(b *testing.B) {
	root := buildBenchCorpus(b, 1000)
	dbPath := filepath.Join(b.TempDir(), "searcho.db")
	eng, err := Open(dbPath)
	if err != nil {
		b.Fatal(err)
	}
	defer eng.Close()
	eng.SetRoots([]string{root})
	if _, errs := eng.ReconcileAll(); len(errs) != 0 {
		b.Fatalf("seed reconcile: %v", errs)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := eng.Search("quantm consnsus", true, 2); err != nil {
			b.Fatal(err)
		}
	}
}
