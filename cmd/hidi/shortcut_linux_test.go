package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// shippedShortcut is the desktop entry the release script packs.
func shippedShortcut(t *testing.T) string {
	t.Helper()
	text, err := os.ReadFile("../../packaging/linux/HIDI.desktop")
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

// The entry as it comes runs the HIDI beside it, whatever directory the
// desktop starts it in and whatever the folder is called; and where the
// desktop leaves out %k, it runs nothing.
func TestShippedShortcutRunsWhatIsBesideIt(t *testing.T) {
	if !strings.Contains(shippedShortcut(t), "\n"+shippedExec+"\n") || !strings.Contains(shippedShortcut(t), "\n"+shippedIcon+"\n") {
		t.Fatal("packaging/linux/HIDI.desktop does not have the lines HIDI looks for in it")
	}
	dir := filepath.Join(t.TempDir(), "my folder")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(dir, shortcutName)
	for path, text := range map[string]string{entry: shippedShortcut(t), filepath.Join(dir, "HIDI"): "#!/bin/sh\necho started\n"} {
		if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	args := strings.Fields(strings.TrimPrefix(shippedExec, "Exec="))
	args[len(args)-1] = ";"
	run := func(args []string) string {
		t.Helper()
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = t.TempDir()
		cmd.Env = append(os.Environ(), "PATH=/usr/bin:/bin")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%q: %v\n%s", args, err, out)
		}
		return string(out)
	}
	without := append([]string{args[0]}, args[2:]...)
	args[1] = entry
	if got := run(args); got != "started\n" {
		t.Errorf("the entry ran %q", got)
	}
	if got := run(without); got != "" {
		t.Errorf("without its place the entry ran %q", got)
	}
}

// HIDI writes where it is into the entry beside it, again after a move, and
// leaves the rest of it, and lines of the user's, as they are.
func TestPlaceShortcut(t *testing.T) {
	dir := t.TempDir()
	entry, program := filepath.Join(dir, shortcutName), filepath.Join(dir, "HIDI")
	if err := placeShortcutFor(program); err != nil {
		t.Errorf("without an entry: %v", err)
	}
	if err := os.WriteFile(entry, []byte(shippedShortcut(t)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, shortcutIcon), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := placeShortcutFor(program); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(entry)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.NewReplacer(shippedExec, `Exec="`+program+`"`, shippedIcon, "Icon="+dir+"/HIDI.png").Replace(shippedShortcut(t))
	if string(got) != want {
		t.Errorf("the entry is\n%s\nwant\n%s", got, want)
	}
	if info, err := os.Stat(entry); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("the entry has mode %v, %v", info.Mode(), err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".tmp-*")); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}

	moved := placedShortcut(string(got), "/new place/HIDI", "/new place/HIDI.png")
	if !strings.Contains(moved, "\nExec=\"/new place/HIDI\"\nIcon=/new place/HIDI.png\n") {
		t.Errorf("after a move the entry is\n%s", moved)
	}
	for _, own := range []string{"[Desktop Entry]\nExec=\"/x/HIDI\" --on\nIcon=music\n", "Exec=\"/home/me/start-HIDI\"\n"} {
		if got := placedShortcut(own, "/y/HIDI", "/y/HIDI.png"); got != own {
			t.Errorf("lines of the user's became\n%s", got)
		}
	}
	odd := placedShortcut(shippedExec, `/a$b/50%/HIDI`, "")
	if odd != `Exec="/a\\$b/50%%/HIDI"` {
		t.Errorf("a path with special characters is written %s", odd)
	}
}
