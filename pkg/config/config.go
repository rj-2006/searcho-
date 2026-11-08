// Package config resolves Searcho's configuration: defaults overlaid by
// an optional JSON file, XDG-style under ~/.config/searcho/.
package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// Config is the on-disk configuration file's shape.
type Config struct {
	StoragePath string   `json:"storage_path"`
	Roots       []string `json:"roots"` // Obsidian vault, repos, etc.
	Fuzzy       bool     `json:"fuzzy_default"`
	MaxDistance int      `json:"max_fuzzy_distance"`
}

// Paths returns the config file and default db locations (XDG-ish).
func Paths() (configPath, storagePath string) {
	home, _ := os.UserHomeDir()
	base := filepath.Join(home, ".config", "searcho")
	return filepath.Join(base, "config.json"), filepath.Join(base, "searcho.db")
}

// Default returns the built-in defaults.
func Default() *Config {
	_, storagePath := Paths()
	return &Config{
		StoragePath: storagePath,
		Roots:       []string{},
		Fuzzy:       false,
		MaxDistance: 2,
	}
}

// expandTilde turns a leading "~" (unexpanded by the OS inside config
// files) into the real home directory, so hand-written roots like
// "~/vault" resolve to an absolute path.
func expandTilde(p string) string {
	if p == "~" {
		home, _ := os.UserHomeDir()
		return home
	}
	if home, err := os.UserHomeDir(); err == nil {
		if strings.HasPrefix(p, "~/") {
			return filepath.Join(home, p[2:])
		}
		if strings.HasPrefix(p, "~\\") {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

// Load reads the config file if present, overlaying it onto defaults.
// A missing file is not an error — personal tool, sane defaults.
func Load() (*Config, error) {
	configPath, _ := Paths()
	cfg := Default()

	data, err := os.ReadFile(configPath)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return nil, err
	}
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, err
	}

	// Basic post-load normalization: tilde expansion + absolute paths make
	// reconcile and future fsnotify watches unambiguous.
	for i, r := range cfg.Roots {
		cfg.Roots[i] = expandTilde(r)
		if abs, err := filepath.Abs(cfg.Roots[i]); err == nil {
			cfg.Roots[i] = abs
		}
	}
	cfg.StoragePath = expandTilde(cfg.StoragePath)
	if abs, err := filepath.Abs(cfg.StoragePath); err == nil {
		cfg.StoragePath = abs
	}
	return cfg, nil
}

// AddRoot appends a root (deduplicated) and saves the config file.
func (c *Config) AddRoot(root string) error {
	root = expandTilde(root)
	root, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	for _, existing := range c.Roots {
		if existing == root {
			return nil
		}
	}
	c.Roots = append(c.Roots, root)
	return c.Save()
}

// Save writes the config back, creating the directory if needed.
func (c *Config) Save() error {
	configPath, _ := Paths()
	if err := os.MkdirAll(filepath.Dir(configPath), 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(configPath, data, 0644)
}

// EnsureStorageDir creates the storage directory up front.
func (c *Config) EnsureStorageDir() error {
	return os.MkdirAll(filepath.Dir(c.StoragePath), 0755)
}
