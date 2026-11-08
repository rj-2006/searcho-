// Package tokenizer splits text into normalized tokens carrying byte offsets
// into the ORIGINAL text, so results can build match-anchored snippets.
//
// Design commitments (Searcho v1):
//   - Unicode-aware: any unicode letter/digit/underscore forms tokens.
//     (The naive regexp `\w+` approach is ASCII-only and silently drops
//     non-Latin words — verified defect in the studied repo.)
//   - Positions are byte offsets [Start, End) in the original text,
//     enabling phrase-ready indexing and anchored snippets.
//   - Documents and queries pass through the exact same pipeline.
package tokenizer

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Token is a normalized term with its byte span in the source text.
// Multiple tokens can share Text (e.g. the recurring word for "the")
// while holding different byte positions.
type Token struct {
	Text  string
	Start int // byte offset of first byte of the original word
	End   int // byte offset past the last byte of the original word
}

var stopWords = map[string]bool{
	"a": true, "an": true, "and": true, "are": true, "as": true, "at": true,
	"be": true, "by": true, "for": true, "from": true, "has": true, "he": true,
	"in": true, "is": true, "it": true, "its": true, "of": true, "on": true,
	"that": true, "the": true, "to": true, "was": true, "will": true, "with": true,
}

const minTokenRunes = 2

// Tokenizer normalizes words into index terms.
type Tokenizer struct{}

func New() *Tokenizer { return &Tokenizer{} }

// isWordRune matches unicode letters, digits, underscore AND combining
// marks (Mn/Mc/Mm). Marks matter: without them, Devanagari matras split
// "नमस्ते" into single-rune fragments that vanish below the length
// threshold — the non-Latin equivalent of the ASCII-only `\w` defect.
func isWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) ||
		unicode.In(r, unicode.Mn, unicode.Mc, unicode.Me)
}

// Tokenize scans text rune-by-rune, emitting one Token per word after
// normalization. Token order in the result follows text order; a token's
// Start/End always index the original (un-normalized) text bytes.
//
// Words also break at SCRIPT boundaries (ASCII letter ↔ non-ASCII letter),
// so mixed-script text like "nमशीन" indexes as "n" and "मशीन" — people
// search in a single script, so cross-script words must not merge.
func (t *Tokenizer) Tokenize(text string) []Token {
	tokens := make([]Token, 0, 64)

	start := -1
	prevByteClass := 0
	flush := func(end int) {
		if start < 0 {
			return
		}
		raw := text[start:end]
		if norm := t.normalize(raw); norm != "" && !stopWords[norm] {
			tokens = append(tokens, Token{Text: norm, Start: start, End: end})
		}
		start = -1
	}

	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		switch {
		case isWordRune(r):
			class := byteClass(r)
			if start < 0 {
				start, prevByteClass = i, class
			} else if unicode.In(r, unicode.Mn, unicode.Mc, unicode.Me) {
				// combining marks always belong to the running word
			} else if class != prevByteClass {
				flush(i)
				start, prevByteClass = i, class
			}
		default:
			flush(i)
		}
		i += size
	}
	flush(len(text))

	return tokens
}

// byteClass partitions base runes: ASCII (Latin) vs non-ASCII letters.
// Script changes between these two classes end a word.
func byteClass(r rune) int {
	if r < 0x80 {
		return 1 // ASCII letters/digits/underscore
	}
	return 2 // non-ASCII letters
}

// TokenTexts returns just the normalized terms, in scan order.
func (t *Tokenizer) TokenTexts(text string) []string {
	tokens := t.Tokenize(text)
	terms := make([]string, len(tokens))
	for i, tok := range tokens {
		terms[i] = tok.Text
	}
	return terms
}

// normalize lowercases (unicode-aware), and applies simple optional suffix
// stemming. Returns "" when the word is below minTokenRunes.
func (t *Tokenizer) normalize(word string) string {
	word = strings.ToLower(word)
	if utf8.RuneCountInString(word) < minTokenRunes {
		return ""
	}
	return stem(word)
}

// stem strips a small set of common suffixes, operating on runes so
// multi-byte scripts are measured correctly.
func stem(word string) string {
	runes := []rune(word)
	for _, suffix := range []string{"ing", "ed", "ly", "es", "s"} {
		sr := []rune(suffix)
		if len(runes) > len(sr)+2 && string(runes[len(runes)-len(sr):]) == suffix {
			return string(runes[:len(runes)-len(sr)])
		}
	}
	return word
}
