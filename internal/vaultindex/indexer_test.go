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
