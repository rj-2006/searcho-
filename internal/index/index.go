// Package index holds Searcho's in-memory inverted index and ranking.
//
// Personal-search commitments (Searcho v1):
//   - Field-aware: title (filename) matches are scored separately and
//     boosted — you usually remember a note by its title.
//   - Recency-aware: scores are multiplied by an exponential decay on the
//     document's modification time, so yesterday's note outranks a 2019 note.
//   - Term-frequency saturation: raw tf is capped (tf/(tf+k)) so long notes
//     do not automatically dominate.
//   - Postings carry real byte offsets for match-anchored snippets.
package index

import (
	"encoding/gob"
	"io"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"searcho/internal/tokenizer"
)

// Doc is the lightweight document record. Full content is NOT kept here —
// it lives in the storage layer (one key per doc) and is loaded lazily,
// so startup cost is proportional to metadata, not corpus size.
type Doc struct {
	ID      string   // sha256 of absolute path
	Path    string   //
	Title   string   // display title: frontmatter title, else base name minus ext
	ModTime int64    // seconds
	Size    int64    //
	Tags    []string // vault frontmatter tags (M4-lite, gob-compatible append)
}

// Posting locates a term inside one document's body, with byte offsets.
type Posting struct {
	DocID   string
	Freq    int
	Offsets []int
}

// TitlePosting is the title-field counterpart. No offsets needed:
// highlighting only targets the body snippet.
type TitlePosting struct {
	DocID string
	Freq  int
}

// PathPosting is the folder-name field: the file's directory path relative
// to its indexed root, tokenized. You remember notes by *where they live*
// ("that thing in my interviews folder") — so folder names are searchable.
type PathPosting struct {
	DocID string
	Freq  int
}

// Hit is a scored result before snippet rendering.
// Terms are matched terms sorted by IDF (highest first) and Anchors holds
// candidate body byte-offsets aligned with Terms (-1 = title-only match).
type Hit struct {
	Doc     *Doc
	Score   float64
	Terms   []string
	Anchors []int
}

// Ranking constants (personal-search tuning; single-user corpus).
const (
	TitleWeight     = 3.0  // title hit ≈ 3 body hits of same tf
	PathWeight      = 1.5  // folder-name hit ≈ 1.5 body hits
	RecencyWeight   = 0.40 // max relative bonus for a just-edited note
	RecencyHalfLife = 14.0 // days until the recency bonus halves
	TFSaturation    = 1.5  // tf/(tf+k) saturation term
)

// Index is the in-memory inverted index. All public methods are safe for
// concurrent use (TUI + future fsnotify watcher share one instance).
type Index struct {
	mu    sync.RWMutex
	docs  map[string]*Doc           // docID → doc
	body  map[string][]Posting      // term → body postings
	title map[string][]TitlePosting // term → title postings
	path  map[string][]PathPosting  // term → folder-name postings
}

func New() *Index {
	return &Index{
		docs:  make(map[string]*Doc),
		body:  make(map[string][]Posting),
		title: make(map[string][]TitlePosting),
		path:  make(map[string][]PathPosting),
	}
}

// Upsert adds or replaces a document. Replacing an existing ID first
// removes its old postings, so repeated indexing of a changed file stays
// consistent without ever double-counting.
func (ix *Index) Upsert(doc *Doc, bodyToks, titleToks, pathToks []tokenizer.Token) {
	ix.mu.Lock()
	defer ix.mu.Unlock()

	if _, ok := ix.docs[doc.ID]; ok {
		ix.removeLocked(doc.ID)
	}
	ix.docs[doc.ID] = doc

	bodyOff := make(map[string][]int)
	for _, tok := range bodyToks {
		bodyOff[tok.Text] = append(bodyOff[tok.Text], tok.Start)
	}
	for term, offs := range bodyOff {
		ix.body[term] = append(ix.body[term], Posting{
			DocID:   doc.ID,
			Freq:    len(offs),
			Offsets: offs,
		})
	}

	addFreqField := func(toks []tokenizer.Token, push func(term string, freq int)) {
		freq := make(map[string]int)
		for _, tok := range toks {
			freq[tok.Text]++
		}
		for term, f := range freq {
			push(term, f)
		}
	}
	addFreqField(titleToks, func(term string, f int) {
		ix.title[term] = append(ix.title[term], TitlePosting{DocID: doc.ID, Freq: f})
	})
	addFreqField(pathToks, func(term string, f int) {
		ix.path[term] = append(ix.path[term], PathPosting{DocID: doc.ID, Freq: f})
	})
}

// Remove drops a document and all of its postings from both fields.
func (ix *Index) Remove(docID string) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	ix.removeLocked(docID)
}

// removeLocked removes doc + postings (caller must hold the write lock).
func (ix *Index) removeLocked(docID string) {
	if _, ok := ix.docs[docID]; !ok {
		return
	}
	delete(ix.docs, docID)

	for term, posts := range ix.body {
		kept := posts[:0]
		for _, p := range posts {
			if p.DocID != docID {
				kept = append(kept, p)
			}
		}
		if len(kept) == 0 {
			delete(ix.body, term)
		} else {
			ix.body[term] = kept
		}
	}

	for term, tps := range ix.title {
		kept := tps[:0]
		for _, p := range tps {
			if p.DocID != docID {
				kept = append(kept, p)
			}
		}
		if len(kept) == 0 {
			delete(ix.title, term)
		} else {
			ix.title[term] = kept
		}
	}

	for term, pps := range ix.path {
		kept := pps[:0]
		for _, p := range pps {
			if p.DocID != docID {
				kept = append(kept, p)
			}
		}
		if len(kept) == 0 {
			delete(ix.path, term)
		} else {
			ix.path[term] = kept
		}
	}
}

// Search scores documents against the query terms and returns hits sorted
// by score (ties: most recently modified first). now is passed in so tests
// can freeze time. A term can match up to three fields (body, title,
// folder path); document frequency — and therefore IDF — is computed over
// the UNION of the fields, so one term contributes one coherent weight.
func (ix *Index) Search(terms []string, fuzzy bool, maxDistance int, now time.Time) []Hit {
	ix.mu.RLock()
	defer ix.mu.RUnlock()

	effective := terms
	if fuzzy {
		effective = ix.fuzzyExpand(terms, maxDistance)
	}

	termIDF := make(map[string]float64)
	// firstOffset: term → docID → first body hit offset (absent for non-body matches).
	firstOffset := make(map[string]map[string]int)
	scores := make(map[string]float64)

	for _, term := range effective {
		bodyPosts := ix.body[term]
		titlePosts := ix.title[term]
		pathPosts := ix.path[term]
		if len(bodyPosts) == 0 && len(titlePosts) == 0 && len(pathPosts) == 0 {
			continue
		}

		// Union document frequency across the three fields.
		dfSet := make(map[string]struct{}, len(bodyPosts)+len(titlePosts)+len(pathPosts))
		for _, p := range bodyPosts {
			dfSet[p.DocID] = struct{}{}
		}
		for _, p := range titlePosts {
			dfSet[p.DocID] = struct{}{}
		}
		for _, p := range pathPosts {
			dfSet[p.DocID] = struct{}{}
		}
		idf := ix.idf(len(dfSet))
		termIDF[term] = idf

		if len(bodyPosts) > 0 {
			if firstOffset[term] == nil {
				firstOffset[term] = make(map[string]int)
			}
			for _, p := range bodyPosts {
				scores[p.DocID] += saturate(p.Freq) * idf
				if _, seen := firstOffset[term][p.DocID]; !seen {
					if len(p.Offsets) > 0 {
						firstOffset[term][p.DocID] = p.Offsets[0]
					}
				}
			}
		}

		for _, tp := range titlePosts {
			scores[tp.DocID] += TitleWeight * idf
		}
		for _, pp := range pathPosts {
			scores[pp.DocID] += PathWeight * idf
		}
	}

	// Effective terms ordered by descending IDF — used both for the
	// anchor list and for snippet term priority in the engine.
	ordered := make([]string, 0, len(termIDF))
	for term := range termIDF {
		ordered = append(ordered, term)
	}
	sort.Slice(ordered, func(i, j int) bool {
		return termIDF[ordered[i]] > termIDF[ordered[j]]
	})

	hits := make([]Hit, 0, len(scores))
	for docID, score := range scores {
		doc, ok := ix.docs[docID]
		if !ok {
			continue // defensive: postings without a doc are untrusted
		}

		terms := make([]string, len(ordered))
		anchors := make([]int, len(ordered))
		for i, term := range ordered {
			terms[i] = term
			anchors[i] = -1
			if off, ok := firstOffset[term][docID]; ok {
				anchors[i] = off
			}
		}

		score *= recencyMultiplier(doc.ModTime, now)
		hits = append(hits, Hit{Doc: doc, Score: score, Terms: terms, Anchors: anchors})
	}

	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].Doc.ModTime > hits[j].Doc.ModTime
	})
	return hits
}

// saturate caps raw tf so very long notes do not dominate ranking.
func saturate(tf int) float64 { return float64(tf) / (float64(tf) + TFSaturation) }

// idf uses smoothed IDF: ln(1 + (N - df + 0.5) / (df + 0.5)).
// Unlike the classic log(N/df), it never collapses to 0 — which matters
// enormously for a personal index where a term matching "every" document
// is the *common case* (few docs), and 0-scores would erase all ranking
// (and look broken). Returns a positive value for any matched term.
func (ix *Index) idf(df int) float64 {
	n := float64(len(ix.docs))
	if df == 0 || n == 0 {
		return 0
	}
	return math.Log(1 + (n-float64(df)+0.5)/(float64(df)+0.5))
}

// recencyMultiplier: 1 + W·2^(-ageDays/halfLife) — a note edited today gets
// up to (1+W)× the score of an ancient one; the bonus halves every
// halfLife days.
func recencyMultiplier(modTime int64, now time.Time) float64 {
	ageDays := now.Sub(time.Unix(modTime, 0)).Hours() / 24
	if ageDays < 0 {
		ageDays = 0
	}
	return 1 + RecencyWeight*math.Pow(2, -ageDays/RecencyHalfLife)
}

// fuzzyExpand unions every vocabulary term within edit distance of any
// query term into the effective term set. Vocabulary scan is O(q×V) —
// acceptable at personal-corpus size; swap for a BK-tree if V grows.
func (ix *Index) fuzzyExpand(terms []string, maxDistance int) []string {
	seen := make(map[string]bool, len(terms))
	out := make([]string, 0, len(terms))
	add := func(term string) {
		if !seen[term] {
			seen[term] = true
			out = append(out, term)
		}
	}
	for _, q := range terms {
		add(q)
		for term := range ix.body {
			if levenshtein(q, term) <= maxDistance {
				add(term)
			}
		}
		for term := range ix.title {
			if levenshtein(q, term) <= maxDistance {
				add(term)
			}
		}
		for term := range ix.path {
			if levenshtein(q, term) <= maxDistance {
				add(term)
			}
		}
	}
	return out
}

// Stats is the live coverage signal: how many docs and distinct body terms
// exist right now. Failed-file accounting lives in the indexer layer.
type Stats struct {
	Docs  int
	Terms int
}

func (ix *Index) Stats() Stats {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	return Stats{Docs: len(ix.docs), Terms: len(ix.body)}
}

// Terms returns every distinct body term — debugging aid for the
// vocabulary-facing defects (unicode loss shows up here immediately).
func (ix *Index) Terms() []string {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	out := make([]string, 0, len(ix.body))
	for term := range ix.body {
		out = append(out, term)
	}
	sort.Strings(out)
	return out
}

// --- serialization (checkpoint) -------------------------------------------

// checkPoint is the gob layout persisted to BoltDB. Document CONTENT is not
// here — it is stored per-doc in its own bucket.
type checkPoint struct {
	Docs  map[string]*Doc
	Body  map[string][]Posting
	Title map[string][]TitlePosting
	Path  map[string][]PathPosting
}

func (ix *Index) Serialize() ([]byte, error) {
	ix.mu.RLock()
	defer ix.mu.RUnlock()

	cp := checkPoint{Docs: ix.docs, Body: ix.body, Title: ix.title, Path: ix.path}
	var buf []byte
	if err := gob.NewEncoder(&sliceWriter{buf: &buf}).Encode(cp); err != nil {
		return nil, err
	}
	return buf, nil
}

func (ix *Index) Deserialize(data []byte) error {
	ix.mu.Lock()
	defer ix.mu.Unlock()

	var cp checkPoint
	if err := gob.NewDecoder(&sliceReader{data: data}).Decode(&cp); err != nil {
		return err
	}
	if cp.Docs == nil {
		cp.Docs = make(map[string]*Doc)
	}
	if cp.Body == nil {
		cp.Body = make(map[string][]Posting)
	}
	if cp.Title == nil {
		cp.Title = make(map[string][]TitlePosting)
	}
	if cp.Path == nil {
		cp.Path = make(map[string][]PathPosting)
	}
	ix.docs, ix.body, ix.title, ix.path = cp.Docs, cp.Body, cp.Title, cp.Path
	return nil
}

// sliceWriter implements io.Writer into a byte slice.
type sliceWriter struct{ buf *[]byte }

func (w *sliceWriter) Write(p []byte) (int, error) {
	*w.buf = append(*w.buf, p...)
	return len(p), nil
}

// sliceReader implements io.Reader over a byte slice.
type sliceReader struct {
	data []byte
	pos  int
}

func (r *sliceReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, io.EOF
	}
	n := copy(p, r.data[r.pos:])
	r.pos += n
	return n, nil
}

// --- Levenshtein (two-row DP, rune-aware so multi-byte scripts measure
// correctly) ---------------------------------------------------------------

func levenshtein(a, b string) int {
	a = strings.ToLower(a)
	b = strings.ToLower(b)
	if a == b {
		return 0
	}

	ra := []rune(a)
	rb := []rune(b)
	if len(ra) == 0 {
		return len(rb)
	}
	if len(rb) == 0 {
		return len(ra)
	}

	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	curr := make([]int, len(rb)+1)

	for i := 1; i <= len(ra); i++ {
		curr[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			curr[j] = min3(prev[j]+1, curr[j-1]+1, prev[j-1]+cost)
		}
		prev, curr = curr, prev
	}
	return prev[len(rb)]
}

func min3(a, b, c int) int {
	if b < a {
		a = b
	}
	if c < a {
		a = c
	}
	return a
}

// TitleOf derives the display title from a path: base name with the
// extension stripped ("meeting-notes.md" → "meeting-notes").
func TitleOf(path string) string {
	base := filepath.Base(path)
	return strings.TrimSuffix(base, filepath.Ext(base))
}
