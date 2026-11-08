package index

import (
	"testing"
	"time"

	"searcho/internal/tokenizer"
)

func fixedNow() time.Time { return time.Unix(1_800_000_000, 0) }

func tokAll(t *testing.T, tok *tokenizer.Tokenizer, s string) []tokenizer.Token {
	t.Helper()
	return tok.Tokenize(s)
}

func TestTitleBoostBeatsBodyMatch(t *testing.T) {
	ix := New()
	tok := tokenizer.New()

	// docA: the term only in the body, repeated.
	ix.Upsert(&Doc{ID: "a", Path: "/v/notes/other.md", Title: "other", ModTime: 1}, tokAll(t, tok, "quantum quantum quantum"), tokAll(t, tok, "other"))
	// docB: the term in the title (filename).
	ix.Upsert(&Doc{ID: "b", Path: "/v/notes/quantum.md", Title: "quantum", ModTime: 1}, tokAll(t, tok, "about physics"), tokAll(t, tok, "quantum"))

	hits := ix.Search([]string{"quantum"}, false, 2, fixedNow())
	if len(hits) != 2 {
		t.Fatalf("want 2 hits, got %d", len(hits))
	}
	if hits[0].Doc.ID != "b" {
		t.Errorf("title-matching doc must rank first; got %s first", hits[0].Doc.ID)
	}
}

func TestRecencyDecayExactModTime(t *testing.T) {
	ix := New()
	tok := tokenizer.New()
	now := fixedNow()

	oldDoc := &Doc{ID: "old", Path: "/v/algo-notes.md", Title: "algo-notes", ModTime: now.Add(-365 * 24 * time.Hour).Unix()}
	newDoc := &Doc{ID: "new", Path: "/v/algo.md", Title: "algo", ModTime: now.Add(-1 * time.Second).Unix()}

	ix.Upsert(oldDoc, tokAll(t, tok, "dijkstra citation"), tokAll(t, tok, "algo-notes"))
	ix.Upsert(newDoc, tokAll(t, tok, "dijkstra citation"), tokAll(t, tok, "algo"))

	hits := ix.Search([]string{"dijkstra"}, false, 2, now)
	if len(hits) != 2 {
		t.Fatalf("want 2 hits, got %d", len(hits))
	}
	// Identical lexical scores; recency must decide the order.
	if hits[0].Doc.ID != "new" {
		t.Errorf("recent note must outrank year-old note; got %s first", hits[0].Doc.ID)
	}
}

func TestTFSaturation(t *testing.T) {
	ix := New()
	tok := tokenizer.New()

	// 1 occurrence vs 50 occurrences, otherwise equal docs.
	ix.Upsert(&Doc{ID: "few", Path: "/v/few.md", Title: "few", ModTime: 0}, tokAll(t, tok, "sparrow"), tokAll(t, tok, "few"))
	boring := make([]string, 0, 60)
	for i := 0; i < 50; i++ {
		boring = append(boring, "sparrow")
	}
	ix.Upsert(&Doc{ID: "many", Path: "/v/many.md", Title: "many", ModTime: 0}, tokAll(t, tok, join(boring)), tokAll(t, tok, "many"))

	hits := ix.Search([]string{"sparrow"}, false, 2, fixedNow())
	if len(hits) != 2 {
		t.Fatalf("want 2 hits, got %d", len(hits))
	}
	// Saturation: 50× frequency must NOT be ~50× the score.
	ratio := hits[0].Score / hits[1].Score
	if ratio > 10 {
		t.Errorf("tf saturation too weak: ratio %.2f (want < 10)", ratio)
	}
}

func TestAnchorsAreByteOffsets(t *testing.T) {
	ix := New()
	tok := tokenizer.New()

	content := "intro line\nsecond line mentions dijkstra here\nmore text about dijkstra algorithm"
	ix.Upsert(&Doc{ID: "d", Path: "/v/d.md", Title: "d", ModTime: 0}, tokAll(t, tok, content), tokAll(t, tok, "d"))

	hits := ix.Search([]string{"dijkstra"}, false, 2, fixedNow())
	if len(hits) != 1 {
		t.Fatalf("want 1 hit, got %d", len(hits))
	}
	anchor := hits[0].Anchors[0]
	if content[anchor:anchor+len("dijkstra")] != "dijkstra" {
		t.Errorf("anchor not a real byte offset into content: %d → %q", anchor, content[anchor:anchor+8])
	}
}

func TestRemoveCleansBothFields(t *testing.T) {
	ix := New()
	tok := tokenizer.New()
	ix.Upsert(&Doc{ID: "x", Path: "/v/x.md", Title: "x", ModTime: 0}, tokAll(t, tok, "golang search"), tokAll(t, tok, "x"))
	ix.Remove("x")
	if st := ix.Stats(); st.Docs != 0 || st.Terms != 0 {
		t.Errorf("remove left residue: %+v", st)
	}
}

func TestUpsertReplacesPostings(t *testing.T) {
	ix := New()
	tok := tokenizer.New()
	ix.Upsert(&Doc{ID: "y", Path: "/v/y.md", Title: "y", ModTime: 0}, tokAll(t, tok, "alpha beta"), tokAll(t, tok, "y"))
	ix.Upsert(&Doc{ID: "y", Path: "/v/y.md", Title: "y", ModTime: 1}, tokAll(t, tok, "gamma"), tokAll(t, tok, "y"))

	if hits := ix.Search([]string{"alpha"}, false, 2, fixedNow()); len(hits) != 0 {
		t.Error("stale postings survived upsert")
	}
	if hits := ix.Search([]string{"gamma"}, false, 2, fixedNow()); len(hits) != 1 {
		t.Error("new postings missing after upsert")
	}
}

func TestFuzzyFindsTypo(t *testing.T) {
	ix := New()
	tok := tokenizer.New()
	ix.Upsert(&Doc{ID: "p", Path: "/v/p.md", Title: "p"}, tokAll(t, tok, "python programming"), tokAll(t, tok, "p"))

	hits := ix.Search([]string{"pythn"}, true, 2, fixedNow())
	if len(hits) == 0 {
		t.Error("fuzzy search should find python via edit distance")
	}
}

func join(words []string) string {
	out := ""
	for i, w := range words {
		if i > 0 {
			out += " "
		}
		out += w
	}
	return out
}
