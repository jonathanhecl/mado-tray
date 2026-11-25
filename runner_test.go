package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCommandMatchesTarget(t *testing.T) {
	cases := []struct {
		name    string
		command string
		target  string
		want    bool
	}{
		{
			name:    "binary run directly",
			command: "/tmp/project/app-v1",
			target:  "/tmp/project/app-v1",
			want:    true,
		},
		{
			name:    "binary with args",
			command: "/tmp/project/app-v1 --port 3000",
			target:  "/tmp/project/app-v1",
			want:    true,
		},
		{
			name:    "shell script via interpreter",
			command: "/bin/zsh /tmp/project/run.sh",
			target:  "/tmp/project/run.sh",
			want:    true,
		},
		{
			name:    "node script with args",
			command: "node /tmp/project/server.js --port 3000",
			target:  "/tmp/project/server.js",
			want:    true,
		},
		{
			name:    "unrelated process referencing similar file",
			command: "tail -f /tmp/project/app-v1.log",
			target:  "/tmp/project/app-v1",
			want:    false,
		},
		{
			name:    "unrelated binary with same basename elsewhere",
			command: "/other/path/app-v1 --port 3000",
			target:  "/tmp/project/app-v1",
			want:    false,
		},
		{
			name:    "empty command",
			command: "",
			target:  "/tmp/project/app-v1",
			want:    false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := commandMatchesTarget(tc.command, tc.target); got != tc.want {
				t.Errorf("commandMatchesTarget(%q, %q) = %v, want %v", tc.command, tc.target, got, tc.want)
			}
		})
	}
}

func TestIsMachOBinary(t *testing.T) {
	tmpDir := t.TempDir()

	cases := []struct {
		name string
		data []byte
		want bool
	}{
		{name: "macho 64-bit LE", data: []byte{0xCF, 0xFA, 0xED, 0xFE, 0, 0}, want: true},
		{name: "macho 64-bit BE", data: []byte{0xFE, 0xED, 0xFA, 0xCF, 0, 0}, want: true},
		{name: "macho 32-bit LE", data: []byte{0xCE, 0xFA, 0xED, 0xFE}, want: true},
		{name: "macho 32-bit BE", data: []byte{0xFE, 0xED, 0xFA, 0xCE}, want: true},
		{name: "fat macho 32-bit BE", data: []byte{0xCA, 0xFE, 0xBA, 0xBE}, want: true},
		{name: "fat macho 32-bit LE", data: []byte{0xBE, 0xBA, 0xFE, 0xCA}, want: true},
		{name: "fat macho 64-bit BE", data: []byte{0xCA, 0xFE, 0xBA, 0xBF}, want: true},
		{name: "fat macho 64-bit LE", data: []byte{0xBF, 0xBA, 0xFE, 0xCA}, want: true},
		{name: "shell script", data: []byte("#!/bin/sh\necho ok\n"), want: false},
		{name: "empty file", data: nil, want: false},
		{name: "short file", data: []byte{0xCF, 0xFA}, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(tmpDir, strings.ReplaceAll(tc.name, " ", "_"))
			if err := os.WriteFile(p, tc.data, 0o644); err != nil {
				t.Fatalf("failed to write test file: %v", err)
			}
			if got := isMachOBinary(p); got != tc.want {
				t.Errorf("isMachOBinary(%s) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}

	if isMachOBinary(filepath.Join(tmpDir, "does-not-exist")) {
		t.Errorf("expected false for missing file")
	}
}

func TestIsSystemProtectedPath(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{path: "/bin/sh", want: true},
		{path: "/bin", want: true},
		{path: "/sbin/launchd", want: true},
		{path: "/usr/bin/python3", want: true},
		{path: "/usr/sbin/sysctl", want: true},
		{path: "/System/Library/CoreServices/Finder.app", want: true},
		{path: "/Users/hide/ollama-manager", want: false},
		{path: "/tmp/app", want: false},
		{path: "/usr/local/bin/app", want: false},
		{path: "/opt/homebrew/bin/ollama", want: false},
	}

	for _, tc := range cases {
		if got := isSystemProtectedPath(tc.path); got != tc.want {
			t.Errorf("isSystemProtectedPath(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestMakeExecutableTrusted_ShellScript(t *testing.T) {
	tmpDir := t.TempDir()
	scriptPath := filepath.Join(tmpDir, "run.sh")
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\necho script-trusted\n"), 0o644); err != nil {
		t.Fatalf("failed to write script: %v", err)
	}

	if runtime.GOOS == "darwin" {
		if out, err := exec.Command("xattr", "-w", "com.apple.quarantine", "0081;65f00000;Safari;", scriptPath).CombinedOutput(); err != nil {
			t.Fatalf("failed to set quarantine xattr: %v: %s", err, string(out))
		}
		if out, err := exec.Command("xattr", "-w", "com.apple.FinderInfo", "00000000000000000000000000000000", scriptPath).CombinedOutput(); err != nil {
			t.Fatalf("failed to set FinderInfo xattr: %v: %s", err, string(out))
		}
	}

	if err := makeExecutableTrusted(scriptPath); err != nil {
		t.Fatalf("makeExecutableTrusted failed: %v", err)
	}

	info, err := os.Stat(scriptPath)
	if err != nil {
		t.Fatalf("failed to stat script: %v", err)
	}
	if info.Mode().Perm()&0o111 != 0o111 {
		t.Errorf("expected executable bits set, got mode %o", info.Mode().Perm())
	}

	if runtime.GOOS == "darwin" {
		out, err := exec.Command("xattr", "-l", scriptPath).CombinedOutput()
		if err != nil {
			t.Fatalf("xattr -l failed: %v", err)
		}
		xattrText := string(out)
		if strings.Contains(xattrText, "com.apple.quarantine") || strings.Contains(xattrText, "com.apple.FinderInfo") {
			t.Errorf("expected quarantine and FinderInfo removed, got: %s", xattrText)
		}
	}

	out, err := exec.Command(scriptPath).CombinedOutput()
	if err != nil {
		t.Fatalf("executing trusted script failed: %v: %s", err, string(out))
	}
	if strings.TrimSpace(string(out)) != "script-trusted" {
		t.Errorf("unexpected script output: %q", string(out))
	}
}

func TestMakeExecutableTrusted_MachOBinary(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("darwin-only Mach-O signing test")
	}

	tmpDir := t.TempDir()
	srcPath := filepath.Join(tmpDir, "main.go")
	binPath := filepath.Join(tmpDir, "ollama-manager")

	src := "package main\nimport \"fmt\"\nfunc main() { fmt.Println(\"macho-trusted\") }\n"
	if err := os.WriteFile(srcPath, []byte(src), 0o644); err != nil {
		t.Fatalf("failed to write temp go source: %v", err)
	}

	if out, err := exec.Command("go", "build", "-o", binPath, srcPath).CombinedOutput(); err != nil {
		t.Fatalf("failed to compile test binary: %v: %s", err, string(out))
	}
	if err := os.Chmod(binPath, 0o644); err != nil {
		t.Fatalf("failed to strip exec bit: %v", err)
	}
	if out, err := exec.Command("xattr", "-w", "com.apple.FinderInfo", "00000000000000000000000000000000", binPath).CombinedOutput(); err != nil {
		t.Fatalf("failed to set FinderInfo xattr: %v: %s", err, string(out))
	}
	if out, err := exec.Command("xattr", "-w", "com.apple.quarantine", "0081;65f00000;Safari;", binPath).CombinedOutput(); err != nil {
		t.Fatalf("failed to set quarantine xattr: %v: %s", err, string(out))
	}

	if err := makeExecutableTrusted(binPath); err != nil {
		t.Fatalf("makeExecutableTrusted failed: %v", err)
	}

	info, err := os.Stat(binPath)
	if err != nil {
		t.Fatalf("failed to stat binary: %v", err)
	}
	if info.Mode().Perm()&0o111 != 0o111 {
		t.Errorf("expected executable bits set, got mode %o", info.Mode().Perm())
	}

	if out, err := exec.Command("codesign", "--verify", "--verbose", binPath).CombinedOutput(); err != nil {
		t.Fatalf("codesign --verify failed: %v: %s", err, string(out))
	}

	xattrOut, err := exec.Command("xattr", "-l", binPath).CombinedOutput()
	if err != nil {
		t.Fatalf("xattr -l failed: %v", err)
	}
	xattrText := string(xattrOut)
	if strings.Contains(xattrText, "com.apple.quarantine") || strings.Contains(xattrText, "com.apple.FinderInfo") {
		t.Errorf("expected quarantine and FinderInfo removed, got: %s", xattrText)
	}

	out, err := exec.Command(binPath).CombinedOutput()
	if err != nil {
		t.Fatalf("executing trusted binary failed: %v: %s", err, string(out))
	}
	if strings.TrimSpace(string(out)) != "macho-trusted" {
		t.Errorf("unexpected binary output: %q", string(out))
	}
}

func TestMakeExecutableTrusted_Symlink(t *testing.T) {
	tmpDir := t.TempDir()
	targetPath := filepath.Join(tmpDir, "target.sh")
	linkPath := filepath.Join(tmpDir, "link.sh")

	if err := os.WriteFile(targetPath, []byte("#!/bin/sh\necho ok\n"), 0o644); err != nil {
		t.Fatalf("failed to write target: %v", err)
	}
	if err := os.Symlink(targetPath, linkPath); err != nil {
		t.Fatalf("failed to create symlink: %v", err)
	}

	if err := makeExecutableTrusted(linkPath); err != nil {
		t.Fatalf("makeExecutableTrusted failed: %v", err)
	}

	linfo, err := os.Lstat(linkPath)
	if err != nil {
		t.Fatalf("lstat failed: %v", err)
	}
	if linfo.Mode()&os.ModeSymlink == 0 {
		t.Errorf("expected %q to remain a symlink", linkPath)
	}

	tinfo, err := os.Stat(targetPath)
	if err != nil {
		t.Fatalf("stat target failed: %v", err)
	}
	if tinfo.Mode().Perm()&0o111 != 0o111 {
		t.Errorf("expected target executable bits set, got mode %o", tinfo.Mode().Perm())
	}
}

func TestBuildTerminalCommand_HomeExpansion(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("UserHomeDir failed: %v", err)
	}

	cmd, err := buildTerminalCommand("~/my-app --flag")
	if err != nil {
		t.Fatalf("buildTerminalCommand failed: %v", err)
	}

	expectedPath := filepath.Join(home, "my-app")
	if !strings.Contains(cmd, shellQuote(expectedPath)) {
		t.Errorf("expected expanded home path %q in %q", expectedPath, cmd)
	}
	if strings.Contains(cmd, "'~/my-app'") {
		t.Errorf("did not expect unexpanded tilde in %q", cmd)
	}
}
