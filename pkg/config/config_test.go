package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfigLoadSaveAndAddRoot(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load default: %v", err)
	}
	if len(cfg.Roots) != 0 || cfg.MaxDistance != 2 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}

	vault := filepath.Join(home, "vault")
	if err := os.MkdirAll(vault, 0755); err != nil {
		t.Fatal(err)
	}
	if err := cfg.AddRoot("~/vault"); err != nil {
		t.Fatalf("AddRoot tilde: %v", err)
	}
	// Duplicate root (different spelling) should not be appended twice.
	if err := cfg.AddRoot(vault); err != nil {
		t.Fatalf("AddRoot dup: %v", err)
	}
	if len(cfg.Roots) != 1 || cfg.Roots[0] != vault {
		t.Fatalf("expected deduplicated [%s], got %v", vault, cfg.Roots)
	}

	reloaded, err := Load()
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if len(reloaded.Roots) != 1 || reloaded.Roots[0] != vault {
		t.Fatalf("expected persisted root %s, got %v", vault, reloaded.Roots)
	}
}

func TestExpandTilde(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	if got := expandTilde("~"); got != home {
		t.Errorf("expandTilde(~) = %q, want %q", got, home)
	}
	if got := expandTilde("~/notes"); got != filepath.Join(home, "notes") {
		t.Errorf("expandTilde(~/notes) = %q", got)
	}
	if got := expandTilde("/abs/path"); got != "/abs/path" {
		t.Errorf("expandTilde(/abs/path) = %q", got)
	}
}
