package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfigStore_LegacyArrayFormat(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")

	legacyJSON := `[
		{
			"id": "legacy-script",
			"name": "Legacy Script",
			"path": "/bin/echo hello",
			"is_active": true
		}
	]`

	if err := os.WriteFile(configPath, []byte(legacyJSON), 0o644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	store := &ConfigStore{path: configPath}

	scripts, err := store.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}

	if len(scripts) != 1 {
		t.Fatalf("expected 1 script, got %d", len(scripts))
	}

	if scripts[0].ID != "legacy-script" || scripts[0].Path != "/bin/echo" || scripts[0].Args != "hello" {
		t.Errorf("unexpected script normalization: %+v", scripts[0])
	}

	if scripts[0].HotReload {
		t.Errorf("expected default per-script hotReload=false, got %v", scripts[0].HotReload)
	}
}

func TestConfigStore_HotReloadPersistence(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")

	store := &ConfigStore{path: configPath}

	// Add script and enable hot reload for it
	scripts, err := store.AddScript(ScriptInput{
		Name:      "Test Process",
		Path:      "/bin/sh",
		Args:      "-c 'echo hi'",
		IsActive:  true,
		HotReload: true,
	})
	if err != nil {
		t.Fatalf("AddScript failed: %v", err)
	}
	added := false
	for _, script := range scripts {
		if script.ID == "test-process" {
			added = true
			if !script.HotReload {
				t.Errorf("expected hotReload=true after AddScript, got %v", script.HotReload)
			}
		}
	}
	if !added {
		t.Fatalf("expected test-process script after AddScript, got %+v", scripts)
	}

	// Verify it persists after reloading from disk
	reloaded, err := store.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	found := false
	for _, script := range reloaded {
		if script.ID == "test-process" {
			found = true
			if !script.HotReload {
				t.Errorf("expected persisted hotReload=true, got %+v", script)
			}
		}
	}
	if !found {
		t.Fatalf("expected test-process script after reload, got %+v", reloaded)
	}

	// Toggle it off and verify
	scripts, err = store.ToggleScriptHotReload("test-process", false)
	if err != nil {
		t.Fatalf("ToggleScriptHotReload(false) failed: %v", err)
	}
	for _, script := range scripts {
		if script.ID == "test-process" && script.HotReload {
			t.Errorf("expected hotReload=false after toggle, got %v", script.HotReload)
		}
	}
}

func TestConfigStore_LegacyGlobalHotReloadMigration(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")

	legacyJSON := `{
		"hot_reload": true,
		"scripts": [
			{
				"id": "migrated-script",
				"name": "Migrated Script",
				"path": "/bin/echo",
				"args": "hello",
				"is_active": true
			}
		]
	}`

	if err := os.WriteFile(configPath, []byte(legacyJSON), 0o644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	store := &ConfigStore{path: configPath}

	scripts, err := store.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}

	if len(scripts) != 1 {
		t.Fatalf("expected 1 script, got %d", len(scripts))
	}

	if !scripts[0].HotReload {
		t.Errorf("expected legacy global hotReload migrated to script, got %+v", scripts[0])
	}
}

func TestResolveScriptTargetFile(t *testing.T) {
	tmpDir := t.TempDir()
	scriptFile := filepath.Join(tmpDir, "myscript.sh")
	if err := os.WriteFile(scriptFile, []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		t.Fatalf("failed to write script: %v", err)
	}

	script := Script{
		ID:   "test",
		Name: "Test",
		Path: scriptFile,
		Args: "--verbose",
	}

	resolved := resolveScriptTargetFile(script)
	if resolved != scriptFile {
		t.Errorf("expected %q, got %q", scriptFile, resolved)
	}
}
