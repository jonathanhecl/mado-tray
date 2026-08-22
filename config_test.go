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

	hotReload, err := store.GetHotReload()
	if err != nil {
		t.Fatalf("GetHotReload failed: %v", err)
	}
	if hotReload != false {
		t.Errorf("expected default hotReload=false, got %v", hotReload)
	}
}

func TestConfigStore_HotReloadPersistence(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")

	store := &ConfigStore{path: configPath}

	// Toggle hot reload on
	res, err := store.SetHotReload(true)
	if err != nil {
		t.Fatalf("SetHotReload(true) failed: %v", err)
	}
	if !res {
		t.Errorf("expected res=true, got %v", res)
	}

	// Verify it persists
	val, err := store.GetHotReload()
	if err != nil {
		t.Fatalf("GetHotReload failed: %v", err)
	}
	if !val {
		t.Errorf("expected hotReload=true, got %v", val)
	}

	// Add script and ensure hotReload is preserved
	scripts, err := store.AddScript(ScriptInput{
		Name:     "Test Process",
		Path:     "/bin/sh",
		Args:     "-c 'echo hi'",
		IsActive: true,
	})
	if err != nil {
		t.Fatalf("AddScript failed: %v", err)
	}
	if len(scripts) < 1 {
		t.Fatalf("expected at least 1 script")
	}

	valAfterAdd, err := store.GetHotReload()
	if err != nil {
		t.Fatalf("GetHotReload after add failed: %v", err)
	}
	if !valAfterAdd {
		t.Errorf("expected hotReload=true to remain after AddScript, got %v", valAfterAdd)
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
