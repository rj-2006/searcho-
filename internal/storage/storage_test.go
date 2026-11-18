package storage

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"searcho/internal/index"
	"searcho/internal/tokenizer"
)

func TestOpenReadOnlyMissingDB(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist.db")
	_, err := OpenReadOnly(missing)
	if !errors.Is(err, ErrNothingIndexed) {
		t.Fatalf("expected ErrNothingIndexed, got %v", err)
	}
}

func TestSaveFileAtomicAndReload(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "searcho.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}

	ix := index.New()
	tok := tokenizer.New()
	doc := &index.Doc{
		ID:      "doc-1",
		Path:    "/vault/raft.md",
		Title:   "Raft Consensus",
		ModTime: 1_800_000_000,
		Size:    42,
		Tags:    []string{"systems"},
	}
	body := []byte("leader election and log replication")
	ix.Upsert(doc, tok.Tokenize(string(body)), tok.Tokenize(doc.Title), nil)

	cache := map[string]FileMeta{
		doc.Path: {Hash: "abc123", MTime: doc.ModTime, Size: doc.Size, Root: "/vault"},
	}
	if err := s.SaveFileAtomic(ix, doc, body, cache); err != nil {
		t.Fatalf("SaveFileAtomic: %v", err)
	}
	if err := s.PutCoverage(Coverage{Files: 1, Indexed: 1, LastReconcile: 1_800_000_000}); err != nil {
		t.Fatalf("PutCoverage: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	ro, err := OpenReadOnly(dbPath)
	if err != nil {
		t.Fatalf("OpenReadOnly: %v", err)
	}
	defer ro.Close()

	gotDoc, err := ro.GetDoc(doc.ID)
	if err != nil || gotDoc.Title != doc.Title {
		t.Fatalf("GetDoc = %+v, err=%v", gotDoc, err)
	}
	gotBody, err := ro.GetContent(doc.ID)
	if err != nil || string(gotBody) != string(body) {
		t.Fatalf("GetContent = %q, err=%v", gotBody, err)
	}
	gotCache, err := ro.GetCache()
	if err != nil || gotCache[doc.Path].Hash != "abc123" {
		t.Fatalf("GetCache = %+v, err=%v", gotCache, err)
	}
	gotCov, err := ro.GetCoverage()
	if err != nil || gotCov.Files != 1 || gotCov.Indexed != 1 {
		t.Fatalf("GetCoverage = %+v, err=%v", gotCov, err)
	}

	reloaded := index.New()
	if err := ro.LoadCheckpoint(reloaded); err != nil {
		t.Fatalf("LoadCheckpoint: %v", err)
	}
	if hits := reloaded.Search([]string{"election"}, false, 2, time.Unix(1_800_000_000, 0)); len(hits) != 1 {
		t.Fatalf("expected 1 hit from restored checkpoint, got %d", len(hits))
	}
}

func TestDeleteDocRemovesMetadataAndContent(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "searcho.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	doc := &index.Doc{ID: "d1", Path: "/v/a.md", Title: "A"}
	if err := s.PutDoc(doc); err != nil {
		t.Fatal(err)
	}
	if err := s.PutContent(doc.ID, []byte("hello")); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteDoc(doc.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetDoc(doc.ID); err == nil {
		t.Error("expected missing doc after DeleteDoc")
	}
	if _, err := s.GetContent(doc.ID); err == nil {
		t.Error("expected missing content after DeleteDoc")
	}
}
