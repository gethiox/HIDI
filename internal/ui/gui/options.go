package gui

import (
	"context"
	"time"

	"github.com/gethiox/HIDI/internal/ipc"
	"github.com/gethiox/HIDI/internal/output"
	"github.com/gethiox/HIDI/internal/settings"
	"github.com/gethiox/HIDI/internal/update"
)

// Controller is the running HIDI as the window needs it; *ipc.Client is
// one.
type Controller interface {
	Watch(ctx context.Context, logs int, onSnapshot func(ipc.Snapshot), onLog func(ipc.LogLine)) error
	Toggle(ctx context.Context) (ipc.Snapshot, error)
	ToggleLearning(ctx context.Context) (ipc.Snapshot, error)
	// TrySettings makes HIDI behave by settings, written as the settings
	// file is, without saving them.
	TrySettings(ctx context.Context, text string) error
	// Settings returns the settings HIDI goes by, which may hold what
	// was changed and not saved.
	Settings(ctx context.Context) (string, error)
	// SetLights sets what HIDI does with the lights of a keyboard, named
	// by its ID in the snapshot: "on", "off" or "simulated".
	SetLights(ctx context.Context, id, mode string) error
	// SetRawPort chooses the Virtual Raw MIDI port of a device, named by
	// its ID in the snapshot: a number from 1, 0 to leave it to HIDI, or
	// -1 for none.
	SetRawPort(ctx context.Context, id string, port int) error
	// ToggleDevice turns one device off or on by itself, named by its
	// ID in the snapshot.
	ToggleDevice(ctx context.Context, id string) (ipc.Snapshot, error)
	// DeviceCommand makes one device, named by its MIDI device's name in
	// the snapshot, carry out a command named as in a profile, as a key of its own
	// would.
	DeviceCommand(ctx context.Context, id, command string) error
	// Preview makes HIDI use text in place of a profile file until the
	// file says the same; an empty text ends that. Unsaved returns the
	// profiles HIDI uses so.
	Preview(ctx context.Context, file, text string) error
	Unsaved(ctx context.Context) ([]ipc.UnsavedProfile, error)
	// Reload asks HIDI to look at its profile files now, after the
	// window wrote one.
	Reload(ctx context.Context) error
}

// Options change how the window behaves.
type Options struct {
	// FPS limits how often the window is drawn. Zero means no limit: the
	// window keeps to the monitor's refresh rate.
	FPS int
	// BackgroundFPS limits how often the window is drawn while another
	// window has the focus. Zero means no limit of its own: FPS still
	// applies, as it does in front.
	BackgroundFPS int
	// Scale is the size of everything the window draws, in hundredths
	// of its ordinary size; zero means the ordinary size.
	Scale int
	// LogHeight is the height of the log when the window opens, in
	// pixels. Zero shows only its last line.
	LogHeight int
	// Screenshot, if set, is a file the window saves a picture of itself
	// to after a moment, and then closes. It is for the documentation and
	// for tests.
	Screenshot string
	// Paths says where HIDI's settings and profiles are, for the settings
	// view. An empty Root means there is no such directory.
	Paths settings.Paths
	// ShowSettings opens the window with the settings showing.
	ShowSettings bool
	// SnapshotPace, if set, is told how often the window wants HIDI's
	// state at the most, once the window knows its monitor and before it
	// starts to follow HIDI.
	SnapshotPace func(time.Duration)
	// Ports, if set, lists the MIDI ports that exist, for choosing those
	// every instrument also sends to.
	Ports func() ([]output.Port, error)
	// ShowAll draws the input and the notes of every instrument,
	// whatever the settings say. It is for pictures.
	ShowAll bool
	// Report saves a report about the devices and settings and returns its
	// file.
	Report func(context.Context) (file string, err error)
	// Version is the version of this HIDI, and CheckUpdate, if set, asks
	// for the newest release. The window asks only while the settings
	// say that it may.
	Version     string
	CheckUpdate func(context.Context) (update.Result, error)
	// EditProfile, if set, is a profile file the window opens with, ready
	// to be changed.
	EditProfile string
	// Claim is the right to be the window of this HIDI, through which
	// another start of HIDI has the window come forward. It may be nil.
	Claim *ipc.Window
	// Drawn, if set, is told of every frame: the texts that can be seen,
	// in the order they were drawn. It is for tests, which find in it what
	// to click on and what came of it.
	Drawn func([]Text)
}

// Text is a text in the window, and where: in the points the pointer is
// measured in.
type Text struct {
	Text                string
	X, Y, Width, Height float32
	// Covered says that the pointer does not reach it, since something
	// else is in front, or since it does not apply as things are.
	Covered bool
}
