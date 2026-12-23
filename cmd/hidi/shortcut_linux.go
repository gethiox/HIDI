package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The desktop entry a release has beside HIDI. An entry can name a program
// or an icon only by its whole path, or by a name the system has installed,
// and nobody knows either when a release is made. So it comes with a line
// that runs the HIDI beside the entry, in words every desktop reads alike:
// they disagree about escapes in a command, so there are none. HIDI then
// writes where it is into the entry when it starts, and the entry works
// from anywhere it is copied to, with its icon.
const (
	shortcutName = "HIDI.desktop"
	shortcutIcon = "HIDI.png"
	shippedExec  = `Exec=find %k -maxdepth 0 -type f -execdir ./HIDI ";"`
	shippedIcon  = "Icon=HIDI"
)

// Lines HIDI wrote into the entry, which it brings up to date after it was
// moved. A line anybody else wrote is left alone.
var (
	placedExec = regexp.MustCompile(`^Exec="/([^"/]*/)*HIDI"$`)
	placedIcon = regexp.MustCompile(`^Icon=/.*/` + regexp.QuoteMeta(shortcutIcon) + `$`)
)

// placeShortcut writes where HIDI is into the desktop entry beside it, if
// there is one.
func placeShortcut() error {
	program, err := os.Executable()
	if err != nil {
		return err
	}
	return placeShortcutFor(program)
}

func placeShortcutFor(program string) error {
	dir := filepath.Dir(program)
	path := filepath.Join(dir, shortcutName)
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) || err == nil && !info.Mode().IsRegular() {
		return nil // none, or one that belongs elsewhere
	}
	if err != nil {
		return err
	}
	old, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	icon := filepath.Join(dir, shortcutIcon)
	if _, err := os.Stat(icon); err != nil {
		icon = ""
	}
	text := placedShortcut(string(old), program, icon)
	if text == string(old) {
		return nil
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // gone already where all went well
	_, err = tmp.WriteString(text)
	// Desktops start only an entry that is executable.
	err = errors.Join(err, tmp.Chmod(info.Mode().Perm()), tmp.Close())
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// placedShortcut returns the text of a desktop entry with the program and,
// unless it is empty, the icon at the paths given.
func placedShortcut(text, program, icon string) string {
	// Two readers take the path apart: that of the entry's values, and
	// that of the command, whose words stand in quotes and where % begins
	// a field code.
	value := strings.NewReplacer(`\`, `\\`, "\n", `\n`, "\t", `\t`, "\r", `\r`).Replace
	word := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`, `%`, `%%`).Replace
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		switch {
		case line == shippedExec || placedExec.MatchString(line):
			lines[i] = `Exec="` + value(word(program)) + `"`
		case icon != "" && (line == shippedIcon || placedIcon.MatchString(line)):
			lines[i] = "Icon=" + value(icon)
		}
	}
	return strings.Join(lines, "\n")
}
