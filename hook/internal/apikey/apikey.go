// Package apikey finds the Anthropic API key at the moment a hook needs it.
//
// The key is read at run time and never written anywhere. An earlier
// installer put it into the hook's command line in ./.claude/settings.json,
// which is the settings file most projects commit, so installing the hook in
// another repo could publish the key.
package apikey

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const name = "ANTHROPIC_API_KEY"

// File is where the key is read from when the environment lacks it:
// $XDG_CONFIG_HOME/capitulant/.env, else ~/.config/capitulant/.env.
func File() string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "capitulant", ".env")
}

// Lookup returns the key from the environment, else from File. source names
// where it came from, for messages; the key itself must never be printed.
func Lookup() (key, source string, err error) {
	if v := os.Getenv(name); v != "" {
		return v, "environment", nil
	}
	path := File()
	if path == "" {
		return "", "", errors.New(name + " not in the environment and no home directory for the key file")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", "", errors.New(name + " not in the environment and " + path + " is not readable")
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		line = strings.TrimPrefix(line, "export ")
		if v, ok := strings.CutPrefix(line, name+"="); ok {
			if v = strings.Trim(v, `"'`); v != "" {
				return v, path, nil
			}
		}
	}
	return "", "", errors.New(name + " not in the environment and no " + name + "= line in " + path)
}
