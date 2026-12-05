package watcher

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"agy-stats/internal/store"
	"github.com/fsnotify/fsnotify"
)

// Watcher monitors ~/.gemini/antigravity for transcript appends and SQLite WAL updates.
type Watcher struct {
	dataDir string
	store   *store.Store
	fw      *fsnotify.Watcher

	mu      sync.Mutex
	watched map[string]struct{}
}

// New creates a filesystem watcher bound to dataDir and store.
func New(dataDir string, st *store.Store) (*Watcher, error) {
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	w := &Watcher{
		dataDir: dataDir,
		store:   st,
		fw:      fw,
		watched: make(map[string]struct{}),
	}
	w.attachExistingWatches()
	return w, nil
}

func (w *Watcher) addWatch(dir string) {
	if dir == "" {
		return
	}
	w.mu.Lock()
	_, ok := w.watched[dir]
	w.mu.Unlock()
	if ok {
		return
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return
	}
	if err := w.fw.Add(dir); err == nil {
		w.mu.Lock()
		w.watched[dir] = struct{}{}
		w.mu.Unlock()
	}
}

func (w *Watcher) attachExistingWatches() {
	w.addWatch(w.dataDir)
	brainDir := filepath.Join(w.dataDir, "brain")
	w.addWatch(brainDir)

	entries, err := os.ReadDir(brainDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		convDir := filepath.Join(brainDir, entry.Name())
		w.watchConversationTree(convDir)
	}
}

func (w *Watcher) watchConversationTree(convDir string) {
	w.addWatch(convDir)
	sysDir := filepath.Join(convDir, ".system_generated")
	w.addWatch(sysDir)
	logsDir := filepath.Join(sysDir, "logs")
	w.addWatch(logsDir)
}

// Run blocks until ctx is canceled, coalescing fsnotify events and running a 2s reconciliation ticker.
func (w *Watcher) Run(ctx context.Context) {
	defer w.fw.Close()

	reconcile := time.NewTicker(2 * time.Second)
	defer reconcile.Stop()

	var (
		debounceTimer *time.Timer
		debounceCh    <-chan time.Time
		needDB        bool
		pendingPaths  = make(map[string]struct{})
	)

	scheduleFlush := func() {
		if debounceTimer == nil {
			debounceTimer = time.NewTimer(250 * time.Millisecond)
			debounceCh = debounceTimer.C
		} else {
			debounceTimer.Reset(250 * time.Millisecond)
		}
	}

	flush := func() {
		if needDB {
			_, _ = w.store.ReloadDBIfModified()
			needDB = false
		}
		for p := range pendingPaths {
			delete(pendingPaths, p)
			convID := extractConvID(p)
			if convID != "" {
				_, _ = w.store.SyncTranscript(convID, p)
			}
		}
	}

	for {
		select {
		case <-ctx.Done():
			if debounceTimer != nil {
				debounceTimer.Stop()
			}
			return

		case ev, ok := <-w.fw.Events:
			if !ok {
				return
			}
			name := ev.Name
			base := filepath.Base(name)

			if ev.Has(fsnotify.Create) {
				if info, err := os.Stat(name); err == nil && info.IsDir() {
					w.addWatch(name)
					if filepath.Dir(name) == filepath.Join(w.dataDir, "brain") {
						w.watchConversationTree(name)
					} else if base == ".system_generated" {
						w.addWatch(filepath.Join(name, "logs"))
					}
				}
			}

			if base == "conversation_summaries.db" || base == "conversation_summaries.db-wal" {
				needDB = true
				scheduleFlush()
			} else if base == "transcript.jsonl" {
				pendingPaths[name] = struct{}{}
				scheduleFlush()
			}

		case <-debounceCh:
			debounceTimer = nil
			debounceCh = nil
			flush()

		case <-reconcile.C:
			w.attachExistingWatches()
			_, _ = w.store.ReloadDBIfModified()
			_, _ = w.store.SyncAllTranscripts()

		case _, ok := <-w.fw.Errors:
			if !ok {
				return
			}
		}
	}
}

func extractConvID(path string) string {
	// .../brain/<conv-id>/.system_generated/logs/transcript.jsonl
	if !strings.HasSuffix(path, string(filepath.Separator)+"transcript.jsonl") {
		return ""
	}
	logsDir := filepath.Dir(path)
	sysDir := filepath.Dir(logsDir)
	convDir := filepath.Dir(sysDir)
	id := filepath.Base(convDir)
	if id == "" || id == "." || id == "brain" {
		return ""
	}
	return id
}
