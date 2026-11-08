// Package storage wraps BoltDB with Searcho's record-oriented schema.
//
// Schema (the design the studied repository got wrong — see PROJECT_STUDY
// 05/10 for the trade-offs):
//
//	docs     docID → gob(index.Doc)         lightweight metadata (loaded eagerly)
//	content  docID → raw file bytes          NOT loaded eagerly; lazy per-hit
//	meta     "cache"    → gob(fileCache)     sha256 change-detection cache
//	         "coverage" → gob(coverage)      the trust signal: seen/indexed/failed
//	ckpt     "main"     → gob(index checkpoint) postings warm-start
//
// All doc-related writes for one save SHOULD happen in a single Update —
// bbolt transactions are atomic per-call, and the studied repo's bug was
// persisting index and metadata in two separate transactions.
package storage

import (
	"encoding/gob"
	"fmt"
	"io"
	"time"

	bolt "go.etcd.io/bbolt"

	"searcho/internal/index"
)

var (
	bucketDocs    = []byte("docs")
	bucketContent = []byte("content")
	bucketMeta    = []byte("meta")
	bucketCkpt    = []byte("ckpt")
	keyMain       = []byte("main")
	keyCache      = []byte("cache")
	keyCoverage   = []byte("coverage")
)

// FileMeta is the change-detection record for one indexed file:
// content hash plus the cheap mtime/size prefilter.
type FileMeta struct {
	Hash  string // sha256 hex of file content — the source of truth
	MTime int64  // seconds; cheap pre-filter before hashing
	Size  int64
	Root  string // the registered root this file belongs to (for rel-path tokens) — fields added on disk survive gob round-trips on re-save
}

// FailedFile records a file that could not be indexed, surfacing silent
// failures instead of losing them (the trust requirement of a personal tool).
type FailedFile struct {
	Path string
	Err  string
	At   int64
}

// Coverage is the visible "did it index everything" signal.
type Coverage struct {
	Files         int // matching files seen in the last reconcile
	Indexed       int // successfully indexed/refreshed (incl. skips = healthy)
	Failed        int
	Failures      []FailedFile
	LastReconcile int64 // unix seconds
	Roots         []string
}

// Store owns the BoltDB handle.
type Store struct {
	db   *bolt.DB
	path string
}

// Open opens (creating if needed) the database file and its buckets.
func Open(path string) (*Store, error) {
	db, err := bolt.Open(path, 0600, &bolt.Options{Timeout: 1 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("open db %s: %w", path, err)
	}
	err = db.Update(func(tx *bolt.Tx) error {
		for _, b := range [][]byte{bucketDocs, bucketContent, bucketMeta, bucketCkpt} {
			if _, err := tx.CreateBucketIfNotExists(b); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("create buckets: %w", err)
	}
	return &Store{db: db, path: path}, nil
}

// Close releases the database; concurrent second processes fail loudly
// (1s timeout above) rather than corrupting state.
func (s *Store) Close() error {
	if s.db == nil {
		return nil
	}
	return s.db.Close()
}

// --- docs ------------------------------------------------------------------

func (s *Store) PutDoc(d *index.Doc) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		return putGob(tx.Bucket(bucketDocs), []byte(d.ID), d)
	})
}

func (s *Store) GetDoc(id string) (*index.Doc, error) {
	var d *index.Doc
	err := s.db.View(func(tx *bolt.Tx) error {
		return getGob(tx.Bucket(bucketDocs), []byte(id), &d)
	})
	return d, err
}

// DeleteDoc removes a document's metadata AND content atomically.
func (s *Store) DeleteDoc(id string) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		if err := tx.Bucket(bucketDocs).Delete([]byte(id)); err != nil {
			return err
		}
		return tx.Bucket(bucketContent).Delete([]byte(id))
	})
}

// --- content (lazy) ---------------------------------------------------------

func (s *Store) PutContent(id string, content []byte) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketContent).Put([]byte(id), content)
	})
}

func (s *Store) GetContent(id string) ([]byte, error) {
	var out []byte
	err := s.db.View(func(tx *bolt.Tx) error {
		raw := tx.Bucket(bucketContent).Get([]byte(id))
		if raw == nil {
			return fmt.Errorf("content missing for doc %s", short(id))
		}
		out = make([]byte, len(raw))
		copy(out, raw)
		return nil
	})
	return out, err
}

// --- change-detection cache --------------------------------------------------

func (s *Store) PutCache(cache map[string]FileMeta) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		return putGob(tx.Bucket(bucketMeta), keyCache, cache)
	})
}

func (s *Store) GetCache() (map[string]FileMeta, error) {
	cache := make(map[string]FileMeta)
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucketMeta)
		if b.Get(keyCache) == nil {
			return nil // fresh database — empty cache is fine
		}
		return getGob(b, keyCache, &cache)
	})
	return cache, err
}

// --- coverage (trust signal) -------------------------------------------------

func (s *Store) PutCoverage(c Coverage) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		return putGob(tx.Bucket(bucketMeta), keyCoverage, c)
	})
}

func (s *Store) GetCoverage() (Coverage, error) {
	c := Coverage{}
	err := s.db.View(func(tx *bolt.Tx) error {
		if tx.Bucket(bucketMeta).Get(keyCoverage) == nil {
			return nil
		}
		return getGob(tx.Bucket(bucketMeta), keyCoverage, &c)
	})
	return c, err
}

// --- postings checkpoint (single save point for the whole in-RAM index) -------

// SaveFileAtomic persists one file's doc + content + the full change-detection
// cache + a postings checkpoint in ONE bbolt transaction. This is the strict
// atomicity the studied repo lacked (it wrote index and cache as two
// separate transactions — a crash between them left them drifting).
func (s *Store) SaveFileAtomic(idx *index.Index, doc *index.Doc, content []byte, cache map[string]FileMeta) error {
	ckpt, err := idx.Serialize()
	if err != nil {
		return fmt.Errorf("serialize index: %w", err)
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		if err := putGob(tx.Bucket(bucketDocs), []byte(doc.ID), doc); err != nil {
			return err
		}
		if err := tx.Bucket(bucketContent).Put([]byte(doc.ID), content); err != nil {
			return err
		}
		if err := putGob(tx.Bucket(bucketMeta), keyCache, cache); err != nil {
			return err
		}
		return tx.Bucket(bucketCkpt).Put(keyMain, ckpt)
	})
}

func (s *Store) SaveCheckpoint(idx *index.Index) error {
	data, err := idx.Serialize()
	if err != nil {
		return fmt.Errorf("serialize index: %w", err)
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketCkpt).Put(keyMain, data)
	})
}

func (s *Store) LoadCheckpoint(idx *index.Index) error {
	return s.db.View(func(tx *bolt.Tx) error {
		data := tx.Bucket(bucketCkpt).Get(keyMain)
		if data == nil {
			return nil // fresh database
		}
		if err := idx.Deserialize(data); err != nil {
			return fmt.Errorf("decode checkpoint: %w", err)
		}
		return nil
	})
}

// --- helpers -----------------------------------------------------------------

func putGob(b *bolt.Bucket, key []byte, v any) error {
	var buf []byte
	if err := gob.NewEncoder(&byteWriter{&buf}).Encode(v); err != nil {
		return err
	}
	return b.Put(key, buf)
}

func getGob(b *bolt.Bucket, key []byte, dst any) error {
	raw := b.Get(key)
	if raw == nil {
		return fmt.Errorf("key %q not found", key)
	}
	return gob.NewDecoder(&byteReader{data: raw}).Decode(dst)
}

type byteWriter struct{ buf *[]byte }

func (w *byteWriter) Write(p []byte) (int, error) {
	*w.buf = append(*w.buf, p...)
	return len(p), nil
}

type byteReader struct {
	data []byte
	pos  int
}

func (r *byteReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, io.EOF
	}
	n := copy(p, r.data[r.pos:])
	r.pos += n
	return n, nil
}

func short(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}
