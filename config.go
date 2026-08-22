package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"
)

const (
	appConfigDirName  = "mado-tray"
	appConfigFileName = "config.json"
)

type Script struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	Args     string `json:"args,omitempty"`
	IsActive bool   `json:"is_active"`
}

type ScriptInput struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Args     string `json:"args"`
	IsActive bool   `json:"is_active"`
}

type ScriptRunningStatus struct {
	ID      string `json:"id"`
	Running bool   `json:"running"`
}

type AppConfig struct {
	HotReload bool     `json:"hot_reload"`
	Scripts   []Script `json:"scripts"`
}

type ConfigStore struct {
	mu   sync.Mutex
	path string
}

func NewConfigStore() (*ConfigStore, error) {
	path, err := defaultConfigPath()
	if err != nil {
		return nil, err
	}

	return &ConfigStore{path: path}, nil
}

func (s *ConfigStore) Path() string {
	return s.path
}

func (s *ConfigStore) LoadConfig() ([]Script, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cfg, err := s.loadConfigLocked()
	if err != nil {
		return nil, err
	}
	return cfg.Scripts, nil
}

func (s *ConfigStore) GetAppConfig() (AppConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cfg, err := s.loadConfigLocked()
	if err != nil {
		return AppConfig{}, err
	}
	return *cfg, nil
}

func (s *ConfigStore) GetHotReload() (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cfg, err := s.loadConfigLocked()
	if err != nil {
		return false, err
	}
	return cfg.HotReload, nil
}

func (s *ConfigStore) SetHotReload(enabled bool) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cfg, err := s.loadConfigLocked()
	if err != nil {
		return false, err
	}
	cfg.HotReload = enabled
	if err := s.saveConfigLocked(cfg); err != nil {
		return false, err
	}
	return cfg.HotReload, nil
}

func (s *ConfigStore) SaveConfig(scripts []Script) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	cfg, err := s.loadConfigLocked()
	if err != nil {
		return err
	}
	cfg.Scripts = scripts
	return s.saveConfigLocked(cfg)
}

func (s *ConfigStore) ToggleScript(id string, isActive bool) ([]Script, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cfg, err := s.loadConfigLocked()
	if err != nil {
		return nil, err
	}

	for index := range cfg.Scripts {
		if cfg.Scripts[index].ID == id {
			cfg.Scripts[index].IsActive = isActive
			return cfg.Scripts, s.saveConfigLocked(cfg)
		}
	}

	return nil, fmt.Errorf("no existe un script con id %q", id)
}

func (s *ConfigStore) AddScript(input ScriptInput) ([]Script, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	script, err := validateScriptInput(input)
	if err != nil {
		return nil, err
	}

	cfg, err := s.loadConfigLocked()
	if err != nil {
		return nil, err
	}

	script.ID = nextScriptID(cfg.Scripts, script.Name)
	cfg.Scripts = append(cfg.Scripts, script)

	return cfg.Scripts, s.saveConfigLocked(cfg)
}

func (s *ConfigStore) UpdateScript(id string, input ScriptInput) ([]Script, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	updated, err := validateScriptInput(input)
	if err != nil {
		return nil, err
	}

	cfg, err := s.loadConfigLocked()
	if err != nil {
		return nil, err
	}

	for index := range cfg.Scripts {
		if cfg.Scripts[index].ID == id {
			updated.ID = id
			cfg.Scripts[index] = updated
			return cfg.Scripts, s.saveConfigLocked(cfg)
		}
	}

	return nil, fmt.Errorf("no existe un script con id %q", id)
}

func (s *ConfigStore) DeleteScript(id string) ([]Script, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cfg, err := s.loadConfigLocked()
	if err != nil {
		return nil, err
	}

	for index := range cfg.Scripts {
		if cfg.Scripts[index].ID == id {
			cfg.Scripts = append(cfg.Scripts[:index], cfg.Scripts[index+1:]...)
			return cfg.Scripts, s.saveConfigLocked(cfg)
		}
	}

	return nil, fmt.Errorf("no existe un script con id %q", id)
}

func (s *ConfigStore) FindScript(id string) (Script, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cfg, err := s.loadConfigLocked()
	if err != nil {
		return Script{}, err
	}

	for _, script := range cfg.Scripts {
		if script.ID == id {
			return script, nil
		}
	}

	return Script{}, fmt.Errorf("no existe un script con id %q", id)
}

func (s *ConfigStore) loadConfigLocked() (*AppConfig, error) {
	if err := ensureConfigFile(s.path); err != nil {
		return nil, err
	}

	raw, err := os.ReadFile(s.path)
	if err != nil {
		return nil, fmt.Errorf("leyendo configuración: %w", err)
	}

	trimmed := strings.TrimSpace(string(raw))
	var config AppConfig

	if strings.HasPrefix(trimmed, "[") {
		var scripts []Script
		if err := json.Unmarshal([]byte(trimmed), &scripts); err != nil {
			return nil, fmt.Errorf("el archivo %s no contiene una lista JSON válida: %w", s.path, err)
		}
		config.HotReload = false
		config.Scripts = scripts
	} else {
		if err := json.Unmarshal([]byte(trimmed), &config); err != nil {
			return nil, fmt.Errorf("el archivo %s no contiene una configuración JSON válida: %w", s.path, err)
		}
	}

	for i := range config.Scripts {
		config.Scripts[i] = normalizeScript(config.Scripts[i])
	}

	return &config, nil
}

func (s *ConfigStore) saveConfigLocked(config *AppConfig) error {
	raw, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return fmt.Errorf("serializando configuración: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return fmt.Errorf("creando carpeta de configuración: %w", err)
	}

	if err := os.WriteFile(s.path, append(raw, '\n'), 0o644); err != nil {
		return fmt.Errorf("guardando configuración: %w", err)
	}

	return nil
}

func ensureConfigFile(path string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("revisando configuración: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("creando carpeta de configuración: %w", err)
	}

	raw, err := json.MarshalIndent(defaultAppConfig(), "", "  ")
	if err != nil {
		return fmt.Errorf("creando configuración inicial: %w", err)
	}

	if err := os.WriteFile(path, append(raw, '\n'), 0o644); err != nil {
		return fmt.Errorf("guardando configuración inicial: %w", err)
	}

	return nil
}

func defaultConfigPath() (string, error) {
	configRoot, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("detectando carpeta de configuración: %w", err)
	}

	return filepath.Join(configRoot, appConfigDirName, appConfigFileName), nil
}

func defaultAppConfig() AppConfig {
	return AppConfig{
		HotReload: false,
		Scripts:   defaultScripts(),
	}
}

func defaultScripts() []Script {
	return []Script{
		{
			ID:       "example",
			Name:     "Script de ejemplo",
			Path:     "/ruta/a/tu/script.sh",
			Args:     "",
			IsActive: false,
		},
	}
}

func ScriptCommand(path, args string) string {
	path = strings.TrimSpace(path)
	args = strings.TrimSpace(args)
	if args == "" {
		return path
	}
	return path + " " + args
}

func normalizeScript(script Script) Script {
	script.Name = strings.TrimSpace(script.Name)
	script.Path = strings.TrimSpace(script.Path)
	script.Args = strings.TrimSpace(script.Args)

	if script.Args != "" {
		return script
	}

	parts, err := splitShellWords(script.Path)
	if err != nil || len(parts) <= 1 {
		return script
	}

	if !looksLikeExecutablePath(parts[0]) {
		return script
	}

	script.Path = parts[0]
	script.Args = strings.Join(parts[1:], " ")
	return script
}

func looksLikeExecutablePath(token string) bool {
	token = strings.TrimSpace(token)
	if token == "" {
		return false
	}

	if strings.HasPrefix(token, "/") || strings.HasPrefix(token, "./") || strings.HasPrefix(token, "../") {
		return true
	}

	if strings.Contains(token, "/") {
		return true
	}

	switch strings.ToLower(filepath.Ext(token)) {
	case ".sh", ".py", ".rb", ".pl", ".js", ".mjs", ".cjs", ".bash", ".zsh", ".command":
		return true
	}

	return false
}

func validateScriptInput(input ScriptInput) (Script, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return Script{}, fmt.Errorf("el nombre del proceso es obligatorio")
	}

	path := strings.TrimSpace(input.Path)
	if path == "" {
		return Script{}, fmt.Errorf("la ruta del proceso es obligatoria")
	}

	args := strings.TrimSpace(input.Args)

	script := Script{
		Name:     name,
		Path:     path,
		Args:     args,
		IsActive: input.IsActive,
	}

	return normalizeScript(script), nil
}

func nextScriptID(scripts []Script, name string) string {
	base := slugify(name)
	if base == "" {
		base = "process"
	}

	used := make(map[string]bool, len(scripts))
	for _, script := range scripts {
		used[script.ID] = true
	}

	if !used[base] {
		return base
	}

	for suffix := 2; ; suffix++ {
		candidate := fmt.Sprintf("%s-%d", base, suffix)
		if !used[candidate] {
			return candidate
		}
	}
}

func slugify(value string) string {
	var builder strings.Builder
	lastDash := false

	for _, char := range strings.ToLower(value) {
		switch {
		case unicode.IsLetter(char) || unicode.IsDigit(char):
			builder.WriteRune(char)
			lastDash = false
		case !lastDash:
			builder.WriteRune('-')
			lastDash = true
		}
	}

	return strings.Trim(builder.String(), "-")
}
