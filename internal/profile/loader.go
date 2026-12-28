package profile

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/vncsna/open-voice-tutor/profiles"
)

// DefaultDir returns the per-user profile directory:
// $XDG_CONFIG_HOME/voice-tutor/profiles or ~/.config/voice-tutor/profiles.
func DefaultDir() string {
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "voice-tutor", "profiles")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".config", "voice-tutor", "profiles")
	}
	return filepath.Join(".config", "voice-tutor", "profiles")
}

// Summary describes a profile for --list-profiles.
type Summary struct {
	ID          string
	Name        string
	Description string
	Source      string
}

// Loader resolves profiles from a user directory, direct file paths, and the
// built-in embedded profiles.
type Loader struct {
	// Dir is the user profile directory. Empty uses DefaultDir(); a
	// non-existent directory is not an error.
	Dir string

	// Builtin is the embedded profile filesystem. Nil uses profiles.Builtin.
	Builtin fs.FS
}

// NewLoader creates a Loader for dir. Pass an empty dir to use DefaultDir.
func NewLoader(dir string) *Loader {
	return &Loader{Dir: dir, Builtin: profiles.Builtin}
}

// Resolve loads a profile by name or file path.
//
// Resolution order:
//  1. If nameOrPath is an existing file, or looks like a path/filename with a
//     config extension, load it directly.
//  2. Look for <name>.json, <name>.yaml, <name>.yml in the user profile dir.
//  3. Look for the same names in the embedded built-in profiles.
func (l *Loader) Resolve(nameOrPath string) (Profile, error) {
	nameOrPath = strings.TrimSpace(nameOrPath)
	if nameOrPath == "" {
		nameOrPath = DefaultID
	}

	if direct, id, ok := directProfilePath(nameOrPath); ok {
		return l.loadFile(direct, id)
	}

	if strings.ContainsAny(nameOrPath, `/\`) || nameOrPath == "." || nameOrPath == ".." {
		return Profile{}, fmt.Errorf("invalid profile name %q", nameOrPath)
	}

	exts := []string{".json", ".yaml", ".yml"}
	dir := l.Dir
	if dir == "" {
		dir = DefaultDir()
	}
	for _, ext := range exts {
		path := filepath.Join(dir, nameOrPath+ext)
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return l.loadFile(path, nameOrPath)
		}
	}

	builtinFS := l.Builtin
	if builtinFS == nil {
		builtinFS = profiles.Builtin
	}
	for _, ext := range exts {
		name := nameOrPath + ext
		if _, err := fs.Stat(builtinFS, name); err == nil {
			return l.loadFSFile(builtinFS, name, nameOrPath)
		}
	}

	available := l.builtinIDs(builtinFS)
	msg := fmt.Sprintf("profile %q not found in %s", nameOrPath, dir)
	if len(available) > 0 {
		msg += fmt.Sprintf(" or built-in profiles (%s)", strings.Join(available, ", "))
	}
	return Profile{}, errors.New(msg)
}

// List returns built-in and user profiles, with user profiles overriding
// built-ins that share the same ID. Invalid files are skipped.
func (l *Loader) List() []Summary {
	byID := make(map[string]Summary)

	builtinFS := l.Builtin
	if builtinFS == nil {
		builtinFS = profiles.Builtin
	}
	for _, id := range l.builtinIDs(builtinFS) {
		p, err := l.loadFSFile(builtinFS, id+".json", id)
		if err != nil {
			continue
		}
		byID[id] = Summary{ID: id, Name: p.DisplayName(), Description: p.Description, Source: "built-in"}
	}

	dir := l.Dir
	if dir == "" {
		dir = DefaultDir()
	}
	entries, err := os.ReadDir(dir)
	if err == nil {
		// ReadDir returns entries sorted by filename, so .json wins over
		// .yaml/.yml for the same ID, matching Resolve's search order.
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			ext := strings.ToLower(filepath.Ext(entry.Name()))
			if ext != ".json" && ext != ".yaml" && ext != ".yml" {
				continue
			}
			id := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
			if _, exists := byID[id]; exists && byID[id].Source != "built-in" {
				continue
			}
			p, err := l.loadFile(filepath.Join(dir, entry.Name()), id)
			if err != nil {
				continue
			}
			byID[id] = Summary{ID: id, Name: p.DisplayName(), Description: p.Description, Source: p.Source}
		}
	}

	out := make([]Summary, 0, len(byID))
	for _, s := range byID {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ID == out[j].ID {
			return false
		}
		if out[i].ID == DefaultID {
			return true
		}
		if out[j].ID == DefaultID {
			return false
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (l *Loader) builtinIDs(builtinFS fs.FS) []string {
	entries, err := fs.ReadDir(builtinFS, ".")
	if err != nil {
		return nil
	}
	var ids []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.EqualFold(filepath.Ext(name), ".json") {
			ids = append(ids, strings.TrimSuffix(name, filepath.Ext(name)))
		}
	}
	sort.Strings(ids)
	return ids
}

// directProfilePath decides whether the argument names a file to load
// directly. It returns the path and a fallback ID derived from its base name.
func directProfilePath(arg string) (path, id string, ok bool) {
	ext := strings.ToLower(filepath.Ext(arg))
	hasConfigExt := ext == ".json" || ext == ".yaml" || ext == ".yml"
	if info, err := os.Stat(arg); err == nil && !info.IsDir() {
		return arg, profileIDFromPath(arg), true
	}
	if hasConfigExt || strings.ContainsRune(arg, os.PathSeparator) || strings.ContainsRune(arg, '/') {
		return arg, profileIDFromPath(arg), true
	}
	return "", "", false
}

func profileIDFromPath(path string) string {
	base := filepath.Base(path)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

func (l *Loader) loadFile(path, id string) (Profile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Profile{}, fmt.Errorf("read profile %s: %w", path, err)
	}
	p, err := decodeProfile(data, filepath.Ext(path), id)
	if err != nil {
		return Profile{}, fmt.Errorf("parse profile %s: %w", path, err)
	}
	p.ID = id
	p.Source = path
	return finish(p)
}

func (l *Loader) loadFSFile(fsys fs.FS, name, id string) (Profile, error) {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return Profile{}, fmt.Errorf("read built-in profile %s: %w", name, err)
	}
	p, err := decodeProfile(data, filepath.Ext(name), id)
	if err != nil {
		return Profile{}, fmt.Errorf("parse built-in profile %s: %w", name, err)
	}
	p.ID = id
	p.Source = "built-in"
	return finish(p)
}

func finish(p Profile) (Profile, error) {
	if strings.TrimSpace(p.Name) == "" {
		p.Name = p.ID
	}
	p.Normalize()
	if err := p.Validate(); err != nil {
		return Profile{}, fmt.Errorf("profile %s: %w", p.ID, err)
	}
	return p, nil
}

func decodeProfile(data []byte, ext, id string) (Profile, error) {
	// Capture is enabled unless the profile explicitly opts out.
	p := Profile{CaptureScreen: true}
	switch strings.ToLower(ext) {
	case ".json":
		if err := json.Unmarshal(data, &p); err != nil {
			return Profile{}, err
		}
	case ".yaml", ".yml":
		if err := yaml.Unmarshal(data, &p); err != nil {
			return Profile{}, err
		}
	default:
		// YAML is a superset of JSON, so it handles unknown extensions.
		if err := yaml.Unmarshal(data, &p); err != nil {
			return Profile{}, err
		}
	}
	if strings.TrimSpace(p.Name) == "" {
		p.Name = id
	}
	return p, nil
}
