// Package vaultindex ingests filesystem roots into the index:
// walking, filtering, SHA-256-hash-based change detection with an
// mtime/size pre-filter, and — critically — reconciliation of files that
// disappeared from disk (the studied repository never removed anything).
package vaultindex

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"searcho/internal/index"
	"searcho/internal/obsidian"
	"searcho/internal/storage"
	"searcho/internal/tokenizer"
)

// skipDirs never descend into (OS/editor noise; hidden dirs generally).
var skipDirs = map[string]bool{
	".git": true, ".obsidian": true, "node_modules": true,
	".venv": true, "venv": true, "target": true, "dist": true,
	"bin": true, "build": true,
}

// indexExts: personal-corpus allow-list. "" covers extension-less files
// (Makefile, README, LICENSE...).
var indexExts = map[string]bool{
	".md": true, ".txt": true, ".org": true,
	".go": true, ".py": true, ".js": true, ".ts": true,
	".java": true, ".c": true, ".cpp": true, ".h": true, ".rs": true, ".rb": true,
	".php": true, ".sh": true, ".sql": true,
	".yml": true, ".yaml": true, ".json": true, ".toml": true, ".xml": true,
	".html": true, ".css": true, "": true,
}

// ReconcileSummary reports one reconcile pass, including coverage counts.
type ReconcileSummary struct {
	Root          string
	Files         int // candidate files seen
	Added         int
	Updated       int
	Skipped       int // unchanged (hash/mtime cache hit)
	Removed       int // deleted from disk, pruned from index
	Failed        int
	Failures      []storage.FailedFile
	ElapsedMillis int64
}

// Indexer owns the ingest pipeline.
type Indexer struct {
	store *storage.Store
	ix    *index.Index
	tok   *tokenizer.Tokenizer

	mu    sync.Mutex
	cache map[string]storage.FileMeta // path → change-detection record
	now   func() time.Time            // injectable for tests
}

func New(store *storage.Store, ix *index.Index) (*Indexer, error) {
	cache, err := store.GetCache()
	if err != nil {
		return nil, fmt.Errorf("load file cache: %w", err)
	}
	return &Indexer{
		store: store,
		ix:    ix,
		tok:   tokenizer.New(),
		cache: cache,
		now:   time.Now,
	}, nil
}

// Reconcile brings one root up to date: adds new files, re-indexes changed
// files, prunes files that vanished, skips everything unchanged, and
// records (not swallows) failures so coverage stays honest.
func (vx *Indexer) Reconcile(root string) (ReconcileSummary, error) {
	start := time.Now()
	root, err := filepath.Abs(root)
	if err != nil {
		return ReconcileSummary{}, fmt.Errorf("abs path %s: %w", root, err)
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return ReconcileSummary{}, fmt.Errorf("root is not a directory: %s", root)
	}

	sum := ReconcileSummary{Root: root}
	seen := make(map[string]bool) // paths under this root that still exist

	walkErr := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			// Unreadable directory etc. — record, don't abort the sweep.
			sum.Failures = append(sum.Failures, storage.FailedFile{Path: path, Err: err.Error(), At: vx.now().Unix()})
			sum.Failed++
			return nil
		}
		if info.IsDir() {
			if path != root {
				// Prune noise INSIDE the root. The root itself is never
				// pruned (a dot-directory root like ~/.x-tmp or a hidden
				// vault folder must still be indexed — caught in real use).
				if skipDirs[info.Name()] || strings.HasPrefix(info.Name(), ".") {
					return filepath.SkipDir
				}
				return nil // normal dir: descend via Walk
			}
			return nil // root dir itself: never a document
		}
		if !indexExts[strings.ToLower(filepath.Ext(path))] {
			return nil
		}

		sum.Files++
		seen[path] = true

		action, err := vx.considerFile(path, info, root)
		switch action {
		case actionSkip:
			sum.Skipped++
		case actionIndex:
			if err != nil {
				sum.Failed++
				sum.Failures = append(sum.Failures, storage.FailedFile{Path: path, Err: err.Error(), At: vx.now().Unix()})
				return nil
			}
			sum.Updated++
		case actionAdd:
			if err != nil {
				sum.Failed++
				sum.Failures = append(sum.Failures, storage.FailedFile{Path: path, Err: err.Error(), At: vx.now().Unix()})
				return nil
			}
			sum.Added++
		}
		return nil
	})
	if walkErr != nil {
		return sum, fmt.Errorf("walk %s: %w", root, walkErr)
	}

	// Reconciliation for vanished files: anything cached under this root
	// that the walk did not see is gone from disk — remove it from the
	// index and the cache. (This is the studied repo's #1 missing feature.)
	prefix := root + string(os.PathSeparator)
	for path := range vx.cacheSnapshot() {
		if strings.HasPrefix(path, prefix) && !seen[path] {
			docID := docID(path)
			vx.ix.Remove(docID)
			vx.dropCache(path)
			if err := vx.store.DeleteDoc(docID); err != nil {
				sum.Failures = append(sum.Failures, storage.FailedFile{Path: path, Err: "cleanup: " + err.Error(), At: vx.now().Unix()})
			} else {
				sum.Removed++
			}
		}
	}

	// Save point: cache + coverage + postings checkpoint. Each write is its
	// own transaction here (per-root sweep, bulk style); the per-file change
	// path in UpdateFile is where strict single-transaction discipline
	// applies (M2, fsnotify-driven single-file events).
	if err := vx.store.PutCache(vx.cacheSnapshot()); err != nil {
		return sum, fmt.Errorf("save cache: %w", err)
	}
	if err := vx.store.SaveCheckpoint(vx.ix); err != nil {
		return sum, fmt.Errorf("save checkpoint: %w", err)
	}
	cov, _ := vx.store.GetCoverage()
	cov.Files = sum.Files
	cov.Indexed = sum.Skipped + sum.Updated + sum.Added
	cov.Failed = len(sum.Failures)
	cov.Failures = sum.Failures
	cov.LastReconcile = vx.now().Unix()
	if err := vx.store.PutCoverage(cov); err != nil {
		return sum, fmt.Errorf("save coverage: %w", err)
	}

	sum.ElapsedMillis = time.Since(start).Milliseconds()
	return sum, nil
}

type fileAction int

const (
	actionSkip fileAction = iota
	actionAdd
	actionIndex
)

// isBinary checks if content contains a null byte (standard git heuristic to avoid indexing ELF/compiled binaries).
func isBinary(content []byte) bool {
	probe := content
	if len(probe) > 8000 {
		probe = probe[:8000]
	}
	return bytes.IndexByte(probe, 0) >= 0
}

// considerFile decides what to do with one file and, when needed, does it.
// Fast path: mtime+size pre-filter; only then hash. A hash equal to the
// cached one means mtime churn without content change → skip (touch-proof).
func (vx *Indexer) considerFile(path string, info os.FileInfo, root string) (fileAction, error) {
	mtime := info.ModTime().Unix()
	size := info.Size()

	vx.mu.Lock()
	cached, has := vx.cache[path]
	vx.mu.Unlock()

	if has && cached.MTime == mtime && cached.Size == size {
		return actionSkip, nil
	}

	content, err := os.ReadFile(path)
	if err != nil {
		return actionAdd, fmt.Errorf("read: %w", err)
	}
	if isBinary(content) {
		return actionSkip, nil
	}
	hash := fmt.Sprintf("%x", sha256.Sum256(content))

	if has && cached.Hash == hash {
		// Content unchanged; refresh the pre-filter record only.
		vx.setCache(path, storage.FileMeta{Hash: hash, MTime: mtime, Size: size, Root: root})
		return actionSkip, nil
	}

	if _, err := vx.indexOne(path, content, info, root); err != nil {
		return actionAdd, err
	}
	vx.setCache(path, storage.FileMeta{Hash: hash, MTime: mtime, Size: size, Root: root})
	if has {
		return actionIndex, nil
	}
	return actionAdd, nil
}

// buildAndUpsert tokenizes title, body, and the root-relative folder path,
// parses Obsidian frontmatter when present, and updates the in-memory index.
// Vault frontmatter overrides the display title and its tags join the title
// field with the same boost — a note declaring `title:`/`tags:` says more
// than its filename.
func (vx *Indexer) buildAndUpsert(path string, content []byte, info os.FileInfo, root string) *index.Doc {
	docID := docID(path)
	body := vx.tok.Tokenize(string(content))
	displayTitle := index.TitleOf(path)
	title := vx.tok.Tokenize(displayTitle)

	doc := &index.Doc{
		ID:      docID,
		Path:    path,
		Title:   displayTitle,
		ModTime: info.ModTime().Unix(),
		Size:    info.Size(),
	}
	if fm, ok := obsidian.Parse(string(content)); ok {
		if fm.Title != "" {
			doc.Title = fm.Title
			title = vx.tok.Tokenize(fm.Title)
		}
		doc.Tags = fm.Tags
		for _, tag := range fm.Tags {
			title = append(title, vx.tok.Tokenize(tag)...)
		}
	}
	vx.ix.Upsert(doc, body, title, vx.pathTokens(path, root))
	return doc
}

// indexOne updates the in-memory index and persists doc metadata + content
// for bulk reconcile sweeps (which write cache + checkpoint at the end).
func (vx *Indexer) indexOne(path string, content []byte, info os.FileInfo, root string) (*index.Doc, error) {
	doc := vx.buildAndUpsert(path, content, info, root)
	if err := vx.store.PutDoc(doc); err != nil {
		return nil, fmt.Errorf("persist doc: %w", err)
	}
	if err := vx.store.PutContent(doc.ID, content); err != nil {
		return nil, fmt.Errorf("persist content: %w", err)
	}
	return doc, nil
}

// UpdateFile re-indexes a single file (M2: fsnotify event path). Strict
// single-transaction discipline: doc, content, cache AND checkpoint are
// persisted in ONE BoltDB Update, per the storage-layer contract. Content
// identical to the cache (touch/chmod bursts) costs zero writes.
func (vx *Indexer) UpdateFile(path string) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	if isBinary(content) {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat %s: %w", path, err)
	}
	hash := fmt.Sprintf("%x", sha256.Sum256(content))

	// The root this file belonged to, from the previous sweep.
	vx.mu.Lock()
	cached, hadCached := vx.cache[path]
	vx.mu.Unlock()

	// No-op guard: a pure chmod/touch (or editor burst re-fire) with
	// unchanged size must not spend a database transaction.
	if hadCached && cached.Hash == hash && cached.MTime == info.ModTime().Unix() && cached.Size == info.Size() {
		return nil
	}

	root := cached.Root
	if root == "" {
		root = filepath.Dir(path)
	}

	doc := vx.buildAndUpsert(path, content, info, root)
	meta := storage.FileMeta{
		Hash:  hash,
		MTime: info.ModTime().Unix(),
		Size:  info.Size(),
		Root:  root,
	}
	// Stage the updated cache snapshot without mutating vx.cache until the
	// atomic BoltDB commit succeeds, so failed writes never drift state.
	snap := vx.cacheSnapshot()
	snap[path] = meta
	if err := vx.store.SaveFileAtomic(vx.ix, doc, content, snap); err != nil {
		return err
	}
	vx.setCache(path, meta)
	return nil
}

// pathTokens tokenizes the file's directory path relative to its root —
// every folder component becomes searchable terms ("interview-prep/…").
func (vx *Indexer) pathTokens(path, root string) []tokenizer.Token {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || rel == path {
		return nil
	}
	dir := filepath.ToSlash(filepath.Dir(rel))
	if dir == "." || dir == "/" {
		return nil
	}
	return vx.tok.Tokenize(dir)
}

// RemoveFile handles a file deleted or moved away (M2 watcher path).
func (vx *Indexer) RemoveFile(path string) error {
	docID := docID(path)
	vx.ix.Remove(docID)
	vx.dropCache(path)
	if err := vx.store.DeleteDoc(docID); err != nil {
		return err
	}
	return vx.store.SaveCheckpoint(vx.ix)
}

// SaveCoverage persists a (usually aggregated) coverage record.
func (vx *Indexer) SaveCoverage(c storage.Coverage) error {
	return vx.store.PutCoverage(c)
}

// --- cache helpers (mutex-guarded; the future watcher goroutine shares this) --

func (vx *Indexer) setCache(path string, meta storage.FileMeta) {
	vx.mu.Lock()
	vx.cache[path] = meta
	vx.mu.Unlock()
}

func (vx *Indexer) dropCache(path string) {
	vx.mu.Lock()
	delete(vx.cache, path)
	vx.mu.Unlock()
}

func (vx *Indexer) cacheSnapshot() map[string]storage.FileMeta {
	vx.mu.Lock()
	defer vx.mu.Unlock()
	out := make(map[string]storage.FileMeta, len(vx.cache))
	for k, v := range vx.cache {
		out[k] = v
	}
	return out
}

func docID(path string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(path)))
}
