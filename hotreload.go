package main

import (
	"context"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

const (
	hotReloadCheckInterval = 10 * time.Second
	hotReloadRestartDelay  = 500 * time.Millisecond
)

type fileWatchState struct {
	modTime time.Time
	size    int64
}

type HotReloadWatcher struct {
	app        *App
	mu         sync.Mutex
	fileStates map[string]fileWatchState
	stopChan   chan struct{}
	running    bool
}

func NewHotReloadWatcher(app *App) *HotReloadWatcher {
	return &HotReloadWatcher{
		app:        app,
		fileStates: make(map[string]fileWatchState),
		stopChan:   make(chan struct{}),
	}
}

func (w *HotReloadWatcher) Start(ctx context.Context) {
	w.mu.Lock()
	if w.running {
		w.mu.Unlock()
		return
	}
	w.running = true
	w.stopChan = make(chan struct{})
	w.mu.Unlock()

	// Initialize baseline file states for existing scripts
	w.refreshBaselines()

	go w.loop(ctx)
}

func (w *HotReloadWatcher) Stop() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.running {
		return
	}
	w.running = false
	close(w.stopChan)
}

func (w *HotReloadWatcher) RecordScriptState(script Script) {
	if !script.HotReload {
		w.RemoveScript(script.ID)
		return
	}

	targetFile := resolveScriptTargetFile(script)
	if targetFile == "" {
		return
	}

	info, err := os.Stat(targetFile)
	if err != nil || info.IsDir() {
		return
	}

	w.mu.Lock()
	w.fileStates[script.ID] = fileWatchState{
		modTime: info.ModTime(),
		size:    info.Size(),
	}
	w.mu.Unlock()
}

func (w *HotReloadWatcher) RemoveScript(id string) {
	w.mu.Lock()
	delete(w.fileStates, id)
	w.mu.Unlock()
}

func (w *HotReloadWatcher) refreshBaselines() {
	scripts, err := w.app.store.LoadConfig()
	if err != nil {
		return
	}

	for _, script := range scripts {
		w.RecordScriptState(script)
	}
}

func (w *HotReloadWatcher) loop(ctx context.Context) {
	ticker := time.NewTicker(hotReloadCheckInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-w.stopChan:
			return
		case <-ticker.C:
			w.check()
		}
	}
}

func (w *HotReloadWatcher) check() {
	scripts, err := w.app.store.LoadConfig()
	if err != nil || len(scripts) == 0 {
		return
	}

	runningMap, err := GetRunningMadoScriptIDs()
	if err != nil {
		return
	}

	for _, script := range scripts {
		if !script.HotReload {
			continue
		}

		targetFile := resolveScriptTargetFile(script)
		if targetFile == "" {
			continue
		}

		info, err := os.Stat(targetFile)
		if err != nil || info.IsDir() {
			continue
		}

		w.mu.Lock()
		prevState, hasPrev := w.fileStates[script.ID]
		currentState := fileWatchState{
			modTime: info.ModTime(),
			size:    info.Size(),
		}

		if !hasPrev {
			w.fileStates[script.ID] = currentState
			w.mu.Unlock()
			continue
		}

		changed := currentState.modTime != prevState.modTime || currentState.size != prevState.size
		if changed {
			w.fileStates[script.ID] = currentState
		}
		w.mu.Unlock()

		if changed && runningMap[script.ID] {
			log.Printf("hot-reload: file %q updated for %q (%s), restarting console...", targetFile, script.Name, script.ID)

			title := madoTerminalTitle(script.ID)

			if err := KillScriptProcesses(targetFile); err != nil {
				log.Printf("hot-reload: stopping old process for %s: %v", script.Name, err)
			}
			if err := waitMadoTabIdle(title, tabIdleTimeout); err != nil {
				log.Printf("hot-reload: waiting for %s console to settle: %v", script.Name, err)
			}
			if err := CloseMadoTerminalsByTitle(title); err != nil {
				log.Printf("hot-reload: closing terminal for %s: %v", script.Name, err)
			}

			time.Sleep(hotReloadRestartDelay)

			command := ScriptCommand(script.Path, script.Args)
			if err := RunInVisibleTerminal(command, title); err != nil {
				log.Printf("hot-reload: restarting terminal for %s: %v", script.Name, err)
			} else {
				log.Printf("hot-reload: successfully restarted %s", script.Name)
				if w.app.ctx != nil {
					wailsruntime.EventsEmit(w.app.ctx, "hot-reload-triggered", script.ID)
				}
			}
		}
	}
}

func resolveScriptTargetFile(script Script) string {
	path := strings.TrimSpace(script.Path)
	if path == "" {
		return ""
	}

	parts, err := splitShellWords(path)
	if err == nil && len(parts) > 0 {
		path = parts[0]
	}

	if strings.HasPrefix(path, "~/") || path == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			if path == "~" {
				path = home
			} else {
				path = filepath.Join(home, path[2:])
			}
		}
	}

	cleanPath := filepath.Clean(path)
	if _, err := os.Stat(cleanPath); err == nil {
		return cleanPath
	}

	if !filepath.IsAbs(cleanPath) {
		if looked, err := exec.LookPath(cleanPath); err == nil {
			return looked
		}
	}

	return cleanPath
}
