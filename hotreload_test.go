package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWaitForFileStable(t *testing.T) {
	t.Run("static file returns true", func(t *testing.T) {
		tmpDir := t.TempDir()
		filePath := filepath.Join(tmpDir, "static-bin")
		if err := os.WriteFile(filePath, []byte("binary-content"), 0o644); err != nil {
			t.Fatalf("failed to write test file: %v", err)
		}

		if !waitForFileStable(filePath, 20*time.Millisecond, 500*time.Millisecond) {
			t.Fatalf("expected waitForFileStable to return true for static file")
		}
	})

	t.Run("actively written file waits until writes settle", func(t *testing.T) {
		tmpDir := t.TempDir()
		filePath := filepath.Join(tmpDir, "growing-bin")
		if err := os.WriteFile(filePath, []byte("part0"), 0o644); err != nil {
			t.Fatalf("failed to write initial file: %v", err)
		}

		doneWriting := make(chan struct{})
		go func() {
			defer close(doneWriting)
			for i := 0; i < 3; i++ {
				time.Sleep(45 * time.Millisecond)
				f, err := os.OpenFile(filePath, os.O_APPEND|os.O_WRONLY, 0o644)
				if err != nil {
					return
				}
				_, _ = f.WriteString("-more-bytes")
				_ = f.Close()
			}
		}()

		if !waitForFileStable(filePath, 75*time.Millisecond, 2*time.Second) {
			t.Fatalf("expected waitForFileStable to succeed after writes settled")
		}

		select {
		case <-doneWriting:
		default:
			t.Fatalf("waitForFileStable returned before writer finished")
		}
	})

	t.Run("empty or missing file times out", func(t *testing.T) {
		tmpDir := t.TempDir()
		emptyPath := filepath.Join(tmpDir, "empty")
		if err := os.WriteFile(emptyPath, nil, 0o644); err != nil {
			t.Fatalf("failed to write empty file: %v", err)
		}

		if waitForFileStable(emptyPath, 20*time.Millisecond, 80*time.Millisecond) {
			t.Fatalf("expected false for empty file")
		}

		if waitForFileStable(filepath.Join(tmpDir, "missing"), 20*time.Millisecond, 80*time.Millisecond) {
			t.Fatalf("expected false for missing file")
		}
	})
}

func TestShouldTriggerHotReload(t *testing.T) {	cases := []struct {
		name        string
		changed     bool
		isRunning   bool
		prevRunning bool
		hasTab      bool
		want        bool
	}{
		{
			name:        "running process and file changed",
			changed:     true,
			isRunning:   true,
			prevRunning: true,
			hasTab:      true,
			want:        true,
		},
		{
			name:        "crash on overwrite while tab remains open",
			changed:     true,
			isRunning:   false,
			prevRunning: true,
			hasTab:      true,
			want:        true,
		},
		{
			name:        "file changed after user closed terminal tab",
			changed:     true,
			isRunning:   false,
			prevRunning: true,
			hasTab:      false,
			want:        false,
		},
		{
			name:        "file changed while previously stopped",
			changed:     true,
			isRunning:   false,
			prevRunning: false,
			hasTab:      true,
			want:        false,
		},
		{
			name:        "file unchanged while running",
			changed:     false,
			isRunning:   true,
			prevRunning: true,
			hasTab:      true,
			want:        false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := shouldTriggerHotReload(tc.changed, tc.isRunning, tc.prevRunning, tc.hasTab)
			if got != tc.want {
				t.Errorf("shouldTriggerHotReload(%v, %v, %v, %v) = %v, want %v",
					tc.changed, tc.isRunning, tc.prevRunning, tc.hasTab, got, tc.want)
			}
		})
	}
}

func TestRecordScriptState_UpdatesAfterModification(t *testing.T) {
	tmpDir := t.TempDir()
	binPath := filepath.Join(tmpDir, "ollama-manager")
	if err := os.WriteFile(binPath, []byte("v1"), 0o755); err != nil {
		t.Fatalf("failed to write initial binary: %v", err)
	}

	watcher := NewHotReloadWatcher(nil)
	script := Script{
		ID:        "ollama-manager",
		Name:      "Ollama Manager",
		Path:      binPath,
		HotReload: true,
	}

	watcher.RecordScriptState(script)

	future := time.Now().Add(2 * time.Second)
	if err := os.WriteFile(binPath, []byte("v2-signed"), 0o755); err != nil {
		t.Fatalf("failed to update binary: %v", err)
	}
	if err := os.Chtimes(binPath, future, future); err != nil {
		t.Fatalf("failed to update modtime: %v", err)
	}

	watcher.RecordScriptState(script)

	info, err := os.Stat(binPath)
	if err != nil {
		t.Fatalf("failed to stat binary: %v", err)
	}

	watcher.mu.Lock()
	recorded, ok := watcher.fileStates[script.ID]
	watcher.mu.Unlock()

	if !ok {
		t.Fatalf("expected recorded state for %q", script.ID)
	}
	if recorded.size != info.Size() || !recorded.modTime.Equal(info.ModTime()) {
		t.Errorf("recorded state = %+v, want modTime=%v size=%d", recorded, info.ModTime(), info.Size())
	}
}

func TestResolveRunningState(t *testing.T) {
	cases := []struct {
		name      string
		tabBusy   bool
		tabExists bool
		proc      bool
		wantRun   bool
		wantTab   bool
	}{
		{name: "tab busy", tabBusy: true, tabExists: true, proc: false, wantRun: true, wantTab: true},
		{name: "process fallback when tab missing", tabBusy: false, tabExists: false, proc: true, wantRun: true, wantTab: true},
		{name: "idle tab without process", tabBusy: false, tabExists: true, proc: false, wantRun: false, wantTab: true},
		{name: "nothing running", tabBusy: false, tabExists: false, proc: false, wantRun: false, wantTab: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotRun, gotTab := resolveRunningState(tc.tabBusy, tc.tabExists, tc.proc)
			if gotRun != tc.wantRun || gotTab != tc.wantTab {
				t.Errorf("resolveRunningState(%v, %v, %v) = (%v, %v), want (%v, %v)",
					tc.tabBusy, tc.tabExists, tc.proc, gotRun, gotTab, tc.wantRun, tc.wantTab)
			}
			// The fallback must keep hot-reload triggering when the file
			// changed even if Terminal tab detection missed the tab.
			if gotRun && !shouldTriggerHotReload(true, gotRun, true, gotTab) {
				t.Errorf("expected hot-reload to trigger when running with changed file")
			}
		})
	}
}
