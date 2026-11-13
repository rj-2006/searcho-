// Watcher is M2: live filesystem indexing. fsnotify watches every directory
// under each root; events are debounced (editors fire create/chmod/write
// bursts), classified, and applied through the strict single-transaction
// single-file paths (UpdateFile/RemoveFile). Renames and moved directories
// self-heal by re-adding watches. Processed actions flow out on a small
// activity channel so frontends (TUI/CLI/HTTP) can flash what happened.
package vaultindex

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

// WatchEvent is one applied live change, summarized for humans.
type WatchEvent struct {
	Path   string
	Action string // "added", "updated", "removed", "failed"
	Detail string // error text for failures
}

// debounce window: editors (vim, vscode) often write file.tmp → chmod →
// rename → write within a few milliseconds; one write after silence wins.
const debounceWindow = 400 * time.Millisecond

// Watcher owns the fsnotify handle + debounce state.
type Watcher struct {
	vx      *Indexer
	w       *fsnotify.Watcher
	rootsMu sync.Mutex
	roots   []string

	mu      sync.Mutex
	pending map[string]*time.Timer
	action  map[string]sched // path → scheduled action + was-it-cached latch

	done chan struct{}

	// Activity is the frontend feed. Buffered; a slow frontend silently
	// loses flashes rather than back-pressuring indexing.
	Activity chan WatchEvent
}

type watchAction int

const (
	actUpdate watchAction = iota
	actRemove
)

// sched is a debounced-to-be-applied action. fresh latches whether the
// path was uncached at first sight — after apply, cache presence no
// longer distinguishes add from update.
type sched struct {
	act   watchAction
	fresh bool
}

// NewWatcher wraps an indexer. Call WatchRoot per root (also after the
// bulk sweep adds new roots), then Run in a goroutine.
func NewWatcher(vx *Indexer) (*Watcher, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	return &Watcher{
		vx:       vx,
		w:        w,
		pending:  make(map[string]*time.Timer),
		action:   make(map[string]sched),
		done:     make(chan struct{}),
		Activity: make(chan WatchEvent, 64),
	}, nil
}

// IsIndexable reports whether the file's extension is in the corpus
// allow-list (mirrors Reconcile's filter; exposed for the watcher and
// future importers).
func IsIndexable(path string) bool {
	return indexExts[strings.ToLower(filepath.Ext(path))]
}

// WatchRoot adds fsnotify watches for every directory under root
// (inclusive). idiom: watch directories, not files — create/remove of
// files inside watched dirs then delivers coherent events. Also records
// the root for rename self-healing.
func (wt *Watcher) WatchRoot(root string) error {
	wt.rootsMu.Lock()
	if !contains(wt.roots, root) {
		wt.roots = append(wt.roots, root)
	}
	wt.rootsMu.Unlock()
	return filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil // unreadable spots: sweep handles coverage; watcher just skips
		}
		if !info.IsDir() {
			return nil
		}
		if path != root && (skipDirs[info.Name()] || strings.HasPrefix(info.Name(), ".")) {
			return filepath.SkipDir
		}
		if err := wt.w.Add(path); err != nil {
			// Watch-limit exhaustion shouldn't kill live indexing; the
			// periodic reconcile path still catches missed files.
			return nil
		}
		return nil
	})
}

// Stop cancels timers and closes the watcher.
func (wt *Watcher) Stop() {
	close(wt.done)
	_ = wt.w.Close()
}

// schedule (debounce) an action for path. Every new event for the same
// path resets the single timer and refreshes the action; `fresh` latches
// whether the file was un-cached at first sight (add vs update signal).
func (wt *Watcher) fire(path string, act watchAction) {
	wt.vx.mu.Lock()
	_, wasCached := wt.vx.cache[path]
	wt.vx.mu.Unlock()

	wt.mu.Lock()
	defer wt.mu.Unlock()

	prev, had := wt.action[path]
	s := sched{act: act, fresh: !wasCached}
	if had {
		s.fresh = s.fresh && prev.fresh // sticky: first sight wins
	}
	wt.action[path] = s

	if t, ok := wt.pending[path]; ok {
		t.Reset(debounceWindow)
		return
	}
	wt.pending[path] = time.AfterFunc(debounceWindow, func() {
		wt.mu.Lock()
		delete(wt.pending, path)
		a, ok := wt.action[path]
		delete(wt.action, path)
		wt.mu.Unlock()
		if !ok {
			return
		}
		wt.apply(path, a)
	})
}

// apply runs the debounced action; goroutine-safe with sweep/indexer locks
// (store serializes writes, index/cache have their own mutexes).
func (wt *Watcher) apply(path string, a sched) {
	select {
	case <-wt.done:
		return
	default:
	}

	ev := WatchEvent{Path: path}
	switch a.act {
	case actRemove:
		if err := wt.vx.RemoveFile(path); err != nil {
			ev.Action, ev.Detail = "failed", err.Error()
		} else {
			ev.Action = "removed"
		}
	case actUpdate:
		if !IsIndexable(path) {
			return // node_modules-style noise repelled at the gate
		}
		info, err := os.Stat(path)
		if err != nil {
			return // vanished mid-debounce; a remove event should follow
		}
		if info.IsDir() {
			return
		}
		if err := wt.vx.UpdateFile(path); err != nil {
			ev.Action, ev.Detail = "failed", err.Error()
		} else if a.fresh {
			ev.Action = "added"
		} else {
			ev.Action = "updated"
		}
	}
	wt.flash(ev)
}

func (wt *Watcher) flash(ev WatchEvent) {
	select {
	case wt.Activity <- ev:
	default: // slow frontend: drop the flash, indexing still happened
	}
}

// Run consumes fsnotify events until Stop. Routing:
//
//	Create file → debounced update (add)
//	Create dir  → watch it, index any files that pre-existed the watch
//	Write/Chmod → debounced update (content hash still guards no-ops)
//	Remove file → immediate remove (nothing to debounce)
//	Remove dir  → unwatch, remove its subtree from the index, re-heal root
//	Rename      → old: remove+heal; the new side arrives as Create events
func (wt *Watcher) Run() {
	for {
		select {
		case <-wt.done:
			return

		case ev, ok := <-wt.w.Events:
			if !ok {
				return
			}
			wt.handle(ev)

		case <-wt.w.Errors:
			// watch-limit errors etc. Recovery: periodic reconcile (M2
			// safety net) still runs at startup and per index/serve.
			continue
		}
	}
}

func (wt *Watcher) handle(ev fsnotify.Event) {
	path := ev.Name

	info, statErr := os.Stat(path)

	switch {
	case ev.Op&fsnotify.Create != 0:
		if statErr == nil && info.IsDir() {
			_ = wt.w.Add(path)
			// Case race: files that appeared before this dir watch
			// attached (common: copy a whole folder in) — sweep just the
			// new subtree through the normal fast-change-detection path.
			wt.walkIndexSubtree(path)
			wt.flash(WatchEvent{Path: path, Action: "watched"})
			return
		}
		wt.fire(path, actUpdate)

	case ev.Op&fsnotify.Write != 0, ev.Op&fsnotify.Chmod != 0:
		// vim/obsidian bursts: write.tmp→chmod→rename. Chmod on an
		// already-pending path just re-arms the debounce.
		wt.fire(path, actUpdate)
		return

	case ev.Op&fsnotify.Remove != 0:
		if statErr == nil && info.IsDir() {
			_ = wt.w.Remove(path)
			wt.removeSubtree(path)
			wt.healRoot(path)
			return
		}
		if wt.hasCachedSubtree(path) {
			_ = wt.w.Remove(path)
			wt.removeSubtree(path)
			wt.healRoot(path)
			return
		}
		// File removals are true deletions on Linux; on macOS atomic saves
		// they can precede a Create at the same path (debounce merges).
		wt.fire(path, actRemove)
		return

	case ev.Op&fsnotify.Rename != 0:
		if (statErr == nil && info.IsDir()) || wt.hasCachedSubtree(path) {
			_ = wt.w.Remove(path)
			wt.removeSubtree(path)
		} else {
			// Only prune the index for known files — rename INTO the tree
			// (tmp-swap saves) will deliver a Create for the real path.
			wt.fire(path, actRemove)
		}
		wt.healRoot(path)
		return
	}
}

// walkIndexSubtree indexes existing files under a freshly created/moved
// directory (race-proofing folder copies arriving mid-watch).
func (wt *Watcher) walkIndexSubtree(dir string) {
	_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			if info != nil && info.IsDir() && path != dir {
				_ = wt.w.Add(path)
			}
			return nil
		}
		if IsIndexable(path) {
			wt.fire(path, actUpdate)
		}
		return nil
	})
}

// hasCachedSubtree reports whether any cached file lives inside dir. Used
// on Remove/Rename events where os.Stat(dir) already fails because the
// directory is gone from disk.
func (wt *Watcher) hasCachedSubtree(dir string) bool {
	prefix := dir + string(os.PathSeparator)
	wt.vx.mu.Lock()
	defer wt.vx.mu.Unlock()
	for path := range wt.vx.cache {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

// removeSubtree prunes everything cached under dir from the index. The
// walker path handles doc/cache cleanup through RemoveFile only for
// direct files; the prefix walk below sweeps nested levels too.
func (wt *Watcher) removeSubtree(dir string) {
	prefix := dir + string(os.PathSeparator)
	for path := range wt.vx.cacheSnapshot() {
		if path == dir || strings.HasPrefix(path, prefix) {
			_ = wt.vx.RemoveFile(path)
		}
	}
}

// healRoot re-adds missing watches for the root that owns path. Renames
// and incoming dirs leave the inotify set stale; a cheap re-walk heals.
func (wt *Watcher) healRoot(path string) {
	sep := string(os.PathSeparator)
	for _, root := range wt.watchedRoots() {
		if path == root || strings.HasPrefix(path, root+sep) {
			_ = wt.WatchRoot(root)
			return
		}
	}
}

// roots returns the watched root list (rename healing scans it).
func (wt *Watcher) watchedRoots() []string {
	wt.rootsMu.Lock()
	defer wt.rootsMu.Unlock()
	return append([]string(nil), wt.roots...)
}

func contains(list []string, s string) bool {
	for _, e := range list {
		if e == s {
			return true
		}
	}
	return false
}
