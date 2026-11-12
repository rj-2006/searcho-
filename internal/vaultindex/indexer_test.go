package vaultindex

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"searcho/internal/index"
	"searcho/internal/storage"
)

// Regression: a root that is itself a hidden directory must still index —
// the walk originally pruned ANY dot-directory including the root, so a
// vault at ~/.x or a dotfolder silently indexed zero files. Hidden/dot
// CHILDREN (like .git, .obsidian) stay pruned; normal children index.
func TestHiddenRootIsIndexed(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, ".secrets-vault")
	normalChild := filepath.Join(root, "subdir")
	hiddenChild := filepath.Join(root, ".obsidian")
	if err := os.MkdirAll(normalChild, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(hiddenChild, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "note.md"), []byte("sentinel-term alpha"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(normalChild, "inner.md"), []byte("inner content"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hiddenChild, "config.json"), []byte("{}"), 0644); err != nil {
		t.Fatal(err)
	}

	store, err := storage.Open(filepath.Join(tmp, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ix := index.New()
	vx, err := New(store, ix)
	if err != nil {
		t.Fatal(err)
	}
	vx.now = func() time.Time { return time.Unix(1_800_000_000, 0) }

	sum, err := vx.Reconcile(root)
	if err != nil {
		t.Fatal(err)
	}
	// note.md + subdir/inner.md indexed; .obsidian/config.json pruned.
	if sum.Files != 2 || sum.Added != 2 || sum.Failed != 0 {
		t.Fatalf("unexpected summary: %+v", sum)
	}
	if st := ix.Stats(); st.Docs != 2 {
		t.Errorf("want 2 docs, got %d", st.Docs)
	}
}

// Reconciliation: a deleted file must vanish from the index on next sweep.
func TestVanishedFileIsReconciled(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, "vault")
	if err := os.MkdirAll(root, 0755); err != nil {
		t.Fatal(err)
	}
	live := filepath.Join(root, "live.md")
	gone := filepath.Join(root, "gone.md")
	for _, p := range []string{live, gone} {
		if err := os.WriteFile(p, []byte("content "+filepath.Base(p)), 0644); err != nil {
			t.Fatal(err)
		}
	}

	store, err := storage.Open(filepath.Join(tmp, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ix := index.New()
	vx, err := New(store, ix)
	if err != nil {
		t.Fatal(err)
	}
	vx.now = func() time.Time { return time.Unix(1_800_000_000, 0) }

	if _, err := vx.Reconcile(root); err != nil {
		t.Fatal(err)
	}
	if st := ix.Stats(); st.Docs != 2 {
		t.Fatalf("want 2 docs, got %d", st.Docs)
	}

	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	sum, err := vx.Reconcile(root)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Removed != 1 {
		t.Fatalf("want 1 removed, got %+v", sum)
	}
	if st := ix.Stats(); st.Docs != 1 {
		t.Errorf("want 1 doc after cleanup, got %d", st.Docs)
	}
}

// Regression: UpdateFile must not index file extensions as title terms and
// must persist doc, content, cache, and checkpoint atomically so a fresh
// reader sees the updated state immediately.
func TestUpdateFileAtomicAndNoExtensionInTitle(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, "vault")
	if err := os.MkdirAll(root, 0755); err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(root, "alpha-note.md")
	if err := os.WriteFile(note, []byte("initial body"), 0644); err != nil {
		t.Fatal(err)
	}

	dbPath := filepath.Join(tmp, "atomic.db")
	store, err := storage.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	ix := index.New()
	vx, err := New(store, ix)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vx.Reconcile(root); err != nil {
		t.Fatal(err)
	}
	if hits := ix.Search([]string{"md"}, false, 2, time.Now()); len(hits) != 0 {
		t.Fatalf("expected extension 'md' not to be indexed in title, got %d hits", len(hits))
	}

	if err := os.WriteFile(note, []byte("updated atomic payload"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := vx.UpdateFile(note); err != nil {
		t.Fatalf("UpdateFile: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen read-only and verify content, cache, and checkpoint all agree.
	ro, err := storage.OpenReadOnly(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	reloaded := index.New()
	if err := ro.LoadCheckpoint(reloaded); err != nil {
		t.Fatal(err)
	}
	if hits := reloaded.Search([]string{"payload"}, false, 2, time.Now()); len(hits) != 1 {
		t.Fatalf("expected 1 hit for 'payload' after atomic save, got %d", len(hits))
	}
	body, err := ro.GetContent(docID(note))
	if err != nil || string(body) != "updated atomic payload" {
		t.Fatalf("GetContent = %q, err=%v", body, err)
	}
	cache, err := ro.GetCache()
	if err != nil || cache[note].Size != int64(len("updated atomic payload")) {
		t.Fatalf("GetCache = %+v, err=%v", cache, err)
	}
}
