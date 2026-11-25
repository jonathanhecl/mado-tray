package main

import (
	"encoding/binary"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	terminalTitlePrefix    = "Mado-Tray"
	terminalRetryAttempts  = 5
	terminalRetryBackoff   = 1500 * time.Millisecond
	closeTerminalRetries   = 3
	closeTerminalRetryWait = 1 * time.Second
	killCheckInterval      = 100 * time.Millisecond
	killGracePeriod        = 2 * time.Second
	tabIdlePollInterval    = 200 * time.Millisecond
	tabIdleTimeout         = 3 * time.Second
)

func madoTerminalTitle(scriptID string) string {
	id := strings.TrimSpace(scriptID)
	if id == "" {
		return terminalTitlePrefix
	}
	return fmt.Sprintf("%s: %s", terminalTitlePrefix, id)
}

// GetMadoTerminalTabs returns every open Mado-Tray Terminal tab keyed by
// script ID, where the boolean value indicates whether at least one tab for
// that script ID is currently busy.
func GetMadoTerminalTabs() (map[string]bool, error) {
	prefix := terminalTitlePrefix + ": "
	appleScript := fmt.Sprintf(`set found to ""
if application "Terminal" is running then
	tell application "Terminal"
		repeat with terminalWindow in windows
			repeat with terminalTab in tabs of terminalWindow
				try
					set tabTitle to custom title of terminalTab
					if tabTitle starts with "%s" then
						set isBusy to busy of terminalTab
						if found is not "" then set found to found & linefeed
						set found to found & tabTitle & tab & isBusy
					end if
				end try
			end repeat
		end repeat
	end tell
end if
return found`, escapeAppleScriptString(prefix))

	output, err := exec.Command("osascript", "-e", appleScript).Output()
	if err != nil {
		return nil, fmt.Errorf("querying Terminal.app: %w", err)
	}

	tabs := make(map[string]bool)
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		sep := strings.LastIndex(line, "\t")
		if sep < 0 {
			continue
		}
		title := strings.TrimSpace(line[:sep])
		if !strings.HasPrefix(title, prefix) {
			continue
		}
		id := strings.TrimSpace(title[len(prefix):])
		if id == "" {
			continue
		}
		busy := strings.EqualFold(strings.TrimSpace(line[sep+1:]), "true")
		tabs[id] = tabs[id] || busy
	}

	return tabs, nil
}

func GetRunningMadoScriptIDs() (map[string]bool, error) {
	tabs, err := GetMadoTerminalTabs()
	if err != nil {
		return nil, err
	}

	running := make(map[string]bool)
	for id, busy := range tabs {
		if busy {
			running[id] = true
		}
	}

	return running, nil
}

func EnsureTerminalRunning() error {
	appleScript := `tell application "Terminal"
	if not running then
		launch
	end if
	repeat 20 times
		if running then exit repeat
		delay 0.25
	end repeat
	if not running then error "Terminal.app did not become ready"
end tell`

	cmd := exec.Command("osascript", "-e", appleScript)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("launching Terminal.app: %w: %s", err, strings.TrimSpace(string(output)))
	}

	return nil
}

func RunInVisibleTerminal(scriptPath, title string) error {
	if strings.TrimSpace(scriptPath) == "" {
		return fmt.Errorf("script path is empty")
	}

	if strings.TrimSpace(title) == "" {
		title = terminalTitlePrefix
	}

	command, err := buildTerminalCommand(scriptPath)
	if err != nil {
		return err
	}

	if err := EnsureTerminalRunning(); err != nil {
		return err
	}

	appleScript := fmt.Sprintf(`tell application "Terminal"
	set madoTab to do script "%s"
	set custom title of madoTab to "%s"
end tell`, escapeAppleScriptString(command), escapeAppleScriptString(title))

	cmd := exec.Command("osascript", "-e", appleScript)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("opening Terminal.app: %w: %s", err, strings.TrimSpace(string(output)))
	}

	return nil
}

func RunInVisibleTerminalWithRetry(scriptPath, title, label string) error {
	var lastErr error
	for attempt := 1; attempt <= terminalRetryAttempts; attempt++ {
		err := RunInVisibleTerminal(scriptPath, title)
		if err == nil {
			return nil
		}
		lastErr = err
		if attempt < terminalRetryAttempts {
			log.Printf("autorun: retry %d/%d for %s: %v", attempt, terminalRetryAttempts, label, err)
			time.Sleep(terminalRetryBackoff)
		}
	}
	return lastErr
}

func CloseAllMadoTerminals() error {
	appleScript := fmt.Sprintf(`if application "Terminal" is running then
	tell application "Terminal"
		repeat with terminalWindow in windows
			repeat with terminalTab in tabs of terminalWindow
				try
					set tabTitle to custom title of terminalTab
					if tabTitle starts with "%s" then
						do script "exit" in terminalTab
					end if
				end try
			end repeat
		end repeat
	end tell
	delay 0.5
	tell application "Terminal"
		repeat with terminalWindow in windows
			set shouldClose to false
			repeat with terminalTab in tabs of terminalWindow
				try
					set tabTitle to custom title of terminalTab
					if tabTitle starts with "%s" then
						set shouldClose to true
					end if
				end try
			end repeat
			if shouldClose then
				try
					close terminalWindow
				end try
			end if
		end repeat
	end tell
end if`, escapeAppleScriptString(terminalTitlePrefix), escapeAppleScriptString(terminalTitlePrefix))

	cmd := exec.Command("osascript", "-e", appleScript)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("closing Mado-Tray terminals: %w: %s", err, strings.TrimSpace(string(output)))
	}

	return nil
}

func CloseAllMadoTerminalsWithRetry() error {
	var lastErr error
	for attempt := 1; attempt <= closeTerminalRetries; attempt++ {
		err := CloseAllMadoTerminals()
		if err == nil {
			return nil
		}
		lastErr = err
		if attempt < closeTerminalRetries {
			time.Sleep(closeTerminalRetryWait)
		}
	}
	return lastErr
}

func CloseMadoTerminalsByTitle(title string) error {
	title = strings.TrimSpace(title)
	if title == "" {
		return nil
	}

	appleScript := fmt.Sprintf(`if application "Terminal" is running then
	tell application "Terminal"
		repeat with terminalWindow in windows
			repeat with terminalTab in tabs of terminalWindow
				try
					if custom title of terminalTab is equal to "%s" then
						do script "exit" in terminalTab
					end if
				end try
			end repeat
		end repeat
	end tell
	delay 0.5
	tell application "Terminal"
		repeat with terminalWindow in windows
			set shouldClose to false
			repeat with terminalTab in tabs of terminalWindow
				try
					if custom title of terminalTab is equal to "%s" then
						set shouldClose to true
					end if
				end try
			end repeat
			if shouldClose then
				try
					close terminalWindow
				end try
			end if
		end repeat
	end tell
end if`, escapeAppleScriptString(title), escapeAppleScriptString(title))

	cmd := exec.Command("osascript", "-e", appleScript)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("closing Mado-Tray terminal %q: %w: %s", title, err, strings.TrimSpace(string(output)))
	}

	return nil
}

// KillScriptProcesses terminates every running process for targetFile. Each
// process is signalled as part of its own process group so the whole job tree
// (script plus its children) is stopped together. SIGTERM is tried first, and
// anything still alive after the grace period is killed with SIGKILL.
func KillScriptProcesses(targetFile string) error {
	targetFile = strings.TrimSpace(targetFile)
	if targetFile == "" {
		return nil
	}

	pids := scriptProcessIDs(targetFile)
	if len(pids) == 0 {
		return nil
	}

	groups := make(map[int]bool)
	selfPGID, _ := syscall.Getpgid(0)
	for _, pid := range pids {
		if pgid, err := processGroupID(pid); err == nil && pgid > 0 && pgid != selfPGID {
			groups[pgid] = true
		}
	}

	if len(groups) == 0 {
		return nil
	}

	for pgid := range groups {
		_ = signalProcessGroup(pgid, syscall.SIGTERM)
	}

	deadline := time.Now().Add(killGracePeriod)
	for time.Now().Before(deadline) {
		alive := false
		for _, pid := range pids {
			if processAlive(pid) {
				alive = true
				break
			}
		}
		if !alive {
			return nil
		}
		time.Sleep(killCheckInterval)
	}

	for pgid := range groups {
		_ = signalProcessGroup(pgid, syscall.SIGKILL)
	}
	return nil
}

func scriptProcessIDs(targetFile string) []string {
	pattern := regexp.QuoteMeta(targetFile)

	out, err := exec.Command("pgrep", "-f", pattern).Output()
	if err != nil {
		return nil
	}

	var pids []string
	for _, line := range strings.Fields(string(out)) {
		pid := strings.TrimSpace(line)
		if pid == "" {
			continue
		}

		command, err := processCommand(pid)
		if err != nil {
			continue
		}

		if commandMatchesTarget(command, targetFile) {
			pids = append(pids, pid)
		}
	}
	return pids
}

func commandMatchesTarget(command, targetFile string) bool {
	for _, token := range strings.Fields(command) {
		if token == targetFile {
			return true
		}
	}
	return false
}

func processCommand(pid string) (string, error) {
	out, err := exec.Command("ps", "-o", "command=", "-p", pid).Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func processGroupID(pid string) (int, error) {
	out, err := exec.Command("ps", "-o", "pgid=", "-p", pid).Output()
	if err != nil {
		return 0, err
	}
	pgid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || pgid <= 0 {
		return 0, fmt.Errorf("invalid process group for pid %s: %q", pid, strings.TrimSpace(string(out)))
	}
	return pgid, nil
}

func signalProcessGroup(pgid int, sig syscall.Signal) error {
	return syscall.Kill(-pgid, sig)
}

func processAlive(pid string) bool {
	number, err := strconv.Atoi(pid)
	if err != nil || number <= 0 {
		return false
	}
	return syscall.Kill(number, 0) == nil
}

// isBusyMadoTab reports whether a busy tab with the given custom title exists.
func isBusyMadoTab(title string) (bool, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return false, nil
	}

	appleScript := fmt.Sprintf(`set found to false
if application "Terminal" is running then
	tell application "Terminal"
		repeat with terminalWindow in windows
			repeat with terminalTab in tabs of terminalWindow
				try
					if custom title of terminalTab is equal to "%s" and busy of terminalTab is true then
						set found to true
					end if
				end try
			end repeat
		end repeat
	end tell
end if
return found`, escapeAppleScriptString(title))

	output, err := exec.Command("osascript", "-e", appleScript).Output()
	if err != nil {
		return false, err
	}
	return strings.Contains(strings.ToLower(string(output)), "true"), nil
}

// waitMadoTabIdle polls until no busy tab with the given title remains or the
// timeout expires.
func waitMadoTabIdle(title string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		busy, err := isBusyMadoTab(title)
		if err != nil {
			return err
		}
		if !busy {
			return nil
		}
		time.Sleep(tabIdlePollInterval)
	}
	return fmt.Errorf("tab %q still busy after %s", title, timeout)
}

func expandHomePath(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			if path == "~" {
				return home
			}
			return filepath.Join(home, path[2:])
		}
	}
	return path
}

func isSystemProtectedPath(file string) bool {
	clean := filepath.Clean(file)
	protected := []string{"/System", "/usr/bin", "/usr/sbin", "/bin", "/sbin"}
	for _, prefix := range protected {
		if clean == prefix || strings.HasPrefix(clean, prefix+"/") {
			return true
		}
	}
	return false
}

func isMachOBinary(file string) bool {
	f, err := os.Open(file)
	if err != nil {
		return false
	}
	defer f.Close()

	var header [4]byte
	n, err := f.Read(header[:])
	if err != nil || n < 4 {
		return false
	}

	magic := binary.BigEndian.Uint32(header[:])
	switch magic {
	case 0xFEEDFACE, 0xCEFAEDFE,
		0xFEEDFACF, 0xCFFAEDFE,
		0xCAFEBABE, 0xBEBAFECA,
		0xCAFEBABF, 0xBFBAFECA:
		return true
	default:
		return false
	}
}

func clearExtendedAttributes(file string) error {
	if out, err := exec.Command("xattr", "-cr", file).CombinedOutput(); err != nil {
		msg := strings.ToLower(strings.TrimSpace(string(out)))
		if !strings.Contains(msg, "no such xattr") &&
			!strings.Contains(msg, "not owner") &&
			!strings.Contains(msg, "no such file") {
			return fmt.Errorf("xattr: %v: %s", err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

// makeExecutableTrusted prepares a script or binary so macOS can run it
// reliably: on macOS it strips extended attributes (quarantine, FinderInfo,
// resource forks), applies an ad-hoc signature to Mach-O binaries (and clears
// any remaining xattrs afterwards), and ensures executable permission bits are
// set.
func makeExecutableTrusted(file string) error {
	file = strings.TrimSpace(file)
	if file == "" {
		return nil
	}

	file = expandHomePath(file)
	resolved := filepath.Clean(file)
	if target, err := filepath.EvalSymlinks(resolved); err == nil {
		resolved = target
	}

	if isSystemProtectedPath(resolved) {
		return nil
	}

	info, err := os.Stat(resolved)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return nil
	}

	var errs []string

	if runtime.GOOS == "darwin" {
		if err := clearExtendedAttributes(resolved); err != nil {
			errs = append(errs, err.Error())
		}

		if isMachOBinary(resolved) {
			if out, err := exec.Command("codesign", "--force", "--sign", "-", resolved).CombinedOutput(); err != nil {
				errs = append(errs, fmt.Sprintf("codesign: %v: %s", err, strings.TrimSpace(string(out))))
			}
			if err := clearExtendedAttributes(resolved); err != nil {
				errs = append(errs, err.Error())
			}
		}
	}

	if statAfter, statErr := os.Stat(resolved); statErr == nil {
		desired := statAfter.Mode().Perm() | 0o111
		if statAfter.Mode().Perm() != desired {
			if err := os.Chmod(resolved, desired); err != nil {
				errs = append(errs, fmt.Sprintf("chmod: %v", err))
			}
		}
	} else {
		errs = append(errs, fmt.Sprintf("stat after sign: %v", statErr))
	}

	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

func buildTerminalCommand(scriptPath string) (string, error) {
	parts, err := splitShellWords(scriptPath)
	if err != nil {
		return "", fmt.Errorf("la ruta del script contiene comillas sin cerrar")
	}
	if len(parts) == 0 {
		return "", fmt.Errorf("la ruta del script está vacía")
	}

	executable := filepath.Clean(expandHomePath(parts[0]))
	args := parts[1:]
	quotedCommand := make([]string, 0, len(parts))
	quotedCommand = append(quotedCommand, shellQuote(executable))
	for _, arg := range args {
		quotedCommand = append(quotedCommand, shellQuote(arg))
	}

	if _, err := os.Stat(executable); err == nil {
		dir := filepath.Dir(executable)
		return fmt.Sprintf("cd %s && %s", shellQuote(dir), strings.Join(quotedCommand, " ")), nil
	}

	return strings.Join(quotedCommand, " "), nil
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func escapeAppleScriptString(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	return strings.ReplaceAll(value, `"`, `\"`)
}

func splitShellWords(input string) ([]string, error) {
	var parts []string
	var current strings.Builder
	inSingle := false
	inDouble := false
	escaped := false

	for _, char := range strings.TrimSpace(input) {
		switch {
		case escaped:
			current.WriteRune(char)
			escaped = false
		case char == '\\' && !inSingle:
			escaped = true
		case char == '\'' && !inDouble:
			inSingle = !inSingle
		case char == '"' && !inSingle:
			inDouble = !inDouble
		case (char == ' ' || char == '\t') && !inSingle && !inDouble:
			if current.Len() > 0 {
				parts = append(parts, current.String())
				current.Reset()
			}
		default:
			current.WriteRune(char)
		}
	}

	if escaped || inSingle || inDouble {
		return nil, fmt.Errorf("entrada inválida")
	}
	if current.Len() > 0 {
		parts = append(parts, current.String())
	}

	return parts, nil
}
