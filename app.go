package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

const (
	autoRunInitialDelay = 4 * time.Second
	autoRunScriptGap    = 400 * time.Millisecond
)

type App struct {
	ctx     context.Context
	store   *ConfigStore
	watcher *HotReloadWatcher
	mu      sync.Mutex
	visible bool
	locale  string
}

func NewApp() (*App, error) {
	store, err := NewConfigStore()
	if err != nil {
		return nil, err
	}

	app := &App{
		store:   store,
		visible: true,
		locale:  "en",
	}
	app.watcher = NewHotReloadWatcher(app)

	return app, nil
}

func (a *App) startup(ctx context.Context) {
	a.mu.Lock()
	a.ctx = ctx
	a.mu.Unlock()

	initTray(a)
	showTrayIcon()
	a.SetLocale(preferredLocale())

	a.watcher.Start(ctx)

	scripts, err := a.store.LoadConfig()
	if err != nil {
		log.Printf("could not load configuration: %v", err)
		return
	}

	go a.runAutoStartScripts(scripts)
}

func (a *App) runAutoStartScripts(scripts []Script) {
	active := make([]Script, 0, len(scripts))
	for _, script := range scripts {
		if script.IsActive {
			active = append(active, script)
		}
	}
	if len(active) == 0 {
		log.Printf("autorun: no active scripts")
		return
	}

	log.Printf("autorun: waiting %s before launching %d script(s)", autoRunInitialDelay, len(active))
	time.Sleep(autoRunInitialDelay)

	for _, script := range active {
		if err := KillScriptProcesses(resolveScriptTargetFile(script)); err != nil {
			log.Printf("could not stop previous process for %s: %v", script.Name, err)
		}
	}

	if err := CloseAllMadoTerminalsWithRetry(); err != nil {
		log.Printf("could not close previous Mado-Tray terminals: %v", err)
	}

	for index, script := range active {
		log.Printf("autorun: launching %d/%d: %s", index+1, len(active), script.Name)
		if err := makeExecutableTrusted(resolveScriptTargetFile(script)); err != nil {
			log.Printf("autorun: preparing executable for %s: %v", script.Name, err)
		}
		a.watcher.RecordScriptState(script)
		command := ScriptCommand(script.Path, script.Args)
		title := madoTerminalTitle(script.ID)
		if err := RunInVisibleTerminalWithRetry(command, title, script.Name); err != nil {
			log.Printf("could not run %s: %v", script.Name, err)
		} else {
			a.watcher.MarkScriptRunning(script.ID)
		}

		if index < len(active)-1 {
			time.Sleep(autoRunScriptGap)
		}
	}

	log.Printf("autorun finished")
}

func (a *App) domReady(ctx context.Context) {
	a.mu.Lock()
	a.ctx = ctx
	visible := a.visible
	a.mu.Unlock()
	showTrayIcon()
	a.updateTrayLocale()
	if !visible {
		a.HideWindow()
	}
}

func preferredLocale() string {
	lang := strings.ToLower(os.Getenv("LANG"))
	if strings.HasPrefix(lang, "es") {
		return "es"
	}
	return "en"
}

func (a *App) GetScripts() ([]Script, error) {
	return a.store.LoadConfig()
}

func (a *App) ToggleScriptHotReload(id string, enabled bool) ([]Script, error) {
	scripts, err := a.store.ToggleScriptHotReload(id, enabled)
	if err == nil {
		a.watcher.refreshBaselines()
	}
	return scripts, err
}

func (a *App) ToggleScript(id string, isActive bool) ([]Script, error) {
	return a.store.ToggleScript(id, isActive)
}

func (a *App) AddScript(input ScriptInput) ([]Script, error) {
	scripts, err := a.store.AddScript(input)
	if err == nil {
		a.watcher.refreshBaselines()
	}
	return scripts, err
}

func (a *App) UpdateScript(id string, input ScriptInput) ([]Script, error) {
	scripts, err := a.store.UpdateScript(id, input)
	if err == nil {
		if script, err := a.store.FindScript(id); err == nil {
			a.watcher.RecordScriptState(script)
		}
	}
	return scripts, err
}

func (a *App) DeleteScript(id string) ([]Script, error) {
	scripts, err := a.store.DeleteScript(id)
	if err == nil {
		a.watcher.RemoveScript(id)
	}
	return scripts, err
}

func (a *App) RunScript(id string) error {
	script, err := a.store.FindScript(id)
	if err != nil {
		return err
	}

	targetFile := resolveScriptTargetFile(script)
	title := madoTerminalTitle(script.ID)

	a.watcher.stopRecovery(script.ID)

	if err := KillScriptProcesses(targetFile); err != nil {
		log.Printf("could not stop previous process for %s: %v", script.Name, err)
	}
	if err := waitMadoTabIdle(title, tabIdleTimeout); err != nil {
		log.Printf("could not settle previous terminal for %s: %v", script.Name, err)
	}
	if err := CloseMadoTerminalsByTitle(title); err != nil {
		log.Printf("could not close previous terminal for %s: %v", script.Name, err)
	}

	if err := makeExecutableTrusted(targetFile); err != nil {
		log.Printf("run: preparing executable for %s: %v", script.Name, err)
	}
	a.watcher.RecordScriptState(script)

	if err := RunInVisibleTerminal(ScriptCommand(script.Path, script.Args), title); err != nil {
		return err
	}

	a.watcher.MarkScriptRunning(script.ID)
	a.ShowWindow()
	return nil
}

func (a *App) IsWindowVisible() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.visible
}

func (a *App) GetScriptRunningStatus() ([]ScriptRunningStatus, error) {
	scripts, err := a.store.LoadConfig()
	if err != nil {
		return nil, err
	}

	running, err := GetRunningMadoScriptIDs()
	if err != nil {
		log.Printf("status: could not query Terminal tabs: %v — falling back to process detection", err)
		running = make(map[string]bool)
	}

	statuses := make([]ScriptRunningStatus, len(scripts))
	for i, script := range scripts {
		isRunning := running[script.ID]
		if !isRunning {
			isRunning = isTargetProcessRunning(resolveScriptTargetFile(script))
		}
		statuses[i] = ScriptRunningStatus{
			ID:      script.ID,
			Running: isRunning,
		}
	}

	return statuses, nil
}

func (a *App) GetStartupStatus() (StartupStatus, error) {
	return GetStartupStatus()
}

func (a *App) EnableStartup() (StartupStatus, error) {
	return EnableStartup()
}

func (a *App) DisableStartup() (StartupStatus, error) {
	return DisableStartup()
}

func (a *App) ToggleWindow() {
	a.mu.Lock()
	ctx := a.ctx
	visible := a.visible
	a.visible = !visible
	a.mu.Unlock()

	if ctx == nil {
		return
	}

	if visible {
		wailsruntime.WindowHide(ctx)
		return
	}

	wailsruntime.WindowShow(ctx)
}

func (a *App) HideWindow() {
	a.mu.Lock()
	ctx := a.ctx
	a.visible = false
	a.mu.Unlock()
	if ctx != nil {
		// Ocultamos la aplicación completa para mantener coherencia con
		// "Show All" / "Mostrar todas las ventanas" del menú de macOS.
		wailsruntime.Hide(ctx)
	}
}

func (a *App) ShowWindow() {
	a.mu.Lock()
	ctx := a.ctx
	a.visible = true
	a.mu.Unlock()

	if ctx != nil {
		// En macOS, tras ocultar la app puede quedar "hidden" a nivel aplicación.
		// runtime.Show la vuelve al frente y luego mostramos la ventana.
		wailsruntime.Show(ctx)
		wailsruntime.WindowUnminimise(ctx)
		wailsruntime.WindowShow(ctx)
		wailsruntime.WindowSetAlwaysOnTop(ctx, true)
		wailsruntime.WindowSetAlwaysOnTop(ctx, false)
	}
}

func (a *App) Quit() {
	a.mu.Lock()
	ctx := a.ctx
	a.mu.Unlock()

	if ctx != nil {
		wailsruntime.Quit(ctx)
		return
	}

	os.Exit(0)
}

func (a *App) SetLocale(locale string) {
	a.mu.Lock()
	if locale == "es" {
		a.locale = "es"
	} else {
		a.locale = "en"
	}
	a.mu.Unlock()

	a.updateTrayLocale()
}

func (a *App) PickScriptPath() (string, error) {
	a.mu.Lock()
	ctx := a.ctx
	locale := a.locale
	a.mu.Unlock()

	if ctx == nil {
		return "", fmt.Errorf("la aplicación todavía no está lista")
	}

	title := "Select script or executable"
	filters := []wailsruntime.FileFilter{
		{DisplayName: "All files", Pattern: "*.*"},
		{DisplayName: "Shell scripts (*.sh)", Pattern: "*.sh"},
		{DisplayName: "Python (*.py)", Pattern: "*.py"},
		{DisplayName: "Node.js (*.js, *.mjs, *.cjs)", Pattern: "*.js;*.mjs;*.cjs"},
		{DisplayName: "Ruby (*.rb)", Pattern: "*.rb"},
		{DisplayName: "Perl (*.pl)", Pattern: "*.pl"},
		{DisplayName: "Executables (no extension)", Pattern: "*"},
	}
	if locale == "es" {
		title = "Seleccionar script o ejecutable"
		filters = []wailsruntime.FileFilter{
			{DisplayName: "Todos los archivos", Pattern: "*.*"},
			{DisplayName: "Scripts shell (*.sh)", Pattern: "*.sh"},
			{DisplayName: "Python (*.py)", Pattern: "*.py"},
			{DisplayName: "Node.js (*.js, *.mjs, *.cjs)", Pattern: "*.js;*.mjs;*.cjs"},
			{DisplayName: "Ruby (*.rb)", Pattern: "*.rb"},
			{DisplayName: "Perl (*.pl)", Pattern: "*.pl"},
			{DisplayName: "Ejecutables (sin extensión)", Pattern: "*"},
		}
	}

	return wailsruntime.OpenFileDialog(ctx, wailsruntime.OpenDialogOptions{
		Title:   title,
		Filters: filters,
	})
}

func (a *App) updateTrayLocale() {
	a.mu.Lock()
	locale := a.locale
	a.mu.Unlock()
	setTrayLocale(locale)
}
