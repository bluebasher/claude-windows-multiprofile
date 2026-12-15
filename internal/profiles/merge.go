package profiles

import (
	"fmt"
	"strings"
)

// MergeOptions is what `setup` asks for.
type MergeOptions struct {
	// Names to create or refresh. Empty: the profiles already in the store,
	// or just "Main" on a first install.
	Names []string
	// DefaultProfile names the profile bound to the stock paths. "" keeps the
	// stored choice (or "Main" on a first install with no Names); "None"
	// isolates every profile.
	DefaultProfile string
	// Per-profile folder overrides, keyed by name (case-insensitive).
	DataDirs, ConfigDirs map[string]string
}

// Merge applies o to the store. It never forgets a profile: profiles that are
// not named are kept as they are, and a named profile that already exists keeps
// its recorded folders unless overridden. It returns one line per decision.
func (s *Store) Merge(paths Paths, o MergeOptions) ([]string, error) {
	fresh := len(s.Profiles) == 0
	names := o.Names
	if len(names) == 0 {
		for _, p := range s.Profiles {
			names = append(names, p.Name)
		}
	}
	if len(names) == 0 {
		names = []string{"Main"}
		if o.DefaultProfile == "" {
			o.DefaultProfile = "Main"
		}
	}

	def := o.DefaultProfile
	if def == "" {
		def = s.DefaultProfile
	}
	if def == "" {
		def = NoDefault
	}
	if !strings.EqualFold(def, NoDefault) {
		resolved := ""
		for _, n := range names {
			if strings.EqualFold(n, def) {
				resolved = n
			}
		}
		if p, ok := s.Find(def); ok && resolved == "" {
			resolved = p.Name
		}
		if resolved == "" {
			return nil, fmt.Errorf("default profile %q is not one of the profiles (%s)", def, strings.Join(names, ", "))
		}
		def = resolved
	} else {
		def = NoDefault
	}

	var notes []string
	// Only one profile may own the stock paths: if the default moved,
	// re-isolate the previous owner (it keeps its name).
	for i, p := range s.Profiles {
		if p.IsDefault && !strings.EqualFold(p.Name, def) {
			s.Profiles[i] = paths.Derived(p.Name)
			notes = append(notes, fmt.Sprintf("[%s] no longer owns the stock login; it now uses %s", p.Name, s.Profiles[i].DataDir))
		}
	}

	for _, name := range names {
		var p Profile
		existing, exists := s.Find(name)
		switch {
		case strings.EqualFold(name, def):
			p = paths.Stock(name)
			notes = append(notes, fmt.Sprintf("[%s] uses the stock login at %s", name, p.DataDir))
		case exists && !existing.IsDefault:
			p = *existing
			notes = append(notes, fmt.Sprintf("[%s] existing profile at %s", p.Name, p.DataDir))
		default:
			if err := s.ValidateNewName(name); err != nil && !exists {
				return nil, fmt.Errorf("profile %q: %w", name, err)
			}
			p = paths.Derived(name)
			notes = append(notes, fmt.Sprintf("[%s] isolated profile at %s", name, p.DataDir))
		}
		if dir := lookup(o.DataDirs, name); dir != "" {
			p.DataDir = dir
			notes = append(notes, fmt.Sprintf("[%s] data folder set to %s", p.Name, dir))
		}
		if dir := lookup(o.ConfigDirs, name); dir != "" {
			p.ConfigDir = dir
			notes = append(notes, fmt.Sprintf("[%s] Claude Code config set to %s", p.Name, dir))
		}
		s.Put(p)
	}
	s.DefaultProfile = def
	if fresh && s.Taskbar == "" {
		s.Taskbar = TaskbarSeparate
	}
	return notes, nil
}

func lookup(m map[string]string, name string) string {
	for k, v := range m {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return ""
}
