package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/spf13/pflag"

	"github.com/gethiox/HIDI/internal/backend"
	"github.com/gethiox/HIDI/internal/buildinfo"
	"github.com/gethiox/HIDI/internal/config"
	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/input"
	"github.com/gethiox/HIDI/internal/ipc"
	"github.com/gethiox/HIDI/internal/light"
	"github.com/gethiox/HIDI/internal/light/openrgb"
	"github.com/gethiox/HIDI/internal/logging"
	"github.com/gethiox/HIDI/internal/report"
	"github.com/gethiox/HIDI/internal/settings"
)

// cmdReport saves a report for a question or a bug report about a device. It
// works with and without a running HIDI.
func cmdReport(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := pflag.NewFlagSet("report", pflag.ContinueOnError)
	root, profilesDir := placeFlags(fs)
	socket := socketFlag(fs)
	if ok, code := parseFlags(fs, args, stderr); !ok {
		return code
	}
	pl := findPlace(*root, *profilesDir, false)
	pl.tell(stderr, "report")
	file, err := saveReport(ctx, pl, ipc.NewClient(*socket))
	if err != nil {
		fmt.Fprintf(stderr, "hidi report: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "Saved at: %s\n%s\n", file, report.Notice)
	return 0
}

// saveReport makes a report and returns its file.
func saveReport(ctx context.Context, pl place, hidi *ipc.Client) (string, error) {
	dir := pl.paths.Reports()
	if dir == "" {
		state, err := settings.DefaultState() // HIDI without a directory of its own
		if err != nil {
			return "", err
		}
		dir = settings.Paths{State: state}.Reports()
	}
	devices, err := backend.Examine()
	r := makeReport(ctx, pl, hidi, devices)
	r.DevicesErr, r.System = err, backend.System()
	if r.Settings.Lights.OpenRGB {
		r.OpenRGB = askOpenRGB(r.Settings.Lights.Endpoint(), devices)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	// Two within a second are two files.
	name := "HIDI-report-" + r.Created.Format("2006-01-02-150405")
	for n := 1; ; n++ {
		file := filepath.Join(dir, name+".txt")
		if n > 1 {
			file = filepath.Join(dir, fmt.Sprintf("%s-%d.txt", name, n))
		}
		f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) && n < 1000 {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.Write(r.Text())
		if err = errors.Join(err, f.Close()); err != nil {
			os.Remove(file)
			return "", err
		}
		return file, nil
	}
}

// askOpenRGB asks the OpenRGB server about its devices, and finds the
// keyboards each belongs to as the lights do.
func askOpenRGB(address string, devices []input.Examined) *report.OpenRGB {
	out := &report.OpenRGB{}
	client, err := openrgb.Connect(address, "HIDI report")
	if err != nil {
		out.Err = err
		return out
	}
	defer client.Close()
	out.Protocol = client.Protocol()
	answers, err := client.Describe(time.Now().Add(10 * time.Second))
	if err != nil {
		out.Err = err
		return out
	}
	tieLights(out, answers, devices)
	return out
}

// tieLights adds what the server answered to the report.
func tieLights(out *report.OpenRGB, answers []openrgb.Answer, devices []input.Examined) {
	keyboards := slices.DeleteFunc(slices.Clone(devices), func(d input.Examined) bool {
		return d.Type != control.DeviceKeyboard || d.Skipped || d.Err != nil
	})
	lit := map[int]bool{}
	for _, answer := range answers {
		l := report.Lights{Answer: answer}
		if h, ok := light.Locate(answer.Location, backend.Container); ok {
			l.Hardware = &h
		}
		for i, k := range keyboards {
			switch {
			case l.Hardware == nil || l.Hardware.Vendor != k.Hardware.Vendor || l.Hardware.Product != k.Hardware.Product:
			case !light.Matches(answer.Location, control.DeviceInfo{Hardware: k.Hardware, Location: k.Location}, backend.Container):
				l.Elsewhere = append(l.Elsewhere, k.Name)
			default:
				l.Keyboards = append(l.Keyboards, k.Name)
				lit[i] = lit[i] || answer.Type == openrgb.TypeKeyboard
			}
		}
		out.Lights = append(out.Lights, l)
	}
	for i, k := range keyboards {
		if !lit[i] {
			out.Unlit = append(out.Unlit, k)
		}
	}
}

// makeReport puts together what is known of the devices, by the settings and
// the profiles of the HIDI that runs, or those on disk.
func makeReport(ctx context.Context, pl place, hidi *ipc.Client, devices []input.Examined) report.Report {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	r := report.Report{Created: time.Now(), HIDI: buildinfo.Get().String(), Running: "no", Settings: pl.settings}
	r.Home, _ = os.UserHomeDir()

	state, err := hidi.Status(ctx)
	if err == nil {
		r.Running = "yes, turned off"
		if state.Active {
			r.Running = "yes, turned on"
		}
		if state.Version != r.HIDI {
			r.Running += ", version " + state.Version
		}
		if text, err := hidi.Settings(ctx); err == nil {
			if s, err := settings.Parse([]byte(text)); err == nil {
				if string(s.Text()) != string(pl.settings.Text()) {
					r.SettingsNote = "in use, not the same as the saved ones"
				}
				r.Settings = s
			}
		}
	}

	used := &previews{}
	used.profiles, _, _ = pl.loadAll()
	unsaved := map[string]bool{}
	drafts, _ := hidi.Unsaved(ctx)
	for _, u := range drafts {
		if _, err := used.set(u.File, u.Text); err == nil {
			unsaved[u.File] = true
		}
	}
	profiles := used.effective()
	allow := allowed(r.Settings.Devices)
	for _, d := range devices {
		info := control.DeviceInfo{Name: d.Name, Hardware: d.Hardware, Serial: d.Serial, Type: d.Type}
		out := report.Device{Examined: d, Blocked: !allow(info)}
		if p := config.Select(profiles, info); p != nil && d.Err == nil && !d.Skipped {
			out.Profile = p.Name + " (factory)"
			if p.Kind == config.KindUser {
				out.Profile = p.Name + " (custom)"
			}
			if unsaved[p.Source] {
				out.Profile += ", with unsaved changes"
			}
			for _, in := range state.Instruments {
				out.Off = out.Off || in.Off && in.Name == logging.Printable(d.Name) && in.Type == d.Type.String()
			}
		}
		r.Devices = append(r.Devices, out)
	}
	return r
}
