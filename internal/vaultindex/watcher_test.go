package vaultindex

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"searcho/internal/index"
	"searcho/internal/storage"
)

// Integration (real fsnotify): edit a note → debounced UpdateFile applies
// and an activity flash lands on the channel. Generous timing: CI/local
// fsnotify latency varies.
func TestWatcherIndexesSaves(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, "vault")
	if err := os.MkdirAll(root, 0755); err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(root, "quantum.md")
	if err := os.WriteFile(note, []byte("first version"), 0644); err != nil {
		t.Fatal(err)
	}

	store, err := storage.Open(filepath.Join(tmp, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ix := index.New()
	vx, err := New(store, ix)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vx.Reconcile(root); err != nil {
		t.Fatal(err)
	}

	wt, err := NewWatcher(vx)
	if err != nil {
		t.Fatal(err)
	}
	defer wt.Stop()
	if err := wt.WatchRoot(root); err != nil {
		t.Fatal(err)
	}
	go wt.Run()

	if err := os.WriteFile(note, []byte("edited version unique-live-term"), 0644); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		select {
		case ev := <-wt.Activity:
			if ev.Action == "updated" || ev.Action == "added" {
				// flushed: content must be in the index
				hits := ix.Search([]string{"unique"}, false, 2, time.Now())
				if len(hits) == 0 {
					t.Fatal("watcher flash arrived but the edit is not searchable")
				}
				return
			}
			continue // stray "watched" flashes are fine
		case <-time.After(time.Until(deadline)):
			t.Fatal("watcher never reported the save within 5s")
		}
	}
}

// Watcher ignores files whose extension is outside the corpus allow-list.
func TestWatcherFiltersExtensions(t *testing.T) {
	if !IsIndexable("/v/notes/a.md") || !IsIndexable("/v/Makefile") {
		t.Error("md files and extension-less files must be indexable")
	}
	if IsIndexable("/v/node_modules/binary.o") || IsIndexable("/v/unknown.xyz") {
		t.Error("non-corpus extensions must be filtered")
	}
}
