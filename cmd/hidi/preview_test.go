package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/gethiox/HIDI/internal/config"
)

// plain is a profile that gives the key A a note.
func plain(name, note string) string {
	return fmt.Sprintf("schema = 1\nname = %q\n[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = %q\n", name, note)
}

// shelf is a directory of profiles, and what HIDI makes of it.
type shelf struct {
	t    *testing.T
	dir  string
	p    *previews
	used [][]*config.Profile
}

// newShelf has the profiles A, B and C in files of these names.
func newShelf(t *testing.T) *shelf {
	s := &shelf{t: t, dir: t.TempDir(), p: &previews{}}
	for _, name := range []string{"A", "B", "C"} {
		s.write(name, plain(name, "C3"))
	}
	s.p.profiles, s.p.load = s.load(), s.load
	s.p.use = func(profiles []*config.Profile) { s.used = append(s.used, profiles) }
	return s
}

func (s *shelf) load() []*config.Profile {
	all, _ := config.LoadKinds(filepath.Join(s.dir, "none"), s.dir)
	return all
}

func (s *shelf) file(name string) string { return filepath.Join(s.dir, strings.ToLower(name)+".toml") }

func (s *shelf) write(name, text string) {
	s.t.Helper()
	if err := os.WriteFile(s.file(name), []byte(text), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

// change does what the window does when something is changed.
func (s *shelf) change(name, text string) {
	s.t.Helper()
	if _, err := s.p.set(s.file(name), text); err != nil {
		s.t.Fatal(err)
	}
}

// look does what HIDI does when a file changed.
func (s *shelf) look() { s.p.loaded(s.load()) }

// expect checks which profiles are in use, in their order, and which are
// unsaved, those begun on another file marked with a star.
func (s *shelf) expect(when, used, unsaved string) {
	s.t.Helper()
	var names, waiting []string
	for _, p := range s.used[len(s.used)-1] {
		names = append(names, p.Name)
		if p.Kind != config.KindUser || p.Source != s.file(p.Name[:1]) {
			s.t.Errorf("%s: %s is of kind %q from %s", when, p.Name, p.Kind, p.Source)
		}
	}
	for _, u := range s.p.unsaved() {
		p, err := config.Parse([]byte(u.Text))
		if err != nil {
			s.t.Errorf("%s: %v", when, err)
			continue
		}
		name := p.Name
		if u.FileChanged {
			name += "*"
		}
		waiting = append(waiting, name)
	}
	if got := strings.Join(names, ","); got != used {
		s.t.Errorf("%s: in use are %s, want %s", when, got, used)
	}
	if got := strings.Join(waiting, ","); got != unsaved {
		s.t.Errorf("%s: unsaved are %q, want %q", when, got, unsaved)
	}
}

// What is changed in the window is in use, and HIDI's to keep, until it is
// saved or taken back.
func TestUnsavedProfiles(t *testing.T) {
	s := newShelf(t)
	s.change("B", plain("B1", "D3"))
	s.expect("changed", "A,B1,C", "B1")
	s.look()
	s.expect("after a look at the files", "A,B1,C", "B1")
	s.change("B", plain("B2", "E3"))
	s.change("A", plain("A1", "E3"))
	s.expect("changed again, and another", "A1,B2,C", "A1,B2")
	s.write("C", plain("C1", "F3"))
	s.look()
	s.expect("another file changed", "A1,B2,C1", "A1,B2")
	s.change("A", "")
	s.expect("taken back", "A,B2,C1", "B2")
	s.write("B", plain("B2", "E3"))
	s.look()
	s.expect("saved", "A,B2,C1", "")
	s.write("B", plain("B3", "E3"))
	s.look()
	s.expect("changed by somebody else after that", "A,B3,C1", "")
}

// Text that is no profile, and a file that is none, change nothing.
func TestUnsavedProfileRefused(t *testing.T) {
	s := newShelf(t)
	s.change("A", plain("A1", "D3"))
	if _, err := s.p.set(s.file("A"), "name = "); err == nil {
		t.Error("text that is no profile was taken")
	}
	if _, err := s.p.set(s.file("Z"), plain("Z", "D3")); err == nil {
		t.Error("a file that is no profile was taken")
	}
	s.expect("after both", "A1,B,C", "A1")
}

// Whatever somebody else does to the file, short of deleting it, waits until
// the change is saved or taken back.
func TestUnsavedProfileAndItsFile(t *testing.T) {
	s := newShelf(t)
	s.change("B", plain("B1", "D3"))
	s.write("B", plain("B9", "G3"))
	s.look()
	s.expect("the file changed", "A,B1,C", "B1*")
	s.change("B", plain("B2", "D3"))
	s.expect("the file changed, then the profile", "A,B2,C", "B2*")
	s.write("B", "this is no profile")
	s.look()
	s.expect("the file is broken", "A,B2,C", "B2*")
	s.change("B", plain("B3", "D3"))
	s.expect("changed while the file is broken", "A,B3,C", "B3*")
	s.write("B", "enabled = false\n"+plain("B9", "G3"))
	s.look()
	s.expect("the file is turned off", "A,B3,C", "B3*")
	s.write("B", plain("B", "C3"))
	s.look()
	s.expect("the file is as it was", "A,B3,C", "B3")
	s.write("B", plain("B9", "G3"))
	s.look()
	s.change("B", "")
	s.expect("taken back", "A,B9,C", "")
	s.change("B", plain("B4", "D3"))
	s.expect("begun again on the new file", "A,B4,C", "B4")
	if err := os.Remove(s.file("B")); err != nil {
		t.Fatal(err)
	}
	s.look()
	s.expect("the file is deleted", "A,C", "")
	s.write("B", plain("B5", "D3"))
	s.look()
	s.expect("a new file of that name", "A,B5,C", "")
}

// A file that is broken, and a change that is taken back then: nothing of it
// is in use, as after any start.
func TestUnsavedProfileTakenBackToABrokenFile(t *testing.T) {
	s := newShelf(t)
	s.change("B", plain("B1", "D3"))
	s.write("B", "this is no profile")
	s.look()
	s.change("B", "")
	s.expect("taken back", "A,C", "")
	// Saving mends it, before and after HIDI has looked.
	s.write("B", plain("B", "D3"))
	s.look()
	s.change("B", plain("B1", "D3"))
	s.write("B", "this is no profile")
	s.look()
	s.write("B", plain("B1", "D3"))
	s.change("B", plain("B1", "D3"))
	s.expect("saved over the broken file", "A,B1,C", "")
	s.look()
	s.expect("and looked at", "A,B1,C", "")
}

// Saving is two things that reach HIDI in any order: the file, and the last
// change. The old profile is never in use in between.
func TestSavingLeavesNoGap(t *testing.T) {
	for _, order := range []string{"change look", "look change", "change", "look", "change look change", "look change look"} {
		t.Run(order, func(t *testing.T) {
			s := newShelf(t)
			s.change("B", plain("B1", "D3"))
			s.change("B", plain("B2", "D3"))
			begun := len(s.used)
			s.write("B", plain("B2", "D3"))
			for _, what := range strings.Fields(order) {
				switch what {
				case "change":
					s.change("B", plain("B2", "D3"))
				case "look":
					s.look()
				}
			}
			s.expect("saved", "A,B2,C", "")
			for _, used := range s.used[begun:] {
				if used[1].Name != "B2" {
					t.Errorf("%s was in use in between", used[1].Name)
				}
			}
		})
	}
	// The last change before saving was lost on its way: the window hands
	// over what it saved.
	s := newShelf(t)
	s.change("B", plain("B1", "D3"))
	s.write("B", plain("B2", "D3"))
	s.look()
	s.change("B", plain("B2", "D3"))
	s.expect("a change lost on its way", "A,B2,C", "")
}

// A profile made a moment ago can be changed before HIDI has noticed it, and
// one that is turned off is kept though it is not in use.
func TestUnsavedNewAndDisabledProfiles(t *testing.T) {
	s := newShelf(t)
	s.write("D", plain("D", "C3"))
	s.change("D", plain("D1", "D3"))
	s.expect("a new one", "A,B,C,D1", "D1")
	s.write("B", "enabled = false\n"+plain("B", "C3"))
	s.look()
	s.expect("one turned off", "A,C,D1", "D1")
	s.change("B", "enabled = false\n"+plain("B1", "D3"))
	s.expect("one turned off, and changed", "A,C,D1", "B1,D1")
	s.write("B", "enabled = false\n"+plain("B1", "D3"))
	s.look()
	s.expect("saved", "A,C,D1", "D1")
}

// Changes, looks and questions from everywhere at once end with what was done
// last.
func TestUnsavedProfilesAtOnce(t *testing.T) {
	s := newShelf(t)
	var all sync.WaitGroup
	for _, name := range []string{"A", "B", "C"} {
		all.Go(func() {
			for n := range 200 {
				s.p.set(s.file(name), plain(fmt.Sprint(name, n), "D3"))
			}
		})
	}
	for range 2 {
		all.Go(func() {
			for range 100 {
				s.look()
				s.p.unsaved()
			}
		})
	}
	all.Wait()
	s.expect("in the end", "A199,B199,C199", "A199,B199,C199")
}

// The profiles to use are handed on from within the lock, by a change and by
// a load alike, so the one worked out last is the one in use.
func TestPreviewsHandOverInOrder(t *testing.T) {
	s := newShelf(t)
	now, _ := s.p.set(s.file("A"), plain("A1", "D3"))
	later := s.p.loaded(s.load())
	if len(s.used) != 2 || &s.used[0][0] != &now[0] || &s.used[1][0] != &later[0] {
		t.Errorf("handed over %d times, not what was returned", len(s.used))
	}
}
