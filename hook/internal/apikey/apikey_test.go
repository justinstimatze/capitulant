package apikey

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnvironmentWins(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv(name, "from-env")
	if k, src, err := Lookup(); err != nil || k != "from-env" || src != "environment" {
		t.Fatalf("got %q %q %v", k, src, err)
	}
}

func TestFileFallback(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv(name, "")
	if _, _, err := Lookup(); err == nil {
		t.Fatal("no env and no file must be an error")
	}
	p := filepath.Join(dir, "capitulant", ".env")
	os.MkdirAll(filepath.Dir(p), 0o700)
	os.WriteFile(p, []byte("# comment\nexport ANTHROPIC_API_KEY='from-file'\n"), 0o600)
	if k, src, err := Lookup(); err != nil || k != "from-file" || src != p {
		t.Fatalf("got %q %q %v", k, src, err)
	}
}
