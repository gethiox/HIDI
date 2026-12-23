package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/spf13/pflag"

	"github.com/gethiox/HIDI/internal/backend"
	"github.com/gethiox/HIDI/internal/buildinfo"
	"github.com/gethiox/HIDI/internal/ipc"
	"github.com/gethiox/HIDI/internal/ui/gui"
	"github.com/gethiox/HIDI/internal/update"
)

// cmdGui opens HIDI's window until it is closed or the command is
// interrupted. The window is a client of the running HIDI and does not
// start or stop it.
func cmdGui(ctx context.Context, args []string, stderr io.Writer) int {
	fs := pflag.NewFlagSet("gui", pflag.ContinueOnError)
	socket := socketFlag(fs)
	var opts gui.Options
	fs.IntVar(&opts.FPS, "fps", 0, "frame rate limit; 0 uses the refresh rate of the monitor")
	fs.IntVar(&opts.BackgroundFPS, "background-fps", 0, "frame rate limit while the window is not focused; 0 disables this limit")
	fs.IntVar(&opts.LogHeight, "log-height", 0, "open the window with a log of this height in pixels")
	fs.StringVar(&opts.Screenshot, "screenshot", "", "save a screenshot of the window to this `file` and exit")
	fs.BoolVar(&opts.ShowSettings, "settings", false, "open the window with the settings page")
	fs.BoolVar(&opts.ShowAll, "show-all", false, "show the input and output of every instrument (overrides settings)")
	fs.StringVar(&opts.EditProfile, "edit", "", "open the window with this profile `file` in the editor")
	root := configFlag(fs)
	if ok, code := parseFlags(fs, args, stderr); !ok {
		return code
	}
	// The settings file gives what the command line leaves open.
	pl := findPlace(*root, "", false)
	pl.tell(stderr, "gui")
	given := map[string]bool{}
	fs.Visit(func(f *pflag.Flag) { given[f.Name] = true })
	if !given["fps"] {
		opts.FPS = pl.settings.Window.FPS
	}
	if !given["background-fps"] {
		opts.BackgroundFPS = pl.settings.Window.BackgroundFPS
	}
	opts.Paths = pl.paths
	// Whether a newer HIDI is looked for is up to the settings; this is
	// only how. HIDI_UPDATE_URL names another place to ask, for trying
	// it out.
	version := buildinfo.Get().Version
	opts.Version = version
	opts.CheckUpdate = func(ctx context.Context) (update.Result, error) {
		url := update.URLFor(version)
		if other := os.Getenv("HIDI_UPDATE_URL"); other != "" {
			url = other
		}
		return update.Check(ctx, &http.Client{Timeout: 20 * time.Second}, url, version)
	}
	opts.Ports = backend.Ports
	opts.Scale = pl.settings.Window.Scale
	if opts.FPS < 0 || opts.BackgroundFPS < 0 || opts.LogHeight < 0 {
		fmt.Fprintln(stderr, "hidi gui: --fps, --background-fps and --log-height cannot be negative")
		return 2
	}
	// The window draws moving axes, so it asks for HIDI's state as often
	// as its monitor shows a picture.
	client := ipc.NewClient(*socket)
	opts.SnapshotPace = func(every time.Duration) { client.SnapshotEvery = every }
	if err := gui.Run(ctx, client, opts); err != nil {
		fmt.Fprintf(stderr, "hidi gui: %v\n", err)
		return 1
	}
	return 0
}
