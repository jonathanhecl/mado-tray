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
	recoveryInterval       = 10 * time.Second
	recoveryConfirmDelay   = 3 * time.Second
	fileStabilityInterval  = 250 * time.Millisecond
	fileStabilityTimeout   = 5 * time.Second
)

type fileWatchState struct {
	modTime time.Time
	size    int64
}

type HotReloadWatcher struct {
	app        *App
	mu         sync.Mutex
	fileStates map[string]fileWatchState
	wasRunning map[string]bool
	stopChan   chan struct{}
	running    bool
	recoverMu  sync.Mutex
	recovering map[string]chan struct{}
}

func NewHotReloadWatcher(app *App) *HotReloadWatcher {
	return &HotReloadWatcher{
		app:        app,
		fileStates: make(map[string]fileWatchState),
		wasRunning: make(map[string]bool),
		stopChan:   make(chan struct{}),
		recovering: make(map[string]chan struct{}),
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

func (w *HotReloadWatcher) MarkScriptRunning(id string) {
	w.mu.Lock()
	w.wasRunning[id] = true
	w.mu.Unlock()
}

func (w *HotReloadWatcher) RemoveScript(id string) {
	w.mu.Lock()
	delete(w.fileStates, id)
	delete(w.wasRunning, id)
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

// isTargetProcessRunning reports whether any OS process is currently running
// targetFile (script, binary, or interpreter invocation). It is the fallback
// signal when Terminal.app tab detection fails (Automation permission denied,
// Terminal not responding, custom title lost).
func isTargetProcessRunning(targetFile string) bool {
	return len(scriptProcessIDs(strings.TrimSpace(targetFile))) > 0
}

// resolveRunningState combines Terminal tab state with OS process state.
// tabBusy/tabExists come from GetMadoTerminalTabs; procRunning from pgrep.
func resolveRunningState(tabBusy, tabExists, procRunning bool) (isRunning, hasTab bool) {
	isRunning = tabBusy || procRunning
	hasTab = tabExists || procRunning
	return isRunning, hasTab
}

func shouldTriggerHotReload(changed, isRunning, prevRunning, hasTab bool) bool {
	return changed && (isRunning || (prevRunning && hasTab))
}

func waitForFileStable(file string, interval, timeout time.Duration) bool {
	if interval <= 0 {
		interval = fileStabilityInterval
	}
	deadline := time.Now().Add(timeout)
	var prevSize int64
	var prevMod time.Time
	hasPrev := false

	for {
		info, err := os.Stat(file)
		if err == nil && !info.IsDir() && info.Size() > 0 {
			if hasPrev && info.Size() == prevSize && info.ModTime().Equal(prevMod) {
				return true
			}
			prevSize = info.Size()
			prevMod = info.ModTime()
			hasPrev = true
		} else {
			hasPrev = false
		}

		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(interval)
	}
}

func (w *HotReloadWatcher) check() {
	scripts, err := w.app.store.LoadConfig()
	if err != nil || len(scripts) == 0 {
		if err != nil {
			log.Printf("hot-reload: could not load config: %v", err)
		}
		return
	}

	tabs, err := GetMadoTerminalTabs()
	if err != nil {
		log.Printf("hot-reload: could not query Terminal tabs (check macOS Automation permission for Terminal): %v — falling back to process detection", err)
		tabs = make(map[string]bool)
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

		tabBusy, tabExists := tabs[script.ID]
		procRunning := isTargetProcessRunning(targetFile)
		isRunning, hasTab := resolveRunningState(tabBusy, tabExists, procRunning)

		w.mu.Lock()
		prevState, hasPrev := w.fileStates[script.ID]
		prevRunning := w.wasRunning[script.ID]
		currentState := fileWatchState{
			modTime: info.ModTime(),
			size:    info.Size(),
		}

		if !hasPrev {
			w.fileStates[script.ID] = currentState
			w.wasRunning[script.ID] = isRunning
			w.mu.Unlock()
			continue
		}

		changed := currentState.modTime != prevState.modTime || currentState.size != prevState.size
		trigger := shouldTriggerHotReload(changed, isRunning, prevRunning, hasTab)
		w.wasRunning[script.ID] = isRunning
		if changed && !trigger {
			w.fileStates[script.ID] = currentState
		}
		w.mu.Unlock()

		if trigger {
			log.Printf("hot-reload: file %q updated for %q (%s), restarting console...", targetFile, script.Name, script.ID)

			title := madoTerminalTitle(script.ID)
			w.stopRecovery(script.ID)

			waitForFileStable(targetFile, fileStabilityInterval, fileStabilityTimeout)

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

			if err := makeExecutableTrusted(targetFile); err != nil {
				log.Printf("hot-reload: preparing executable for %s: %v", script.Name, err)
			}
			w.RecordScriptState(script)

			command := ScriptCommand(script.Path, script.Args)
			if err := RunInVisibleTerminal(command, title); err != nil {
				log.Printf("hot-reload: restarting terminal for %s: %v", script.Name, err)
				w.startRecovery(script)
				continue
			}

			w.MarkScriptRunning(script.ID)
			log.Printf("hot-reload: successfully restarted %s", script.Name)
			if w.app.ctx != nil {
				wailsruntime.EventsEmit(w.app.ctx, "hot-reload-triggered", script.ID)
			}
			go w.confirmRestart(script)
		}
	}
}

// confirmRestart waits briefly after a successful restart and, if the process
// did not stay green (e.g. the new binary was killed by macOS), kicks off the
// recovery loop.
func (w *HotReloadWatcher) confirmRestart(script Script) {
	time.Sleep(recoveryConfirmDelay)
	select {
	case <-w.stopChan:
		return
	default:
	}

	if !w.isScriptRunning(script.ID) {
		log.Printf("hot-reload: %s did not stay running after restart, starting recovery", script.Name)
		w.startRecovery(script)
	}
}

// startRecovery launches a background loop that keeps trying to bring a script
// back to green after a failed hot-reload restart.
func (w *HotReloadWatcher) startRecovery(script Script) {
	w.recoverMu.Lock()
	if _, exists := w.recovering[script.ID]; exists {
		w.recoverMu.Unlock()
		return
	}
	stop := make(chan struct{})
	w.recovering[script.ID] = stop
	w.recoverMu.Unlock()

	go w.recoverLoop(script, stop)
}

func (w *HotReloadWatcher) stopRecovery(id string) {
	w.recoverMu.Lock()
	if stop, exists := w.recovering[id]; exists {
		delete(w.recovering, id)
		close(stop)
	}
	w.recoverMu.Unlock()
}

// recoverLoop retries the launch of a script every recoveryInterval, applying
// palliative measures (executable bit, quarantine removal, ad-hoc signature)
// until the script is running again or recovery is no longer needed.
func (w *HotReloadWatcher) recoverLoop(script Script, stop chan struct{}) {
	defer func() {
		w.recoverMu.Lock()
		delete(w.recovering, script.ID)
		w.recoverMu.Unlock()
	}()

	targetFile := resolveScriptTargetFile(script)
	if targetFile == "" {
		return
	}
	title := madoTerminalTitle(script.ID)
	command := ScriptCommand(script.Path, script.Args)

	ticker := time.NewTicker(recoveryInterval)
	defer ticker.Stop()

	log.Printf("hot-reload: recovery started for %s (%s)", script.Name, script.ID)

	for {
		if !w.recoveryShouldContinue(script) {
			log.Printf("hot-reload: recovery stopped for %s", script.Name)
			return
		}

		_ = KillScriptProcesses(targetFile)
		_ = waitMadoTabIdle(title, tabIdleTimeout)
		_ = CloseMadoTerminalsByTitle(title)

		if err := makeExecutableTrusted(targetFile); err != nil {
			log.Printf("hot-reload: recovery palliative measures for %s: %v", script.Name, err)
		}
		w.RecordScriptState(script)

		if err := RunInVisibleTerminal(command, title); err != nil {
			log.Printf("hot-reload: recovery run attempt for %s: %v", script.Name, err)
		} else {
			log.Printf("hot-reload: recovery launched %s, confirming it stays up", script.Name)
		}

		time.Sleep(recoveryConfirmDelay)

		if w.isScriptRunning(script.ID) {
			w.MarkScriptRunning(script.ID)
			log.Printf("hot-reload: recovery succeeded, %s is green again", script.Name)
			if w.app.ctx != nil {
				wailsruntime.EventsEmit(w.app.ctx, "hot-reload-triggered", script.ID)
			}
			return
		}

		select {
		case <-stop:
			return
		case <-w.stopChan:
			return
		case <-ticker.C:
		}
	}
}

// recoveryShouldContinue reports whether recovery should keep going for a script
// (hot reload still enabled and the script still exists).
func (w *HotReloadWatcher) recoveryShouldContinue(script Script) bool {
	scripts, err := w.app.store.LoadConfig()
	if err != nil {
		return false
	}
	for _, candidate := range scripts {
		if candidate.ID == script.ID {
			return candidate.HotReload
		}
	}
	return false
}

// isScriptRunning reports whether the script currently has a busy Mado-Tray
// console (the "green" state shown in the UI). It checks Terminal tabs first
// and falls back to OS process detection so a running command is not reported
// as stopped when tab detection fails.
func (w *HotReloadWatcher) isScriptRunning(id string) bool {
	if running, err := GetRunningMadoScriptIDs(); err == nil {
		if running[id] {
			return true
		}
	} else {
		log.Printf("hot-reload: could not confirm script %s is running via Terminal: %v — trying process detection", id, err)
	}

	if w == nil || w.app == nil || w.app.store == nil {
		return false
	}
	scripts, err := w.app.store.LoadConfig()
	if err != nil {
		return false
	}
	for _, script := range scripts {
		if script.ID == id {
			return isTargetProcessRunning(resolveScriptTargetFile(script))
		}
	}
	return false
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

	path = expandHomePath(path)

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
