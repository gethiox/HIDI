package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/pflag"

	"github.com/gethiox/HIDI/internal/buildinfo"
	"github.com/gethiox/HIDI/internal/config"
	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/engine"
	"github.com/gethiox/HIDI/internal/instrument"
	"github.com/gethiox/HIDI/internal/ipc"
	"github.com/gethiox/HIDI/internal/light"
	"github.com/gethiox/HIDI/internal/logging"
	"github.com/gethiox/HIDI/internal/midi"
	"github.com/gethiox/HIDI/internal/output"
	"github.com/gethiox/HIDI/internal/output/blemidi"
	"github.com/gethiox/HIDI/internal/settings"
)

// socketFlag adds the option that names the control socket.
func socketFlag(fs *pflag.FlagSet) *string {
	path, err := settings.SocketPath()
	if err != nil {
		path = ""
	}
	return fs.String("socket", path, "`path` of the control socket of the running HIDI")
}

// controlHost is the running HIDI as the control interface sees it.
func controlHost(manager *instrument.Manager, router *output.Router, logs *logging.Log, changes *ipc.Notifier, seen *seenDevices) ipc.Host {
	return ipc.Host{
		Snapshot: func() ipc.Snapshot {
			s := withDevices(snapshot(manager, router), manager, seen)
			s.HeldAsOne = heldAsOne(runtime.GOOS, manager)
			s.Touchpad = manager.Touchpad()
			return s
		},
		SetActive:      manager.SetActive,
		SetLearning:    manager.SetLearning,
		Toggle:         manager.Toggle,
		ToggleLearning: manager.ToggleLearning,
		SetLights: func(id, mode string) error {
			m, ok := instrument.ParseLightMode(mode)
			if !ok {
				return fmt.Errorf("unknown light mode %q; use on, off or simulated", mode)
			}
			manager.SetLights(id, m)
			return nil
		},
		SetRawPort: func(id string, port int) error {
			if port < output.RawNone {
				return fmt.Errorf("invalid raw MIDI port %d; use a port number from 1, 0 for automatic or -1 for none", port)
			}
			manager.SetRawPort(id, port)
			if router != nil {
				router.Sync()
			}
			return nil
		},
		ToggleDevice: manager.ToggleDevice,
		DeviceCommand: func(id, command string) error {
			c, err := engine.ParseCommand(command)
			if err != nil {
				return err
			}
			if !manager.Command(id, c) {
				return fmt.Errorf("device %q is not connected", id)
			}
			return nil
		},
		Changes: changes,
		LogLines: func(from, to int) []ipc.LogLine {
			lines, first := logs.Lines(from, to)
			out := make([]ipc.LogLine, len(lines))
			for i, l := range lines {
				out[i] = ipc.LogLine{Seq: first + i, Time: l.Time, Level: l.Level.String(), Component: l.Component, Text: l.Text, Brief: l.Brief}
			}
			return out
		},
		LogTotal: logs.Total,
	}
}

// heldAsOne names the keyboards that are kept from the system as one: on
// Windows, whose keyboard hook keeps all keyboards or none and does not say
// which one a key it keeps comes from, two or more keyboards of which one
// is kept. Elsewhere every keyboard is kept by itself.
func heldAsOne(system string, manager interface{ KeyboardsHeld() ([]string, bool) }) []string {
	if system != "windows" {
		return nil
	}
	names, held := manager.KeyboardsHeld()
	if !held || len(names) < 2 {
		return nil
	}
	for i, name := range names {
		names[i] = logging.Printable(name)
	}
	return names
}

// withDevices adds the devices to a snapshot: those connected, and those
// met before that are not, ordered by name.
func withDevices(s ipc.Snapshot, manager *instrument.Manager, seen *seenDevices) ipc.Snapshot {
	connected := map[seenDevice]bool{}
	for _, d := range manager.Devices() {
		known := seenDevice{Name: logging.Printable(d.Info.Name), Type: d.Info.Type.String()}
		if connected[known] {
			continue // two of a model show as one
		}
		connected[known] = true
		seen.note(known)
		s.Devices = append(s.Devices, ipc.Device{Name: known.Name, Type: known.Type, Connected: true, Allowed: d.Allowed})
	}
	for _, d := range seen.all() {
		if !connected[d] {
			s.Devices = append(s.Devices, ipc.Device{Name: d.Name, Type: d.Type})
		}
	}
	slices.SortFunc(s.Devices, func(a, b ipc.Device) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Type, b.Type))
	})
	return s
}

// codeNames writes codes as profiles do.
func codeNames(codes []control.Code) []string {
	var out []string
	for _, c := range codes {
		out = append(out, c.String())
	}
	return out
}

// keyRole names what a key does, for the snapshot.
func keyRole(action engine.Action) (role string, note int) {
	switch a := action.(type) {
	case engine.Note:
		return "note", int(a.Note)
	case engine.Command:
		return "command", 0
	case engine.Passthrough:
		return "passthrough", 0
	case engine.ControlChange:
		return "controller", 0
	case engine.PitchBend:
		return "bend", 0
	case engine.KnobAction:
		return "knob", 0
	}
	return "program", 0
}

func snapshot(manager *instrument.Manager, router *output.Router) ipc.Snapshot {
	s := ipc.Snapshot{Version: buildinfo.Get().String(), Active: manager.Active(), Learning: manager.Learning(), Instruments: []ipc.Instrument{}}
	if router != nil {
		if mode, ports := router.RawPorts(); mode != output.RawOff {
			s.RawMIDI = &ipc.RawMIDI{Manual: mode == output.RawManual, Ports: make([]string, len(ports))}
			for i, p := range ports {
				s.RawMIDI.Ports[i] = rawPortName(p)
			}
		}
	}
	for _, st := range manager.Status() {
		buttons := make([]ipc.Button, len(st.Input.Buttons))
		for i, b := range st.Input.Buttons {
			buttons[i] = ipc.Button{Name: b.Code.String(), Part: b.Part, Down: b.Down, Unlisted: b.Unlisted}
		}
		axes := make([]ipc.Axis, len(st.Input.Axes))
		for i, a := range st.Input.Axes {
			axes[i] = ipc.Axis{Name: a.Code.String(), Part: a.Part, Value: a.Value, Hat: a.Hat, Known: a.Said, Unlisted: a.Unlisted}
			for _, n := range st.Neutrals {
				if n.Code == a.Code && n.Part == a.Part {
					axes[i].Bound, axes[i].Rest = true, n.At
				}
			}
		}
		keys := make([]ipc.Key, len(st.Keys))
		for i, k := range st.Keys {
			role, note := keyRole(k.Action)
			keys[i] = ipc.Key{Name: k.Code.String(), Role: role, Note: note}
		}
		var sends []ipc.Controller
		for _, c := range st.Controllers {
			out := ipc.Controller{Bend: c.PitchBend, Number: int(c.Controller), Channel: int(c.Channel) + 1, Known: c.Known, Knob: c.Knob, Label: c.Label, Y: c.Y, Held: c.Held}
			switch {
			case c.Knob != "":
			case c.Part != "":
				out.Source = c.Part + ":" + c.Source.String()
			default:
				out.Source = c.Source.String()
			}
			// A knob stands somewhere also before it sent anything.
			switch said := c.Known || c.Knob != ""; {
			case said && c.PitchBend:
				out.Value = int(midi.To14(c.Value)) - 8192
			case said:
				out.Value = int(midi.To7(c.Value))
			}
			sends = append(sends, out)
		}
		var lights []ipc.KeyLight
		rest := ""
		if st.Lit || st.Simulated {
			rest = settings.FormatColour(st.LightRest)
			lights = make([]ipc.KeyLight, 0, len(st.Lights))
			for code, colour := range st.Lights {
				lights = append(lights, ipc.KeyLight{Name: code.String(), Colour: settings.FormatColour(colour)})
			}
			slices.SortFunc(lights, func(a, b ipc.KeyLight) int { return cmp.Compare(a.Name, b.Name) })
		}
		raw := ""
		if router != nil {
			raw = rawPortName(router.RawPort(strings.TrimPrefix(st.MIDIName, instrument.EndpointPrefix)))
		}
		s.Instruments = append(s.Instruments, ipc.Instrument{
			Trail: &ipc.Trail{
				Seq: st.Trail.Seq, StepMS: int(st.Trail.Step / time.Millisecond), AgeMS: float64(st.Trail.Age) / float64(time.Millisecond),
				Input: st.Trail.Input, MIDI: st.Trail.MIDI,
			},
			Keys:             keys,
			Lit:              st.Lit,
			Lights:           lights,
			LightRest:        rest,
			Simulated:        st.Simulated,
			LightMode:        string(st.LightMode),
			LightNote:        st.LightNote,
			Complete:         st.Input.Complete,
			Buttons:          buttons,
			Axes:             axes,
			ID:               st.Key,
			MIDIName:         st.MIDIName,
			Name:             logging.Printable(st.Device.Name),
			RawMIDI:          raw,
			RawPort:          st.RawPort,
			Type:             st.Device.Type.String(),
			Hardware:         st.Device.Hardware.String(),
			Location:         logging.Printable(st.Device.Location),
			Profile:          st.Profile,
			ProfileFile:      profileFile(st.ProfileSource),
			ProfileKind:      st.ProfileKind,
			Generated:        st.Generated,
			ProfileForDevice: st.ProfileForDevice,
			Octave:           st.State.Octave,
			Transpose:        st.State.Transpose,
			Channel:          int(st.State.Channel) + 1,
			Velocity:         int(st.State.Velocity),
			Layout:           st.State.Layout,
			Layouts:          st.Layouts,
			Chord:            st.State.Chord,
			Learning:         st.State.Learning,
			Sounding:         st.State.Sounding,
			Notes:            st.State.NoteNumbers(),
			Controllers:      sends,
			Toggle:           codeNames(st.Toggle),
			DeviceToggle:     codeNames(st.DeviceToggle),
			Off:              st.Off,
			Typing:           st.Left,
			InputRate:        st.InputRate,
			MIDIRate:         st.MIDIRate,
		})
	}
	// Two devices of the same model have the same name; where they are
	// plugged in keeps their order steady. One piece of hardware can be
	// two devices in one place, a joystick that is also a keyboard; their
	// kind tells those apart. Two that agree in all of it, such as two pads
	// of one model over Bluetooth, stay in the order Status has them in;
	// otherwise they would change places from one snapshot to the next.
	slices.SortStableFunc(s.Instruments, func(a, b ipc.Instrument) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Location, b.Location),
			cmp.Compare(a.Type, b.Type), cmp.Compare(a.Hardware, b.Hardware))
	})
	for i := 1; i < len(s.Instruments); i++ {
		in, before := &s.Instruments[i], &s.Instruments[i-1]
		if in.Name == before.Name && in.Location == before.Location && in.Type == before.Type {
			in.Twin = before.Twin + 1
		}
	}
	return s
}

// rawPortName is what a raw MIDI port is called: the name of its client,
// "Virtual Raw MIDI 2-0", which is the closest to what programs that read
// raw MIDI devices list.
func rawPortName(port string) string {
	name, _, _ := strings.Cut(port, ": ")
	return name
}

// describe writes a snapshot as text: a line for HIDI, and for each
// instrument its name and two lines of numbers, with its raw MIDI device,
// its chord and learning mode where those are there.
func describe(w io.Writer, s ipc.Snapshot) {
	state := "on"
	if !s.Active {
		state = "off"
	}
	fmt.Fprintf(w, "%s is %s\n", s.Version, state)
	describeOutputs(w, s)
	if len(s.Instruments) == 0 {
		fmt.Fprintln(w, "\nNo instruments. Connect a keyboard or a game controller.")
		return
	}
	for _, in := range s.Instruments {
		fmt.Fprintf(w, "\n%s  (%s, profile %q)\n", in.Name, in.Type, in.Profile)
		// Every number has a fixed width and the text of varying length
		// comes last, so that nothing moves sideways while the monitor
		// redraws.
		fmt.Fprintf(w, "  octave %+3d  transpose %+4d  channel %2d  velocity %3d  notes %2d  layout %s\n",
			in.Octave, in.Transpose, in.Channel, in.Velocity, in.Sounding, in.Layout)
		fmt.Fprintf(w, "  input %4d/s  MIDI %4d/s\n", in.InputRate, in.MIDIRate)
		if in.RawMIDI != "" {
			fmt.Fprintf(w, "  raw MIDI device %s\n", in.RawMIDI)
		}
		if in.Chord != "" {
			fmt.Fprintf(w, "  chord %s\n", in.Chord)
		}
		if in.Learning {
			fmt.Fprintln(w, "  learning mode: small axis movements are ignored")
		}
	}
}

// describeOutputs writes where the instruments send, where that is not their
// own MIDI devices alone.
func describeOutputs(w io.Writer, s ipc.Snapshot) {
	if s.NoLocalMIDI {
		fmt.Fprintln(w, "\nLocal MIDI devices are disabled")
	}
	switch {
	case s.MIDI2:
		fmt.Fprintln(w, "\nLocal MIDI devices use MIDI 2.0")
	case s.MIDI2Problem != "":
		fmt.Fprintln(w, "\nLocal MIDI devices use MIDI 1.0; MIDI 2.0 is unavailable:", s.MIDI2Problem)
	}
	describeBluetooth(w, s.Bluetooth)
	describeSerial(w, s.Serial)
	n := s.Network
	switch {
	case n == nil:
		return
	case n.Port == 0:
		fmt.Fprintln(w, "\nNetwork MIDI is unavailable:", cmp.Or(n.Problem, "starting"))
		return
	}
	fmt.Fprintf(w, "\nNetwork MIDI %q, port %d\n", n.Name, n.Port)
	for _, r := range n.Receivers {
		fmt.Fprintf(w, "  connected: %s (%s)", r.Name, r.Address)
		if r.DelayMS > 0 {
			fmt.Fprintf(w, ", %.1f ms", r.DelayMS)
		}
		fmt.Fprintln(w)
	}
	if len(n.Receivers) == 0 {
		fmt.Fprintln(w, "  no receivers connected")
	}
	for _, address := range n.Missing {
		fmt.Fprintf(w, "  unavailable: %s\n", address)
	}
}

func describeBluetooth(w io.Writer, b *ipc.Bluetooth) {
	switch {
	case b == nil:
		return
	case !b.Ready:
		fmt.Fprintln(w, "\nBluetooth MIDI is unavailable:", cmp.Or(b.Problem, "starting"))
		return
	}
	fmt.Fprintf(w, "\nBluetooth MIDI %q\n", b.Name)
	if b.Pairing {
		fmt.Fprintln(w, "  pairing allowed")
	}
	for _, name := range b.Receivers {
		fmt.Fprintf(w, "  connected: %s\n", name)
	}
	if len(b.Receivers) == 0 {
		fmt.Fprintln(w, "  no receivers connected")
	}
}

func describeSerial(w io.Writer, p *ipc.Serial) {
	switch {
	case p == nil:
		return
	case !p.Ready:
		fmt.Fprintln(w, "\nSerial MIDI is unavailable:", cmp.Or(p.Problem, "starting"))
		return
	}
	version := "1.0"
	if p.MIDI2 {
		version = "2.0"
	}
	fmt.Fprintf(w, "\nSerial MIDI on %s: MIDI %s, %d baud\n", p.Port, version, p.Baud)
}

// controlError explains why the running HIDI could not be reached.
func controlError(stderr io.Writer, command string, err error) int {
	if errors.Is(err, ipc.ErrNotRunning) {
		fmt.Fprintf(stderr, "hidi %s: HIDI is not running. Start it with \"hidi\".\n", command)
	} else {
		fmt.Fprintf(stderr, "hidi %s: %v\n", command, err)
	}
	return 1
}

// cmdControl implements status, on, off, toggle and pair.
func cmdControl(ctx context.Context, command string, args []string, stdout, stderr io.Writer) int {
	fs := pflag.NewFlagSet(command, pflag.ContinueOnError)
	socket := socketFlag(fs)
	if ok, code := parseFlags(fs, args, stderr); !ok {
		return code
	}
	client := ipc.NewClient(*socket)
	var s ipc.Snapshot
	var err error
	switch command {
	case "status":
		s, err = client.Status(ctx)
	case "on":
		s, err = client.SetActive(ctx, true)
	case "off":
		s, err = client.SetActive(ctx, false)
	case "toggle":
		s, err = client.Toggle(ctx)
	case "pair":
		s, err = client.Pair(ctx)
	}
	if err != nil {
		return controlError(stderr, command, err)
	}
	if command == "pair" && s.Bluetooth != nil && s.Bluetooth.Ready {
		fmt.Fprintf(stdout, "Pairing is allowed for %d minutes. Connect to %q from the other device.\n", int(blemidi.PairingTime.Minutes()), s.Bluetooth.Name)
		return 0
	}
	describe(stdout, s)
	return 0
}

// monitorLogLines is how much of the log the monitor shows.
const monitorLogLines = 12

// cmdMonitor keeps showing the state of the running HIDI and the end of
// its log. On a terminal the view is redrawn in place; elsewhere, and
// with colours turned off, every change is written below the last.
func cmdMonitor(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := pflag.NewFlagSet("monitor", pflag.ContinueOnError)
	socket := socketFlag(fs)
	verbose := fs.BoolP("verbose", "v", false, "include debug messages")
	if ok, code := parseFlags(fs, args, stderr); !ok {
		return code
	}
	file, isFile := stdout.(*os.File)
	view := &monitorView{out: stdout, redraw: isFile && logging.TerminalColour(file), details: *verbose}

	err := ipc.NewClient(*socket).Watch(ctx, monitorLogLines, view.snapshot, view.log)
	if view.redraw {
		fmt.Fprint(stdout, showCursor)
	}
	if err != nil {
		return controlError(stderr, "monitor", err)
	}
	return 0
}

// Escape sequences of the redrawn view.
const (
	clearScreen = "\x1b[H\x1b[2J" // cursor to the top left, erase everything
	hideCursor  = "\x1b[?25l"
	showCursor  = "\x1b[?25h"
)

// monitorView draws what the monitor receives.
type monitorView struct {
	out    io.Writer
	redraw bool
	// details shows the lines of the debug level, which HIDI keeps
	// whatever it writes.
	details bool

	mu    sync.Mutex
	state ipc.Snapshot
	have  bool
	lines []string // the end of the log, oldest first
}

func (v *monitorView) snapshot(s ipc.Snapshot) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.state, v.have = s, true
	if v.redraw {
		v.draw()
		return
	}
	describe(v.out, s)
	fmt.Fprintln(v.out)
}

func (v *monitorView) log(l ipc.LogLine) {
	if l.Level == slog.LevelDebug.String() && !v.details {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.redraw {
		fmt.Fprintln(v.out, logging.Strip(l.Text))
		return
	}
	v.lines = append(v.lines, l.Text)
	if len(v.lines) > monitorLogLines {
		v.lines = v.lines[len(v.lines)-monitorLogLines:]
	}
	if v.have {
		v.draw()
	}
}

// draw replaces the screen with the current view, in one write so that the
// terminal does not show it half done.
func (v *monitorView) draw() {
	var b strings.Builder
	b.WriteString(hideCursor + clearScreen)
	describe(&b, v.state)
	if len(v.lines) > 0 {
		b.WriteString("\nLog\n")
		for _, line := range v.lines {
			b.WriteString(line + "\x1b[0m\n")
		}
	}
	b.WriteString("\nPress Ctrl+C to exit. HIDI keeps running.\n")
	io.WriteString(v.out, b.String())
}

// profileFile returns the file a profile comes from, or nothing for a
// profile that is inside HIDI.
func profileFile(source string) string {
	if strings.HasPrefix(source, config.BuiltinSource) {
		return ""
	}
	return source
}

// openRGBState writes how the lights hub stands with the OpenRGB server as
// the control protocol has it.
func openRGBState(c light.Connection, problem string) (string, string) {
	switch c {
	case light.ConnectionWaiting:
		return "waiting", ""
	case light.ConnectionUp:
		return "connected", ""
	case light.ConnectionFailed:
		return "failed", problem
	}
	return "", ""
}
