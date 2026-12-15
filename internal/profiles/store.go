// Package profiles owns profiles.json, the registry of Claude profiles: which
// exist, where each keeps its data (--user-data-dir) and its Claude Code
// config (CLAUDE_CONFIG_DIR), and a few tool-wide settings.
//
//	{
//	  "defaultProfile": "Main" | "None",
//	  "taskbar":        "separate" | "grouped",
//	  "generated":      "<timestamp>",
//	  "profiles": {
//	    "<Name>": { "dataDir": "...", "configDir": "...", "isDefault": false }
//	  }
//	}
//
// Profile order is kept (it is the tray's menu order), names are matched
// case-insensitively, and unknown top-level keys survive a load/save.
package profiles

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Taskbar modes.
const (
	TaskbarSeparate = "separate" // one taskbar button per profile
	TaskbarGrouped  = "grouped"  // every profile shares the stock Claude button
)

// NoDefault is the defaultProfile value meaning "no profile owns the stock paths".
const NoDefault = "None"

// Profile is one Claude account.
type Profile struct {
	Name      string `json:"-"`
	DataDir   string `json:"dataDir"`
	ConfigDir string `json:"configDir"`
	IsDefault bool   `json:"isDefault"`
}

// Store is the decoded profiles.json.
type Store struct {
	DefaultProfile string
	Taskbar        string
	Profiles       []Profile
	extra          map[string]json.RawMessage
}

// New returns an empty store with defaults.
func New() *Store {
	return &Store{DefaultProfile: NoDefault, Taskbar: TaskbarSeparate}
}

// Load reads path. A missing file gives an empty store, not an error.
func Load(path string) (*Store, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return New(), nil
	}
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

// Parse decodes profiles.json content. A UTF-8 BOM (written by Windows
// PowerShell) is accepted.
func Parse(data []byte) (*Store, error) {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	s := New()
	if len(bytes.TrimSpace(data)) == 0 {
		return s, nil
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, fmt.Errorf("profiles.json: %w", err)
	}
	for key, raw := range top {
		switch key {
		case "defaultProfile":
			_ = json.Unmarshal(raw, &s.DefaultProfile)
		case "taskbar":
			_ = json.Unmarshal(raw, &s.Taskbar)
		case "generated":
		case "profiles":
			list, err := decodeOrdered(raw)
			if err != nil {
				return nil, fmt.Errorf("profiles.json: profiles: %w", err)
			}
			s.Profiles = list
		default:
			if s.extra == nil {
				s.extra = map[string]json.RawMessage{}
			}
			s.extra[key] = raw
		}
	}
	if s.DefaultProfile == "" {
		s.DefaultProfile = NoDefault
	}
	if s.Taskbar != TaskbarGrouped {
		s.Taskbar = TaskbarSeparate
	}
	return s, nil
}

// decodeOrdered decodes the "profiles" object keeping key order.
func decodeOrdered(raw json.RawMessage) ([]Profile, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.New("expected an object")
	}
	var list []Profile
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, err
		}
		var p Profile
		if err := dec.Decode(&p); err != nil {
			return nil, err
		}
		p.Name = t.(string)
		list = append(list, p)
	}
	return list, nil
}

// Marshal encodes the store, profiles in order.
func (s *Store) Marshal() ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("{\n")
	writeKV := func(key string, value any, last bool) error {
		v, err := json.MarshalIndent(value, "  ", "  ")
		if err != nil {
			return err
		}
		k, _ := json.Marshal(key)
		fmt.Fprintf(&b, "  %s: %s", k, v)
		if !last {
			b.WriteString(",")
		}
		b.WriteString("\n")
		return nil
	}
	if err := writeKV("defaultProfile", s.DefaultProfile, false); err != nil {
		return nil, err
	}
	_ = writeKV("taskbar", s.Taskbar, false)
	_ = writeKV("generated", time.Now().Format("2006-01-02T15:04:05"), false)

	extraKeys := make([]string, 0, len(s.extra))
	for k := range s.extra {
		extraKeys = append(extraKeys, k)
	}
	sort.Strings(extraKeys)
	for _, k := range extraKeys {
		_ = writeKV(k, s.extra[k], false)
	}

	b.WriteString(`  "profiles": {`)
	for i, p := range s.Profiles {
		v, err := json.MarshalIndent(p, "    ", "  ")
		if err != nil {
			return nil, err
		}
		k, _ := json.Marshal(p.Name)
		sep := ","
		if i == len(s.Profiles)-1 {
			sep = ""
		}
		fmt.Fprintf(&b, "\n    %s: %s%s", k, v, sep)
	}
	if len(s.Profiles) > 0 {
		b.WriteString("\n  ")
	}
	b.WriteString("}\n}\n")
	return b.Bytes(), nil
}

// Save writes path atomically (temp file + rename).
func (s *Store) Save(path string) error {
	data, err := s.Marshal()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Find returns the profile named name (case-insensitive).
func (s *Store) Find(name string) (*Profile, bool) {
	for i := range s.Profiles {
		if strings.EqualFold(s.Profiles[i].Name, name) {
			return &s.Profiles[i], true
		}
	}
	return nil, false
}

// FindByDataDir returns the profile using dir as its data directory.
func (s *Store) FindByDataDir(dir string) (*Profile, bool) {
	for i := range s.Profiles {
		if SamePath(s.Profiles[i].DataDir, dir) {
			return &s.Profiles[i], true
		}
	}
	return nil, false
}

// Put adds p, or replaces the profile of the same name in place.
func (s *Store) Put(p Profile) {
	if existing, ok := s.Find(p.Name); ok {
		*existing = p
		return
	}
	s.Profiles = append(s.Profiles, p)
}

// Remove deletes the named profile; it reports whether one was removed.
func (s *Store) Remove(name string) (Profile, bool) {
	for i, p := range s.Profiles {
		if strings.EqualFold(p.Name, name) {
			s.Profiles = append(s.Profiles[:i], s.Profiles[i+1:]...)
			return p, true
		}
	}
	return Profile{}, false
}

// AppIDSuffix is the name part of the taskbar id Claude.Profile.<suffix>.
// It must stay stable: pinned taskbar buttons are keyed on it.
func AppIDSuffix(name string) string {
	var b strings.Builder
	for _, r := range name {
		if r < 128 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// AppID is the AppUserModelID a profile's window (and shortcuts) carry.
func AppID(name string) string { return "Claude.Profile." + AppIDSuffix(name) }

var validName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,39}$`)

// ValidateNewName returns why name cannot be used for a new profile, or nil.
func (s *Store) ValidateNewName(name string) error {
	if name == "" {
		return errors.New("the name is empty")
	}
	if !validName.MatchString(name) {
		return errors.New(`use 1-40 letters, digits, "-" or "_", starting with a letter or digit`)
	}
	for _, p := range s.Profiles {
		if strings.EqualFold(p.Name, name) {
			return fmt.Errorf("a profile named %q already exists", p.Name)
		}
		if strings.EqualFold(AppIDSuffix(p.Name), AppIDSuffix(name)) {
			return fmt.Errorf("%q would share a taskbar id with the existing profile %q", name, p.Name)
		}
	}
	return nil
}

// Paths are the per-user folders profiles are derived from.
type Paths struct {
	AppData     string // %APPDATA%
	UserProfile string // %USERPROFILE%
}

// StockDataDir is the data folder the normal Claude app uses.
func (p Paths) StockDataDir() string { return filepath.Join(p.AppData, "Claude") }

// Derived returns the conventional folders for an isolated profile.
//
// The data folder MUST sit directly under %APPDATA%: Claude's Cowork VM
// service looks for its image at %APPDATA%\<folder>\vm_bundles regardless of
// --user-data-dir, so a data folder anywhere else breaks Cowork.
func (p Paths) Derived(name string) Profile {
	return Profile{
		Name:      name,
		DataDir:   filepath.Join(p.AppData, "Claude-"+name),
		ConfigDir: filepath.Join(p.UserProfile, ".claude-"+strings.ToLower(name)),
	}
}

// Stock returns the profile bound to the stock paths (stock data folder and the
// default ~\.claude, so no config dir).
func (p Paths) Stock(name string) Profile {
	return Profile{Name: name, DataDir: p.StockDataDir(), IsDefault: true}
}

// SamePath compares Windows paths: case-insensitive, trailing separators and
// . / .. segments ignored.
func SamePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}
