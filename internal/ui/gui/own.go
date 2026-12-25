package gui

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/gethiox/HIDI/internal/config"
	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/ipc"
	"github.com/gethiox/HIDI/internal/settings"
)

// ErrFactory is what a change to a factory profile is answered with.
var ErrFactory = errors.New("factory profiles are read-only; use \"Customise\" to create an editable copy")

// Customise gives the user a profile of their own to change: a copy of
// the factory profile file in the directory of the user's profiles, under
// the same name. It returns the copy. A file of that name that is there
// already is the user's and is left as it is; made says whether the copy
// was made now.
func Customise(factoryFile, userDir string) (file string, made bool, err error) {
	file = filepath.Join(userDir, filepath.Base(factoryFile))
	if _, err := os.Stat(file); err == nil {
		return file, false, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", false, err
	}
	text, err := os.ReadFile(factoryFile)
	if err != nil {
		return "", false, err
	}
	if err := os.MkdirAll(userDir, 0o755); err != nil {
		return "", false, err
	}
	// Not with the mode of the factory file, which may not be written.
	if err := os.WriteFile(file, text, 0o644); err != nil {
		os.Remove(file)
		return "", false, err
	}
	return file, true, nil
}

// CustomiseFor gives the user a profile for one product: the profile
// text given, which is the one the device plays with now, named for the
// device and made to be for devices of its vendor and product alone (see
// [config.ForDevice]). It is kept among the user's profiles under a name
// made of the device's, and returned. A file of that name that is there
// already is that profile, made earlier, and is left as it is; made says
// whether it was made now. One that is for another kind of device is not
// for this one, whose own then has its kind in its name as well: a flight
// stick that also types keys is two devices.
func CustomiseFor(text []byte, userDir string, device ipc.Instrument) (file string, made bool, err error) {
	hardware, err := control.ParseHardwareID(device.Hardware)
	if err != nil {
		return "", false, err
	}
	own, err := config.ForDevice(text, device.Name, control.ParseDeviceType(device.Type), hardware)
	if err != nil {
		return "", false, err
	}
	file = filepath.Join(userDir, config.DeviceFile(device.Name, hardware))
	if other, err := os.ReadFile(file); err == nil {
		if p, err := config.Parse(other); err == nil && p.Match.Type != control.DeviceUnknown && p.Match.Type.String() != device.Type {
			file = strings.TrimSuffix(file, ".toml") + "-" + device.Type + ".toml"
		}
	}
	if _, err := os.Stat(file); err == nil {
		return file, false, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", false, err
	}
	if err := os.MkdirAll(userDir, 0o755); err != nil {
		return "", false, err
	}
	if err := writeWhole(file, own); err != nil {
		return "", false, err
	}
	return file, true, nil
}

// OwnProfile reports whether a profile is for one product: it names a
// vendor and a product, or one single device by its serial number.
func OwnProfile(p *config.Profile) bool {
	return p.Match.Vendor != nil && p.Match.Product != nil || p.Match.Serial != ""
}

// Overrides reports whether a profile of the user's stands in for a
// factory profile: it is for the very devices one of them is for, a kind
// of device and nothing narrower, so that every device of that kind
// plays with it in place of what HIDI comes with. A profile for one
// product is no such thing: it adds to the factory profiles.
func Overrides(p *config.Profile, all []*config.Profile) bool {
	if p.Kind != config.KindUser || OwnProfile(p) {
		return false
	}
	for _, other := range all {
		if other.Kind == config.KindFactory && other.Match.String() == p.Match.String() {
			return true
		}
	}
	return false
}

// SetProfileEnabled writes into a profile file of the user's whether the
// profile is to be used.
func SetProfileEnabled(file string, on bool) error {
	text, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	changed, err := config.SetEnabled(text, on)
	if err != nil {
		return err
	}
	if _, err := config.Parse(changed); err != nil {
		return err
	}
	return writeWhole(file, changed)
}

// IsFactory reports whether a profile file is one of those HIDI comes
// with, by the directory it is in.
func IsFactory(file string, p settings.Paths) bool {
	return p.Factory != "" && filepath.Dir(file) == filepath.Clean(p.Factory)
}

// pending holds settings that are being changed on the settings sheet:
// as the file has them, and as the sheet shows them. Nothing is written
// until the user saves.
type pending struct {
	disk, shown settings.Settings
}

// load takes in the settings as the file has them now. What the user
// changed and did not save stays as it is shown, all of it, as long as
// anything is; otherwise what is shown follows the file.
func (p *pending) load(disk settings.Settings) {
	if !p.Dirty() {
		p.shown = clone(disk)
	}
	p.disk = clone(disk)
}

// Dirty reports whether something is shown that is not saved.
func (p *pending) Dirty() bool { return !reflect.DeepEqual(normal(p.shown), normal(p.disk)) }

// drop forgets what is not saved.
func (p *pending) drop() { p.shown = clone(p.disk) }

// clone copies settings so that the copy shares no list with the
// original.
func clone(s settings.Settings) settings.Settings {
	s.Input.Toggle = slices.Clone(s.Input.Toggle)
	s.Devices.List = slices.Clone(s.Devices.List)
	s.Devices.ByModel = slices.Clone(s.Devices.ByModel)
	s.Output.Connect = slices.Clone(s.Output.Connect)
	s.Output.NetworkConnect = slices.Clone(s.Output.NetworkConnect)
	return s
}

// normal makes settings comparable: a list without entries is the same
// whether it is there or not.
func normal(s settings.Settings) settings.Settings {
	s = clone(s)
	for _, list := range []*[]string{&s.Devices.List, &s.Devices.ByModel, &s.Output.Connect, &s.Output.NetworkConnect} {
		if len(*list) == 0 {
			*list = nil
		}
	}
	if len(s.Input.Toggle) == 0 {
		s.Input.Toggle = nil
	}
	return s
}

// deviceRow is a line of the list of devices on the settings sheet.
type deviceRow struct {
	Name, About string
	// There says that the device is connected.
	There bool
}

// seenDevice is a device HIDI knows of, as the list needs it.
type seenDevice struct {
	Name, Type string
	Connected  bool
}

// deviceRows puts the list of devices in order: those that are connected
// first, then those HIDI has met and that are away, then those only the
// settings name. Within each the order they came in is kept, and a name
// is listed once.
func deviceRows(seen []seenDevice, named []string) []deviceRow {
	var there, away, only []deviceRow
	listed := map[string]bool{}
	// A name may be seen both connected and not: connected counts.
	for _, connected := range []bool{true, false} {
		for _, d := range seen {
			if d.Connected != connected || listed[d.Name] {
				continue
			}
			listed[d.Name] = true
			if connected {
				there = append(there, deviceRow{d.Name, d.Type, true})
			} else {
				away = append(away, deviceRow{d.Name, strings.TrimPrefix(d.Type+", not connected", ", "), false})
			}
		}
	}
	for _, name := range named {
		if !listed[name] {
			listed[name] = true
			only = append(only, deviceRow{name, "not connected", false})
		}
	}
	return append(append(there, away...), only...)
}

// profileLine says of a profile what the list of profiles says after its
// name.
func profileLine(p *config.Profile) string {
	return fmt.Sprintf("%s · for %s", filepath.Base(p.Source), p.Match.String())
}

// ResetSource returns what a profile of the user's is made anew of by
// "Reset", and says what that is. A profile for one product is made of
// the profile its kind of device plays with when it has none of its own:
// the user's for that kind, where one is there and used, or else the
// factory one; named and matched as it is now. A copy of a factory
// profile is made of that factory profile. A profile the user made in
// some other way has nothing to be made of again, and ok is false.
func ResetSource(p *config.Profile, paths settings.Paths) (text []byte, from string, ok bool) {
	if p == nil || p.Source == "" || paths.User == "" || filepath.Dir(p.Source) != filepath.Clean(paths.User) {
		return nil, "", false
	}
	if !OwnProfile(p) {
		factory := filepath.Join(paths.Factory, filepath.Base(p.Source))
		text, err := os.ReadFile(factory)
		if err != nil {
			return nil, "", false
		}
		return text, "the factory profile", true
	}
	if p.Match.Vendor == nil || p.Match.Product == nil {
		return nil, "", false // one device by its serial: no product to be for
	}
	kind := p.Match.Type
	base, from := "", ""
	user, _ := config.LoadDir(paths.User)
	for _, u := range user {
		if u.Source != p.Source && !OwnProfile(u) && u.Enabled && u.Match.Type == kind {
			base, from = u.Source, "your profile "+u.Name
			break
		}
	}
	if base == "" {
		factory, _ := config.LoadDir(paths.Factory)
		for _, f := range factory {
			if f.Match.Type == kind {
				base, from = f.Source, "the factory profile "+f.Name
				break
			}
		}
	}
	if base == "" {
		return nil, "", false
	}
	text, err := os.ReadFile(base)
	if err != nil {
		return nil, "", false
	}
	own, err := config.ForDevice(text, p.Name, kind, control.HardwareID{Vendor: *p.Match.Vendor, Product: *p.Match.Product})
	if err != nil {
		return nil, "", false
	}
	return own, from, true
}
