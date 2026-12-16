package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/justinstimatze/capitulant/hook/internal/apikey"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// hookWiring is deliberately project-local only, and goes into
// ./.claude/settings.local.json: Claude Code reads it like settings.json but
// it is the per-user file projects keep out of git. This is an untested v0
// running an unvalidated classifier that fires notify-send on every session,
// so wiring it into every project globally would be a much bigger blast
// radius than this prototype has earned.
//
// No key goes into the command. stop and stop-worker look the key up when
// they run (internal/apikey): the environment first, then
// ~/.config/capitulant/.env. An earlier version baked the key into the
// command in ./.claude/settings.json, the file most projects commit.
func hookWiring(exe string) []struct{ Event, Command string } {
	return []struct{ Event, Command string }{
		{"Stop", exe + " stop"},
		{"UserPromptSubmit", exe + " inject"},
	}
}

func cmdInstall(args []string) {
	fl := flag.NewFlagSet("install", flag.ContinueOnError)
	fl.SetOutput(os.Stderr)
	write := fl.Bool("write", false, "apply the change to ./.claude/settings.local.json instead of printing it")
	if err := fl.Parse(args); err != nil {
		os.Exit(2)
	}

	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "capitulant-hook install: cannot find own path: %s\n", err)
		os.Exit(1)
	}
	if abs, err := filepath.Abs(exe); err == nil {
		exe = abs
	}

	path, err := settingsPath()
	if err != nil {
		fmt.Fprintf(os.Stderr, "capitulant-hook install: %s\n", err)
		os.Exit(1)
	}
	shared, _ := sharedSettingsPath()

	_, keySource, keyErr := apikey.Lookup()

	if !*write {
		fmt.Printf("target: %s (project-local, kept out of git; no global install option)\n\n", path)
		fmt.Println("capitulant-hook install --write would merge these hooks:")
		for _, h := range hookWiring(exe) {
			fmt.Printf("  %-18s  %s\n", h.Event, h.Command)
		}
		printKeyStatus(keySource, keyErr)
		fmt.Printf("Any capitulant hooks in %s (where older versions wrote them, key included) are moved out.\n", shared)
		fmt.Println("Re-run with --write to apply (each file is backed up first).")
		return
	}

	changed, backup, err := mergeSettings(path, exe)
	if err != nil {
		fmt.Fprintf(os.Stderr, "capitulant-hook install: %s\n", err)
		os.Exit(1)
	}
	if backup != "" {
		fmt.Printf("backup: %s\n", backup)
	}
	if changed == 0 {
		fmt.Printf("%s: already wired, nothing to do\n", path)
	} else {
		fmt.Printf("%s: %d hook(s) added\n", path, changed)
	}
	if shared != "" {
		removed, sharedBackup, err := unmergeSettings(shared)
		switch {
		case err != nil:
			fmt.Fprintf(os.Stderr, "capitulant-hook install: could not clean %s: %s\n", shared, err)
		case removed > 0:
			fmt.Printf("%s: %d old capitulant hook(s) removed (backup %s). If an old one carried your key and the file was ever committed, rotate the key.\n", shared, removed, sharedBackup)
		case sharedBackup != "":
			os.Remove(sharedBackup) // nothing was ours; don't leave a copy behind
		}
	}
	printKeyStatus(keySource, keyErr)
	fmt.Println("\nHooks load at session start -- restart Claude Code in this project to pick them up.")
}

// printKeyStatus says where stop will find the key, never the key itself.
func printKeyStatus(source string, err error) {
	if err != nil {
		fmt.Printf("\nNo API key found yet (%s).\nPut ANTHROPIC_API_KEY=... in %s (mode 600) or the environment Claude Code runs in; until then stop logs and skips.\n", err, apikey.File())
		return
	}
	fmt.Printf("\nAPI key found (%s); stop reads it there each time it runs.\n", source)
}

func cmdUninstall(args []string) {
	fl := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	fl.SetOutput(os.Stderr)
	if err := fl.Parse(args); err != nil {
		os.Exit(2)
	}

	local, err := settingsPath()
	if err != nil {
		fmt.Fprintf(os.Stderr, "capitulant-hook uninstall: %s\n", err)
		os.Exit(1)
	}
	shared, _ := sharedSettingsPath()
	for _, path := range []string{local, shared} {
		removed, backup, err := unmergeSettings(path)
		if err != nil {
			fmt.Fprintf(os.Stderr, "capitulant-hook uninstall: %s\n", err)
			os.Exit(1)
		}
		if removed == 0 {
			if backup != "" {
				os.Remove(backup) // nothing was ours; don't leave a copy behind
			}
			continue
		}
		fmt.Printf("%s: %d hook(s) removed (backup %s)\n", path, removed, backup)
	}
}

func settingsPath() (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return filepath.Join(cwd, ".claude", "settings.local.json"), nil
}

// sharedSettingsPath is ./.claude/settings.json, where versions before
// settings.local.json wrote the hooks.
func sharedSettingsPath() (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return filepath.Join(cwd, ".claude", "settings.json"), nil
}

func mergeSettings(path, exe string) (added int, backup string, err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return 0, "", err
	}

	var mode os.FileMode = 0o600
	var settings map[string]any

	data, readErr := os.ReadFile(path)
	switch {
	case readErr == nil:
		if info, statErr := os.Stat(path); statErr == nil {
			mode = info.Mode().Perm()
		}
		backup = path + ".capitulant-backup-" + time.Now().Format("20060102-150405")
		if err := os.WriteFile(backup, data, mode); err != nil {
			return 0, "", fmt.Errorf("backup: %w", err)
		}
		if err := json.Unmarshal(data, &settings); err != nil {
			return 0, backup, fmt.Errorf("%s is not valid JSON: %w", path, err)
		}
	case errors.Is(readErr, os.ErrNotExist):
		settings = map[string]any{}
	default:
		return 0, "", readErr
	}
	if settings == nil {
		settings = map[string]any{}
	}

	hooks, _ := settings["hooks"].(map[string]any)
	if hooks == nil {
		hooks = map[string]any{}
	}
	for _, h := range hookWiring(exe) {
		if addHook(hooks, h.Event, h.Command) {
			added++
		}
	}
	settings["hooks"] = hooks

	out, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return 0, backup, err
	}
	return added, backup, os.WriteFile(path, append(out, '\n'), mode)
}

// addHook wires one event -> command. If an existing capitulant entry
// for the same subcommand (stop/inject) is already present, its command
// string is replaced in place rather than appended alongside, so a
// reinstall from a new binary path, or over an older command that carried
// an ANTHROPIC_API_KEY=... prefix, leaves one hook rather than two. Returns whether
// anything changed (added or replaced).
func addHook(hooks map[string]any, event, cmd string) bool {
	newSub, _ := capitulantSubcommand(cmd)

	existing, _ := hooks[event].([]any)
	for _, entry := range existing {
		em, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		inner, _ := em["hooks"].([]any)
		for _, h := range inner {
			hm, ok := h.(map[string]any)
			if !ok {
				continue
			}
			c, _ := hm["command"].(string)
			if c == cmd {
				return false
			}
			if sub, ok := capitulantSubcommand(c); ok && newSub != "" && sub == newSub {
				hm["command"] = cmd
				return true
			}
		}
	}
	hooks[event] = append(existing, map[string]any{
		"matcher": "",
		"hooks": []any{
			map[string]any{"type": "command", "command": cmd},
		},
	})
	return true
}

func unmergeSettings(path string) (removed int, backup string, err error) {
	data, readErr := os.ReadFile(path)
	if errors.Is(readErr, os.ErrNotExist) {
		return 0, "", nil
	}
	if readErr != nil {
		return 0, "", readErr
	}

	var mode os.FileMode = 0o600
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}

	var settings map[string]any
	if err := json.Unmarshal(data, &settings); err != nil {
		return 0, "", fmt.Errorf("%s is not valid JSON: %w", path, err)
	}

	backup = path + ".capitulant-backup-" + time.Now().Format("20060102-150405")
	if err := os.WriteFile(backup, data, mode); err != nil {
		return 0, "", fmt.Errorf("backup: %w", err)
	}

	hooks, _ := settings["hooks"].(map[string]any)
	for event, val := range hooks {
		list, ok := val.([]any)
		if !ok {
			continue
		}
		kept := make([]any, 0, len(list))
		for _, entry := range list {
			em, ok := entry.(map[string]any)
			if !ok {
				kept = append(kept, entry)
				continue
			}
			inner, _ := em["hooks"].([]any)
			keptInner := make([]any, 0, len(inner))
			for _, h := range inner {
				hm, ok := h.(map[string]any)
				if !ok {
					keptInner = append(keptInner, h)
					continue
				}
				if c, _ := hm["command"].(string); isCapitulantCmd(c) {
					removed++
					continue
				}
				keptInner = append(keptInner, h)
			}
			if len(keptInner) == 0 {
				continue
			}
			em["hooks"] = keptInner
			kept = append(kept, em)
		}
		if len(kept) == 0 {
			delete(hooks, event)
		} else {
			hooks[event] = kept
		}
	}
	if len(hooks) == 0 {
		delete(settings, "hooks")
	} else {
		settings["hooks"] = hooks
	}

	out, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return removed, backup, err
	}
	return removed, backup, os.WriteFile(path, append(out, '\n'), mode)
}

// capitulantSubcommand returns the capitulant-hook subcommand a hook
// command string invokes ("stop", "inject", ...), skipping any leading
// KEY=VALUE shell assignments -- stop commands written by older versions
// carry a leading ANTHROPIC_API_KEY=.... ok is false if cmd
// doesn't invoke this project's own binary at all.
func capitulantSubcommand(cmd string) (subcmd string, ok bool) {
	fields := strings.Fields(cmd)
	i := 0
	for i < len(fields) && isShellAssignment(fields[i]) {
		i++
	}
	if len(fields) < i+2 || filepath.Base(fields[i]) != "capitulant-hook" {
		return "", false
	}
	return fields[i+1], true
}

// isShellAssignment reports whether field has the shape NAME=... with a
// valid shell identifier for NAME (letters, digits, underscore; not
// starting with a digit) -- the shape older versions' ANTHROPIC_API_KEY=...
// prefix took.
func isShellAssignment(field string) bool {
	eq := strings.IndexByte(field, '=')
	if eq <= 0 {
		return false
	}
	for i := 0; i < eq; i++ {
		c := field[i]
		switch {
		case c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z'):
		case c >= '0' && c <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}

func isCapitulantCmd(cmd string) bool {
	switch sub, ok := capitulantSubcommand(cmd); {
	case !ok:
		return false
	case sub == "stop" || sub == "inject":
		return true
	default:
		return false
	}
}
