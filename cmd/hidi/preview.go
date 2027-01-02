package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/gethiox/HIDI/internal/config"
	"github.com/gethiox/HIDI/internal/ipc"
)

// previews holds the profiles that were changed in the window and not saved.
// Each takes the place of its file until it is saved or taken back, its file
// is deleted, or HIDI ends: windows come and go meanwhile, and a new one is
// told of them by [previews.unsaved]. Whatever else happens to the file
// waits until then.
type previews struct {
	mu sync.Mutex
	// profiles are the profiles as they are on disk, also those that are
	// not enabled; files with mistakes are missing.
	profiles []*config.Profile
	changed  map[string]*changedProfile // by the file they stand in for
	// load, if set, reads the profiles from disk, for a file that was made
	// since they were read last.
	load func() []*config.Profile
	// use, if set, is given the profiles to use whenever they change,
	// while the lock is held: a change from the window and a load of the
	// directory, which come from two goroutines, reach it in the order
	// they were worked out in, and the last one counts.
	use func([]*config.Profile)
}

// changedProfile is a profile with changes that are not saved.
type changedProfile struct {
	text    string
	profile *config.Profile
	// from is the content of the file when the changes began.
	from [sha256.Size]byte
}

// set makes text stand in for a profile file, or ends that when text is
// empty or what the file says already. It returns the profiles to use. Text
// that is no profile, or a file that is none of the profiles, is refused.
func (p *previews) set(file, text string) ([]*config.Profile, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if text == "" {
		delete(p.changed, file)
		return p.effective(), nil
	}
	profile, err := config.Parse([]byte(text))
	if err != nil {
		return nil, err
	}
	on, was := p.loadedFrom(file), p.changed[file]
	if on < 0 && was == nil && p.load != nil {
		p.profiles = p.load()
		on = p.loadedFrom(file)
	}
	// It stands in for the file in every way: where it is from, and whose
	// it is.
	profile.Source = file
	switch {
	case on >= 0:
		profile.Kind = p.profiles[on].Kind
	case was != nil:
		profile.Kind = was.profile.Kind // the file has mistakes now
	default:
		return nil, fmt.Errorf("%s is not one of the profiles", file)
	}
	disk, err := os.ReadFile(file)
	if err == nil && bytes.Equal(disk, []byte(text)) {
		// Saved, and maybe not read from the disk yet.
		if on >= 0 {
			p.profiles = slices.Clone(p.profiles)
			p.profiles[on] = profile
		} else {
			p.profiles = with(p.profiles, profile)
		}
		delete(p.changed, file)
		return p.effective(), nil
	}
	if p.changed == nil {
		p.changed = map[string]*changedProfile{}
	}
	now := &changedProfile{text: text, profile: profile}
	switch {
	case was != nil:
		now.from = was.from
	case err == nil:
		now.from = sha256.Sum256(disk)
	}
	p.changed[file] = now
	return p.effective(), nil
}

// loaded takes in the profiles as they are on disk now and returns those
// to use. What was changed and is on disk now was saved; where the file is
// gone, there is nothing left to change.
func (p *previews) loaded(profiles []*config.Profile) []*config.Profile {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.profiles = profiles
	for file, c := range p.changed {
		if on := p.loadedFrom(file); on >= 0 {
			if profiles[on].Digest == c.profile.Digest {
				delete(p.changed, file)
			}
		} else if _, err := os.Stat(file); errors.Is(err, fs.ErrNotExist) {
			delete(p.changed, file)
		}
	}
	return p.effective()
}

// unsaved returns the changes that are not saved, by file.
func (p *previews) unsaved() []ipc.UnsavedProfile {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []ipc.UnsavedProfile
	for _, file := range slices.Sorted(maps.Keys(p.changed)) {
		c := p.changed[file]
		disk, err := os.ReadFile(file)
		out = append(out, ipc.UnsavedProfile{File: file, Text: c.text, FileChanged: err != nil || sha256.Sum256(disk) != c.from})
	}
	return out
}

// loadedFrom returns where the profile of a file is among those loaded, or
// -1.
func (p *previews) loadedFrom(file string) int {
	return slices.IndexFunc(p.profiles, func(on *config.Profile) bool { return on.Source == file })
}

// with returns the profiles and one more in its place among those of its
// directory, by the name of its file, as they are loaded: of two that fit a
// device equally the later is used.
func with(profiles []*config.Profile, one *config.Profile) []*config.Profile {
	at := len(profiles)
	for i, p := range profiles {
		if filepath.Dir(p.Source) == filepath.Dir(one.Source) && p.Source > one.Source {
			at = i
			break
		}
	}
	return slices.Insert(slices.Clone(profiles), at, one)
}

// effective returns the profiles that are enabled, the changed ones in the
// places of their files, and gives them to use. The caller holds p.mu.
func (p *previews) effective() []*config.Profile {
	out := slices.Clone(p.profiles)
	for i, on := range out {
		if c := p.changed[on.Source]; c != nil {
			out[i] = c.profile
		}
	}
	for _, file := range slices.Sorted(maps.Keys(p.changed)) {
		if p.loadedFrom(file) < 0 {
			out = with(out, p.changed[file].profile)
		}
	}
	out = config.Enabled(out)
	if p.use != nil {
		p.use(out)
	}
	return out
}
