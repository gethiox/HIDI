//go:build linux

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/gethiox/HIDI/internal/config"
	"github.com/gethiox/HIDI/internal/ipc"
)

// disk is a file system of its own, whose power can fail.
type disk struct {
	t          *testing.T
	image, dir string
}

func newDisk(t *testing.T) *disk {
	t.Helper()
	if os.Getenv("HIDI_VM") == "" {
		t.Skip("mounts a disk; only in the virtual machine, see scripts/vm-test.sh")
	}
	if _, err := exec.LookPath("mkfs.ext4"); err != nil {
		t.Skip("no mkfs.ext4")
	}
	d := &disk{t: t, image: filepath.Join(t.TempDir(), "disk"), dir: t.TempDir()}
	if err := os.WriteFile(d.image, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(d.image, 32<<20); err != nil {
		t.Fatal(err)
	}
	exec.Command("modprobe", "loop").Run()
	d.command("mkfs.ext4", "-q", d.image)
	d.mount()
	t.Cleanup(func() { unix.Unmount(d.dir, unix.MNT_DETACH) })
	return d
}

func (d *disk) command(name string, args ...string) {
	d.t.Helper()
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		d.t.Fatalf("%s: %v\n%s", name, err, out)
	}
}

func (d *disk) mount() {
	d.t.Helper()
	d.command("mount", "-o", "loop", d.image, d.dir)
}

// cut ends the file system as a power failure does: what is not on the disk
// yet never gets there.
func (d *disk) cut() {
	d.t.Helper()
	const (
		shutdown = 0x8004587d // EXT4_IOC_SHUTDOWN
		noFlush  = 2          // EXT4_GOING_FLAGS_NOLOGFLUSH
	)
	root, err := os.Open(d.dir)
	if err != nil {
		d.t.Fatal(err)
	}
	defer root.Close()
	// Another program brings a file of its own to the disk just before. That
	// takes the names of all new files along, but not what is in them: those
	// not brought there themselves are empty then.
	other, err := os.Create(filepath.Join(d.dir, "other"))
	if err != nil {
		d.t.Fatal(err)
	}
	other.WriteString("other")
	err = other.Sync()
	other.Close()
	if err != nil {
		d.t.Fatal(err)
	}
	if err := unix.IoctlSetPointerInt(int(root.Fd()), shutdown, noFlush); err != nil {
		d.t.Fatal("the power does not fail: ", err)
	}
}

// restore turns the power on again.
func (d *disk) restore() {
	d.t.Helper()
	eventually(d.t, "the disk to be free", func() bool { return unix.Unmount(d.dir, 0) == nil })
	d.mount()
}

// TestPowerCut pulls the plug again and again, at the first start and while
// choices are saved. HIDI has to start as if nothing had been, with all files
// whole and all of the user's there.
func TestPowerCut(t *testing.T) {
	binary := binaryOf(t)
	d := newDisk(t)
	const name = "Power Keyboard"
	newKeyboard(t, name, 0x0e52)
	root := filepath.Join(d.dir, "HIDI")
	socket := filepath.Join(t.TempDir(), "s")
	client := ipc.NewClient(socket)

	start := func() (log *syncBuffer, kill func()) {
		t.Helper()
		log = &syncBuffer{}
		cmd := exec.Command(binary, "run", "-v", "--on", "--no-color", "--config", root, "--socket", socket)
		cmd.Dir = "/"
		cmd.Stdout, cmd.Stderr = log, log
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		return log, func() { cmd.Process.Kill(); cmd.Wait(); os.Remove(socket) }
	}
	// started waits for HIDI and returns the name it has for the keyboard.
	started := func() (id string) {
		t.Helper()
		eventually(t, "HIDI to start", func() bool {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			s, err := client.Status(ctx)
			if err != nil {
				return false
			}
			for _, one := range s.Instruments {
				if one.Name == name {
					id = one.ID
				}
			}
			return id != ""
		})
		return id
	}
	// whole looks at every file but those that never took their place.
	whole := func(when string) {
		t.Helper()
		filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || strings.HasPrefix(entry.Name(), ".tmp-") {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Errorf("%s: %v", when, err)
				return nil
			}
			ok := len(bytes.Trim(data, "\x00")) == len(data) && len(data) > 0
			switch {
			case filepath.Ext(path) == ".json":
				ok = ok && json.Valid(data)
			case strings.Contains(path, "/profiles/"):
				_, err := config.Parse(data)
				ok = ok && err == nil
			}
			if !ok {
				t.Errorf("%s: %s is damaged: %q", when, path, data)
			}
			return nil
		})
	}
	complain := func(when string, log *syncBuffer) {
		t.Helper()
		for line := range strings.Lines(log.String()) {
			if strings.Contains(line, "WRN") || strings.Contains(line, "ERR") || strings.Contains(line, "unrecognised") {
				t.Errorf("%s HIDI says: %s", when, line)
			}
		}
	}

	// The first start, cut a little later each time.
	for _, wait := range []time.Duration{0, 1, 3, 10, 30, 100, 300} {
		wait *= time.Millisecond
		_, kill := start()
		for begun := time.Now(); ; time.Sleep(100 * time.Microsecond) {
			if _, err := os.Stat(root); err == nil {
				break
			}
			if time.Since(begun) > 30*time.Second {
				t.Fatal("HIDI does not make its directory")
			}
		}
		time.Sleep(wait)
		d.cut()
		kill()
		d.restore()
		when := "the power cut " + wait.String() + " after HIDI made its directory"
		whole(when)
		log, kill := start()
		started()
		complain("after "+when, log)
		kill()
		if err := os.RemoveAll(root); err != nil {
			t.Fatal(err)
		}
		unix.Sync()
		if t.Failed() {
			return
		}
	}

	// While choices are saved.
	_, kill := start()
	started()
	kill()
	own := filepath.Join(root, "profiles", "user", "mine.toml")
	text, err := os.ReadFile(filepath.Join(root, "profiles", "factory", "keyboard.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(own, text, 0o644); err != nil {
		t.Fatal(err)
	}
	unix.Sync()
	for round := range 5 {
		log, kill := start()
		id := started()
		complain("after a power cut", log)
		stop := time.Now().Add(time.Duration(20+35*round) * time.Millisecond)
		for time.Now().Before(stop) {
			if _, err := client.ToggleDevice(t.Context(), id); err != nil {
				t.Fatal(err)
			}
		}
		d.cut()
		kill()
		d.restore()
		whole("the power cut while choices are saved")
		if have, err := os.ReadFile(own); err != nil || !bytes.Equal(have, text) {
			t.Error("the user's profile is not what it was: ", err)
		}
		if t.Failed() {
			return
		}
	}
}
