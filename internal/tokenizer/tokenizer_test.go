package tokenizer

import "testing"

// The studied repo used ASCII-only `\w+`: every non-Latin word silently
// vanished from the index. This is the core regression test of Searcho.
func TestUnicodeTokens(t *testing.T) {
	found := make(map[string]bool)
	for _, w := range New().TokenTexts("नमस्ते दुनिया") {
		found[w] = true
	}
	// Combining marks must not split words: both devanagari words survive
	// intact as single tokens.
	if !found["नमस्ते"] || !found["दुनिया"] {
		t.Fatalf("devanagari words mangled or lost: %v", found)
	}
}

func TestJapaneseNotDropped(t *testing.T) {
	if words := New().TokenTexts("日本語のノート"); len(words) == 0 {
		t.Fatal("japanese text produced zero tokens — ASCII-only regression")
	}
}

func TestByteOffsets(t *testing.T) {
	text := "Hello, नमस्ते world!"
	tokens := New().Tokenize(text)

	var hello, world *Token
	for i := range tokens {
		switch tokens[i].Text {
		case "hello":
			hello = &tokens[i]
		case "world":
			world = &tokens[i]
		}
	}
	if hello == nil || world == nil {
		t.Fatalf("missing tokens: %+v", tokens)
	}
	if text[hello.Start:hello.End] != "Hello" {
		t.Errorf("hello span: want 'Hello', got %q", text[hello.Start:hello.End])
	}
	if text[world.Start:world.End] != "world" {
		t.Errorf("world span: want 'world', got %q", text[world.Start:world.End])
	}
}

func TestStemming(t *testing.T) {
	cases := map[string]string{
		"Running": "runn", // parity with the studied repo
		"testing": "test",
		"नमस्ते":  "नमस्ते", // non-Latin suffixes must be untouched
	}
	for in, want := range cases {
		got := New().TokenTexts(in)
		if len(got) == 0 || got[0] != want {
			t.Errorf("stem %q: want %q, got %v", in, want, got)
		}
	}
}

func TestMixedRealitySplitsAtScriptBoundary(t *testing.T) {
	// Mixed-script word formed across a script change (e.g. literal "\n"
	// escapes jamming ASCII 'n' into a devanagari word) must split, so a
	// per-script query finds the note.
	words := New().TokenTexts(`note\nमशीन`)
	found := make(map[string]bool)
	for _, w := range words {
		found[w] = true
	}
	if !found["मशीन"] {
		t.Errorf("mixed-script token did not split for per-script search: %v", words)
	}
}

func TestStopWordsAndShortWords(t *testing.T) {
	words := New().TokenTexts("the quick brown fox is on it at a of")
	want := []string{"quick", "brown", "fox"}
	if len(words) != len(want) {
		t.Fatalf("want %v, got %v", want, words)
	}
	for i := range want {
		if words[i] != want[i] {
			t.Errorf("token %d: want %q, got %q", i, want[i], words[i])
		}
	}
}
