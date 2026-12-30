// Command hidi turns keyboards and game controllers into MIDI instruments.
package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/spf13/pflag"

	"github.com/gethiox/HIDI/internal/away"
	"github.com/gethiox/HIDI/internal/backend"
	"github.com/gethiox/HIDI/internal/buildinfo"
	"github.com/gethiox/HIDI/internal/config"
	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/crashlog"
	"github.com/gethiox/HIDI/internal/engine"
	"github.com/gethiox/HIDI/internal/instrument"
	"github.com/gethiox/HIDI/internal/ipc"
	"github.com/gethiox/HIDI/internal/light"
	"github.com/gethiox/HIDI/internal/light/openrgb"
	"github.com/gethiox/HIDI/internal/logging"
	"github.com/gethiox/HIDI/internal/output"
	"github.com/gethiox/HIDI/internal/priority"
	"github.com/gethiox/HIDI/internal/settings"
)

const usage = `HIDI turns keyboards and game controllers into MIDI instruments.

Usage:
  hidi [options]            start HIDI: the instruments run, and an icon in
                            the tray opens the window and turns HIDI on and off
  hidi --headless [options] run the instruments only, in the terminal
  hidi <command> [options]

Commands:
  run       the same as "hidi --headless"
  devices   list the connected input devices and the profile each would use
  status    show the status of the running HIDI
  monitor   show live status and log
  on, off, toggle
            turn the running HIDI on or off
  pair      let a phone or another device pair with the running HIDI over
            Bluetooth
  gui       open the window of the running HIDI: the instruments, what is
            played, the log and the settings
  tray      show an icon for the running HIDI in the tray
  ports     list the MIDI ports an instrument can be connected to
  config    show where HIDI keeps its settings and profiles
  profiles  list the profiles, check them, or write the built-in ones out
  doctor    check system requirements
  version   print version information
  help      show this help

Options are written with two dashes, as in --no-grab or --toggle=KEY_CAPSLOCK;
those of one letter take one, as in -v. "hidi --headless --help" lists the
options of HIDI itself, and "hidi <command> --help" those of a command.

On Windows HIDI.exe opens no console window. Started from a command line it
writes there; --console, with any command, gives it a console window of its
own.
`

func main() {
	if len(os.Args) > 0 && os.Args[0] == backend.GuardName {
		os.Exit(backend.RunGuard())
	}
	args := findConsole(os.Args[1:])
	os.Exit(guarded(untilAsked(startsHIDI(args)), args))
}

// guarded runs the command line with crashes recorded. The commands that
// run for long, and use the parts most likely to fail, keep a crash report:
// when HIDI dies, the reason is written to a file, and the next start says
// so. A crash needs no cleaning up after here: the system takes back a
// grabbed keyboard and removes the MIDI devices of a program that has ended,
// and on Linux the guard ends the notes that sounded (alsaseq.Guard).
func guarded(ctx context.Context, args []string) (code int) {
	if !startsHIDI(args) && args[0] != "doctor" {
		return run(ctx, args, os.Stdout, os.Stderr)
	}
	dir, err := settings.CrashDir()
	if err == nil {
		// The crash report goes into HIDI's state directory, which is
		// claimed first: one that holds what HIDI did not put there is
		// moved aside before anything is written into it.
		var aside string
		if aside, err = settings.ClaimState(dir); aside != "" {
			note := fmt.Sprintf("%s contained unrecognised files; moved to %s and recreated", dir, aside)
			fmt.Fprintln(os.Stderr, note)
			ctx = context.WithValue(ctx, startNote{}, note)
		}
	}
	if err == nil {
		var previous string
		if previous, err = crashlog.Start(dir); previous != "" {
			fmt.Fprintf(os.Stderr, "HIDI crashed during its last run. Please attach this crash report when reporting the issue:\n  %s\n\n", previous)
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "hidi: crash reporting unavailable: %v\n", err)
		return run(ctx, args, os.Stdout, os.Stderr)
	}
	// This catches a failure in the command itself. One in another part
	// that runs alongside ends the program at once; the runtime then
	// prints the reason and writes it to the same file.
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintln(os.Stderr, "\n"+crashlog.Report(r, dir))
			code = 3
		}
	}()
	return run(ctx, args, os.Stdout, os.Stderr)
}

// pony says goodbye when HIDI stops, as it did in HIDI 1; --no-pony
// leaves it out.
//
//go:embed pony.txt
var pony string

// startNote is the key of what the start found before the log ran and
// the log is to say: that HIDI's state directory was moved aside.
type startNote struct{}

// startsHIDI reports whether the command line starts HIDI itself: as the
// application, which is what no command means, or with "run".
func startsHIDI(args []string) bool {
	if len(args) == 0 || args[0] == "run" {
		return true
	}
	switch args[0] {
	case "-h", "--help", "--version":
		return false
	}
	return strings.HasPrefix(args[0], "-")
}

// run executes the command line and returns the process exit code.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if startsHIDI(args) {
		if len(args) > 0 && args[0] == "run" {
			return cmdRun(ctx, args[1:], stderr, false)
		}
		return cmdRun(ctx, args, stderr, true)
	}
	switch args[0] {
	case "devices":
		return cmdDevices(args[1:], stdout, stderr)
	case "status", "on", "off", "toggle", "pair":
		return cmdControl(ctx, args[0], args[1:], stdout, stderr)
	case "monitor":
		return cmdMonitor(ctx, args[1:], stdout, stderr)
	case "gui":
		return cmdGui(ctx, args[1:], stderr)
	case "tray":
		return cmdTray(ctx, args[1:], stderr)
	case "ports":
		return cmdPorts(args[1:], stdout, stderr)
	case "doctor":
		return cmdDoctor(ctx, args[1:], stdout, stderr)
	case "config":
		return cmdConfig(args[1:], stdout, stderr)
	case "profiles":
		return cmdProfiles(args[1:], stdout, stderr)
	case "version", "--version":
		fmt.Fprintln(stdout, buildinfo.Get())
		return 0
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "hidi: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
}

// parseFlags parses the options of a command. It returns false if the
// command should not run, with the exit code to use.
func parseFlags(fs *pflag.FlagSet, args []string, stderr io.Writer) (ok bool, code int) {
	fs.SetOutput(stderr)
	who := "hidi " + fs.Name()
	if fs.Name() == "hidi" {
		who = "hidi"
	}
	fs.Usage = func() {
		fmt.Fprintf(stderr, "Options of %q:\n%s", who, fs.FlagUsages())
	}
	switch err := fs.Parse(args); {
	case err == pflag.ErrHelp:
		return false, 0
	case err != nil:
		fmt.Fprintf(stderr, "%s: %v\n", who, err)
		if long := oneDashLong(args); long != "" {
			fmt.Fprintf(stderr, "Options of more than one letter take two dashes: -%s\n", long)
		}
		fmt.Fprintf(stderr, "Run \"%s --help\" for the options.\n", who)
		return false, 2
	case fs.NArg() > 0:
		fmt.Fprintf(stderr, "%s: unexpected argument %q\n", who, fs.Arg(0))
		return false, 2
	}
	return true, 0
}

// oneDashLong returns the first argument that looks like an option of
// several letters written with one dash, as Go's own tools take them, or
// an empty string.
func oneDashLong(args []string) string {
	for _, arg := range args {
		if arg == "--" {
			break
		}
		name, _, _ := strings.Cut(arg, "=")
		if len(name) > 2 && name[0] == '-' && name[1] != '-' {
			return arg
		}
	}
	return ""
}

// cmdRun runs the instruments. As the application it also shows the icon
// in the tray and opens the window; see [desktop].
func cmdRun(ctx context.Context, args []string, stderr io.Writer, app bool) int {
	ctx, quit := context.WithCancel(ctx)
	defer quit()
	o, code, ok := parseRunOptions(args, stderr, app)
	if !ok {
		return code
	}
	if !o.noPony {
		// When HIDI has stopped, the pony of HIDI 1 says goodbye.
		defer fmt.Fprint(os.Stdout, pony)
	}
	if !o.headless {
		// Started by a double click on Windows, HIDI has a console
		// window of its own that nobody asked for.
		leaveOwnConsole()
	}
	var err error

	level := slog.LevelInfo
	if o.verbose || o.logMIDI {
		level = slog.LevelDebug
	}
	file, isFile := stderr.(*os.File)
	colour := !o.noColour && isFile && logging.TerminalColour(file)
	// On a terminal the last lines show the state of HIDI, and the log
	// runs above them.
	var footer *logging.Footer
	logOutput := stderr
	if !o.noStatus && isFile && logging.IsTerminal(file) {
		footer = logging.NewFooter(stderr)
		footer.Rows = func() int { return logging.TerminalRows(file) }
		logOutput = footer
	}
	// What is written follows --verbose; what is kept for the window and
	// the monitor is everything, details too, so that the window's log
	// can show them when asked, whatever HIDI was started with. None of
	// the details comes with every event, but for --log-midi, which is
	// asked for.
	logs := logging.New(logging.Options{
		Output:    logOutput,
		Colour:    colour,
		Level:     level,
		KeepLevel: slog.LevelDebug,
		// Writing the log must never hold up an instrument.
		Queue: 4096,
	})
	defer logs.Close()
	log := logs.Logger("hidi")
	inputLog := logs.Logger("input")

	// The control socket comes first: it is also what tells a second HIDI
	// that one is running, before it would open any device.
	var server *ipc.Server
	if o.socket != "" {
		server, err = ipc.Listen(o.socket)
		switch {
		case errors.Is(err, ipc.ErrRunning) && !o.headless:
			// Starting the application again shows the one that runs.
			return cmdGui(ctx, o.windowArgs(), stderr)
		case errors.Is(err, ipc.ErrRunning):
			log.Error("HIDI is already running; see \"hidi status\"", "socket", o.socket)
			return 1
		case err != nil:
			log.Warn("control socket unavailable; commands such as \"hidi status\" will not work", "error", err)
		default:
			defer server.Close() // for every way out before it is served
		}
	}
	if !o.headless {
		if err := placeShortcut(); err != nil {
			log.Debug("failed to update desktop entry", "error", err)
		}
	}

	configLog := logs.Logger("config")
	reportProblems := func(problems []config.Problem) {
		for _, p := range problems {
			configLog.Error("invalid profile", "file", p.File, "error", p.Err)
		}
	}
	// Now HIDI's directory is made ready: filled on the first start.
	pl := findPlace(o.root, o.profilesDir, true)
	if note, ok := ctx.Value(startNote{}).(string); ok {
		configLog.Warn(note)
	}
	for _, note := range pl.notes {
		configLog.Info(note)
	}
	for _, problem := range pl.problems {
		configLog.Warn(problem)
	}
	profiles, problems, err := pl.load()
	if err != nil {
		configLog.Error("failed to load built-in profiles", "error", err)
		return 1
	}
	reportProblems(problems)
	if pl.profiles != "" {
		configLog.Info("profiles loaded", "directory", pl.profiles, "profiles", len(profiles))
	}
	source, err := backend.Devices(func(what string, err error) {
		inputLog.Warn("input device unavailable", "device", what, "error", err)
	})
	if err != nil {
		log.Error("failed to monitor input devices", "error", err)
		return 1
	}
	defer source.Close()

	grab := grabPolicy(o.grabKeyboards, o.grabGamepads)

	log.Info("HIDI started; press Ctrl+C to stop", "version", buildinfo.Get().String())
	if how := priority.Raise(ctx); how != "" {
		log.Debug("process priority raised", "priority", how)
	}
	switch {
	case len(o.toggle) == 0:
		log.Info("toggle key is defined per profile (" + engine.GlobalToggleName + "); default keyboard profile: Caps Lock")
	case o.toggleTap && len(o.toggle) == 1:
		log.Info("global toggle key (tap)", "key", formatToggle(o.toggle))
	default:
		log.Info("global toggle key", "keys", formatToggle(o.toggle))
	}
	if o.grabKeyboards {
		log.Info("keyboard typing is blocked while HIDI is on")
	}
	if o.startOff {
		// Said, because a HIDI that plays nothing looks broken: without
		// a window nothing else tells.
		log.Info("HIDI is off; use the toggle key, \"hidi on\" or the --on option to turn it on")
	}
	// Lighting the keys: a hub that talks to OpenRGB, and MIDI devices
	// that other programs can send to, so that their notes show too.
	// The hub is always there and reaches for a server only while the
	// lights are turned on, which the settings can change while HIDI runs.
	lightsOn, lightsAddress := o.lightsOn, o.lightsAddress
	var changes ipc.Notifier
	var address atomic.Pointer[string]
	address.Store(&lightsAddress)
	hub := light.NewHub(light.Options{
		Connect:   func() (light.Server, error) { return openrgb.Connect(*address.Load(), "HIDI") },
		Container: backend.Container,
		Colours:   pl.settings.Lights.Colours,
		Changed:   changes.Notify,
		Logger:    logs.Logger("lights"),
		Disabled:  !lightsOn,
	})
	lightsDone := make(chan struct{})
	go func() {
		defer close(lightsDone)
		hub.Run(ctx)
	}()
	lights := func(info control.DeviceInfo, preview bool) instrument.Light {
		if preview {
			return hub.Preview(info)
		}
		return hub.Attach(info)
	}
	if lightsOn {
		log.Info("key lighting enabled (OpenRGB)", "address", lightsAddress)
	}
	// The ports every instrument also sends to. A port that is not there
	// yet is connected when it appears, so a MIDI interface can be
	// plugged in later; and which ports these are can change while HIDI
	// runs.
	router := output.NewRouter(backend.Ports, output.MatchPorts(nil), logs.Logger("output"))
	router.Choose(o.connect)
	router.SetRawMemory(loadRawPorts(pl.paths.RawMIDI(), configLog), func(m []output.RawMemory) { saveRawPorts(pl.paths.RawMIDI(), m, configLog) })
	router.SetRawMode(o.rawMode)
	if err := backend.StartGuard(); err != nil {
		log.Warn("notes may keep sounding if HIDI is killed; failed to start the helper process", "error", err)
	}
	go router.Run(ctx, time.Second)
	remote := newNetwork(pl.settings, logs.Logger("network"), logs.Logger("bluetooth"), changes.Notify)
	endNetwork := remote.start()
	defer endNetwork()
	openEndpoint := func(name string) (output.Endpoint, error) {
		if !remote.local.Load() {
			return output.WithBuses(nil, remote.session, remote.bluetooth), nil
		}
		// Two-way MIDI devices, so that the notes other programs send
		// show on the keys when the lights are on.
		e, err := backend.OpenDuplexEndpoint(name, remote.midi2.Load())
		if err != nil {
			return nil, err
		}
		return output.WithBuses(router.Add(strings.TrimPrefix(name, instrument.EndpointPrefix), e), remote.session, remote.bluetooth), nil
	}
	if len(o.connect) > 0 {
		log.Info("additional MIDI outputs enabled", "ports", strings.Join(o.connect, ", "))
	}
	switch o.rawMode {
	case output.RawAutomatic:
		log.Info("virtual raw MIDI ports enabled (automatic assignment)")
	case output.RawManual:
		log.Info("virtual raw MIDI ports enabled (manual assignment)")
	}
	// What was chosen for single devices, kept between runs in the
	// state directory.
	prefs := &prefsWriter{path: pl.paths.Devices(), log: configLog}
	defer prefs.wait()
	manager := instrument.NewManager(instrument.Options{
		Prefs:          loadPrefs(prefs.path, configLog),
		ByModel:        byModel(pl.settings.Devices.ByModel),
		SavePrefs:      prefs.save,
		Allow:          allowed(pl.settings.Devices),
		LearnThreshold: float64(pl.settings.Input.LearnThreshold) / 100,
		Playing:        playingOf(pl.settings, remote.midi2.Load()),
		Profiles:       profiles,
		OpenEndpoint:   openEndpoint,
		Logger:         logs.Logger("instrument"),
		Grab:           grab,
		Toggle:         o.toggle,
		ToggleTap:      o.toggleTap,
		StartInactive:  o.startOff,
		Lights:         lights,
		LogMIDI:        o.logMIDI,
		Changed:        changes.Notify,
	})
	// Which device has which raw MIDI port goes by the devices and by what
	// the user chose, which the manager knows.
	router.FollowRaw(manager.RawWishes, changes.Notify)
	var shownToggle atomic.Pointer[string]
	showToggle := func(keys []control.Code) {
		text := formatToggle(keys)
		shownToggle.Store(&text)
		changes.Notify()
	}
	showToggle(o.toggle)
	footerDone := make(chan struct{})
	if footer != nil {
		changed, stop := changes.Listen()
		go func() {
			defer close(footerDone)
			defer stop()
			for {
				footer.Set(footerLines(snapshot(manager, nil), *shownToggle.Load(), colour))
				select {
				case <-ctx.Done():
					// What is logged while stopping stays on the screen.
					footer.Close()
					return
				case <-changed:
				}
				// A played instrument changes with every key; the eye
				// does not need more than this.
				time.Sleep(footerPause)
			}
		}()
	} else {
		close(footerDone)
	}
	served := make(chan struct{})
	// Profiles the window tries before they are saved take the place of
	// their files.
	tried := &previews{profiles: profiles, use: manager.SetProfiles}
	host := controlHost(manager, router, logs, &changes, &seenDevices{})
	host.Pair = remote.pair
	withLights := host.Snapshot
	host.Snapshot = func() ipc.Snapshot {
		s := withLights()
		s.OpenRGB, s.OpenRGBProblem = openRGBState(hub.Connection())
		remote.describe(&s)
		return s
	}
	// The settings HIDI runs by. The window changes them as the user
	// does, without writing anything; a changed file changes them too.
	live := newLiveSettings(o, pl.settings, manager, hub, &address, router, remote, configLog, showToggle, changes.Notify)
	host.TrySettings = func(text string) error {
		s, err := settings.Parse([]byte(text))
		if err != nil {
			return err
		}
		live.try(s)
		return nil
	}
	host.Settings = live.text
	// The window says when it wrote a profile, so that nobody waits for
	// the next look at the directory.
	look := make(chan struct{}, 1)
	if pl.profiles != "" {
		host.Reload = func() {
			select {
			case look <- struct{}{}:
			default: // a look is asked for already
			}
		}
	}
	host.Preview = func(file, text string) error {
		if _, err := tried.set(file, text); err != nil {
			return err
		}
		if text == "" {
			configLog.Debug("profile preview ended; using saved file", "file", file)
		} else {
			configLog.Debug("previewing unsaved profile", "file", file)
		}
		return nil
	}
	if server != nil {
		go func() {
			defer close(served)
			server.Serve(ctx, host)
		}()
	} else {
		close(served)
	}
	desktopDone := make(chan struct{})
	var nothingToShow atomic.Bool
	if o.headless {
		close(desktopDone)
	} else {
		d := desktop{show: o.showWindow || pl.settings.Window.ShowAtStart, host: host, log: logs.Logger("desktop"), quit: quit}
		d.failed = func() { nothingToShow.Store(true) }
		if server != nil {
			d.windowArgs, d.socket = o.windowArgs(), o.socket
		}
		go func() {
			defer close(desktopDone)
			d.run(ctx)
		}()
	}
	if pl.profiles != "" {
		go config.Watch(ctx, pl.profiles, time.Second, look, pl.load, func(profiles []*config.Profile, problems []config.Problem) {
			configLog.Info("profiles changed; reloading", "profiles", len(profiles))
			reportProblems(problems)
			tried.loaded(profiles) // and in use
		})
	}
	if pl.settingsFile != "" {
		settingsFile := pl.settingsFile
		go settings.Watch(ctx, settingsFile, time.Second, func(s settings.Settings, err error) {
			if err != nil {
				configLog.Error("invalid settings file; changes ignored", "file", settingsFile, "error", err)
				return
			}
			live.fileChanged(s)
		})
	}
	stopped := make(chan struct{}) // when all is quiet and put away
	// HIDI is off while the user is away from the session, as far as
	// the system tells.
	go func() {
		awayLog := logs.Logger("session")
		err := away.Watch(ctx, awayLog, away.Handler{
			Away: func(away.Reason) { manager.SetAway(true, false) },
			Back: func(had away.Reasons) {
				// A prompt of the User Account Control alone is no
				// lock to stay off after.
				manager.SetAway(false, live.stayOffAfterLock() && !had.Only(away.Secure))
			},
			// Keys may have gone up unseen, the L of Win+L for one.
			Missed: manager.Resync,
			Quiet: func() {
				wait, done := context.WithTimeout(ctx, quietWait)
				defer done()
				manager.Settle(wait)
				hub.Settle(wait)
			},
			Ending: func() {
				quit()
				select {
				case <-stopped:
				case <-time.After(endingWait):
				}
			},
		})
		if err != nil {
			awayLog.Debug("screen lock and sleep detection unavailable", "error", err)
		}
	}()
	go watchFrozen(ctx, frozenCheck, manager.Answer, endFrozen)
	manager.Run(ctx, source.Devices)
	quit() // also when the manager ended by itself
	endNetwork()
	<-footerDone
	<-served
	<-desktopDone
	<-lightsDone // the lights are left evenly lit
	close(stopped)
	if nothingToShow.Load() {
		log.Error("HIDI stopped: no tray icon or window available; use --headless on systems without a desktop")
		return 1
	}
	log.Info("HIDI stopped")
	return 0
}

// endingWait is how long HIDI takes at the most to stop when the user signs
// out: Windows ends a program that does not answer within five seconds.
const endingWait = 4 * time.Second

// quietWait is how long HIDI takes at the most, before the system sleeps,
// to silence the instruments and set the lights: Windows waits about two
// seconds, logind five as it comes.
const quietWait = 1500 * time.Millisecond

// footerPause is the least time between two drawings of the lines at the
// bottom of the terminal.
const footerPause = 100 * time.Millisecond

// parseToggle reads a key combination written like "KEY_A+KEY_B".
func parseToggle(s string) ([]control.Code, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	var keys []control.Code
	for name := range strings.SplitSeq(s, "+") {
		code, err := control.ParseCode(strings.TrimSpace(name))
		if err != nil {
			return nil, err
		}
		if code.Kind != control.KindKey {
			return nil, fmt.Errorf("%v is not a key", code)
		}
		if slices.Contains(keys, code) {
			return nil, fmt.Errorf("%v is listed twice", code)
		}
		keys = append(keys, code)
	}
	return keys, nil
}

func formatToggle(keys []control.Code) string {
	names := make([]string, len(keys))
	for i, k := range keys {
		names[i] = k.String()
	}
	return strings.Join(names, "+")
}

// listFlag is an option that may be given several times.
type listFlag []string

func (l *listFlag) String() string { return strings.Join(*l, ", ") }

// Type names the value in the help.
func (l *listFlag) Type() string { return "port" }

func (l *listFlag) Set(value string) error {
	if strings.TrimSpace(value) == "" {
		return errors.New("must not be empty")
	}
	*l = append(*l, strings.TrimSpace(value))
	return nil
}

// cmdPorts lists the MIDI ports that exist on the system and accept input.
func cmdPorts(args []string, stdout, stderr io.Writer) int {
	fs := pflag.NewFlagSet("ports", pflag.ContinueOnError)
	if ok, code := parseFlags(fs, args, stderr); !ok {
		return code
	}
	ports, err := backend.Ports()
	if err != nil {
		fmt.Fprintf(stderr, "hidi ports: %v\n", err)
		return 1
	}
	for _, p := range ports {
		fmt.Fprintf(stdout, "%-8s %s\n", p.ID, p.Name)
	}
	if len(ports) == 0 {
		fmt.Fprintln(stderr, "hidi ports: no MIDI ports found")
	}
	return 0
}

// cmdProfiles lists the profiles and what is wrong with the files that
// cannot be used, or writes the built-in profiles out as files to edit.
func cmdProfiles(args []string, stdout, stderr io.Writer) int {
	fs := pflag.NewFlagSet("profiles", pflag.ContinueOnError)
	root, profilesDir := placeFlags(fs)
	export := fs.Bool("export", false, "export the built-in profiles to the profiles directory; existing files are kept")
	if ok, code := parseFlags(fs, args, stderr); !ok {
		return code
	}
	pl := findPlace(*root, *profilesDir, false)
	pl.tell(stderr, "profiles")

	if *export {
		if *profilesDir == "" {
			// HIDI's own directory has them already, and keeps them.
			if pl.paths.Factory != "" {
				fmt.Fprintf(stderr, "hidi profiles: factory profiles are in\n  %s\nTo customise one, copy it to\n  %s\nor use \"Customise\" in the window. --export requires a directory set with --profiles.\n", pl.paths.Factory, pl.paths.User)
			} else {
				fmt.Fprintln(stderr, "hidi profiles: --export requires a directory; set --profiles")
			}
			return 2
		}
		written, skipped, err := config.WriteBuiltin(*profilesDir)
		for _, file := range written {
			fmt.Fprintf(stdout, "written  %s\n", file)
		}
		for _, file := range skipped {
			fmt.Fprintf(stdout, "kept     %s (already exists)\n", file)
		}
		if err != nil {
			fmt.Fprintf(stderr, "hidi profiles: %v\n", err)
			return 1
		}
		return 0
	}

	profiles, problems, err := pl.load()
	if err != nil {
		fmt.Fprintf(stderr, "hidi profiles: failed to load built-in profiles: %v\n", err)
		return 1
	}
	switch {
	case pl.managed:
		fmt.Fprintf(stdout, "The factory profiles are in %s\nCustom profiles are in %s and take precedence\n\n", pl.paths.Factory, pl.paths.User)
	case pl.profiles != "":
		fmt.Fprintf(stdout, "Reading profiles from %s in addition to the built-in ones\n\n", pl.profiles)
	default:
		fmt.Fprint(stdout, "Only the built-in profiles are in use\n\n")
	}
	// Later profiles take precedence, so the user's own come first here.
	for _, p := range slices.Backward(profiles) {
		fmt.Fprintf(stdout, "%-26q %-8s %-34s for %s\n", p.Name, p.Kind, p.Source, p.Match)
	}
	for _, p := range problems {
		fmt.Fprintf(stderr, "\nhidi profiles: invalid profile: %v\n", p)
	}
	if len(problems) > 0 {
		return 1
	}
	return 0
}

func cmdDevices(args []string, stdout, stderr io.Writer) int {
	fs := pflag.NewFlagSet("devices", pflag.ContinueOnError)
	root, profilesDir := placeFlags(fs)
	if ok, code := parseFlags(fs, args, stderr); !ok {
		return code
	}

	pl := findPlace(*root, *profilesDir, false)
	pl.tell(stderr, "devices")
	profiles, problems, err := pl.load()
	if err != nil {
		fmt.Fprintf(stderr, "hidi devices: failed to load built-in profiles: %v\n", err)
		return 1
	}
	for _, p := range problems {
		fmt.Fprintf(stderr, "hidi devices: invalid profile: %v\n", p)
	}
	source, err := backend.Devices(func(what string, err error) {
		fmt.Fprintf(stderr, "hidi devices: failed to use %s: %v\n", what, err)
	})
	if err != nil {
		fmt.Fprintf(stderr, "hidi devices: %v\n", err)
		return 1
	}
	defer source.Close()

	// The devices that are already connected arrive right away. Listing
	// ends once nothing new has arrived for a moment.
	var lines []string
	quiet := time.NewTimer(time.Second)
	defer quiet.Stop()
collect:
	for {
		select {
		case dev, ok := <-source.Devices:
			if !ok {
				break collect
			}
			info := dev.Info()
			dev.Close()
			profile := "-"
			if p := config.Select(profiles, info); p != nil {
				profile = p.Name
			}
			line := fmt.Sprintf("%-10s %s  %-40q profile: %s", info.Type, info.Hardware, info.Name, profile)
			if info.Location != "" {
				// Where it is plugged in tells two devices of one
				// model apart, and shows what HIDI took for one device.
				line += "  at " + info.Location
			}
			lines = append(lines, line)
			quiet.Reset(500 * time.Millisecond)
		case <-quiet.C:
			break collect
		}
	}

	sort.Strings(lines)
	for _, line := range lines {
		fmt.Fprintln(stdout, line)
	}
	if len(lines) == 0 {
		fmt.Fprintln(stderr, "hidi devices: no input devices found")
	}
	return 0
}
