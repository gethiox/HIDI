# HIDI architecture

This document describes how HIDI 2 is built. It is the reference for where
new code belongs; update it in the same change that changes the design.

## Goals

- Every input device (keyboard, game controller) becomes one independent MIDI
  instrument that appears and disappears with the device.
- Linux and Windows are first-class. macOS is out of scope for now, but nothing
  in the core may assume a platform.
- No cgo in the core or the headless build, so every target cross-compiles
  with a plain `go build`.
- The engine is usable headless. The terminal views and the graphical UI are
  clients of the same running engine.
- Library code never exits the process or panics on bad input; errors are
  returned and surfaced to the user.

## Overview

```
 input backends            core engine                 output backends
┌───────────────┐   ┌──────────────────────────┐   ┌────────────────────────┐
│ evdev (Linux) │   │ bindings, layers, state  │   │ ALSA sequencer (Linux) │
│ Raw Input     │──▶│ tracking, velocity       │──▶│ Windows MIDI Services  │
│ (Windows)     │   │                          │   │ existing hardware port │
│               │   │                          │   │ network (RTP-MIDI)     │
│               │   │                          │   │ Bluetooth (Linux)      │
│               │   │                          │   │ serial port (Linux)    │
└───────────────┘   └──────────────────────────┘   └────────────────────────┘
        ▲                        ▲                             ▲
        └─────────── instrument: device lifecycle ─────────────┘
                                 ▲
                      IPC ───────┴─────── tray
                       ▲
          CLI views ───┴─── graphical UI
```

One *instrument* is the unit of work: one input device, one configuration, one
engine instance and one MIDI endpoint. Instruments do not share state; what
sends to the network, over Bluetooth and to a serial port is shared by all.

## Packages

All packages live under `internal/`; HIDI does not offer a Go API.

| Package | Status | Responsibility |
|---|---|---|
| `cmd/hidi` | exists | Command line entry point. Parses arguments and calls into `internal/`. |
| `buildinfo` | exists | Version of the running binary. |
| `assets` | exists | Files embedded into the binary. `assets/icon` holds the shapes of HIDI's icon, from the drawing `hidi.svg` beside it, and fills them at any size in the colours of a state: for the tray, the window and the Windows program file. |
| `update` | exists | Asks GitHub for the newest release and compares versions. Only the window uses it, and only where the settings allow. |
| `away` | exists | Notices when the user is away from the session (locked, another user at the screen, asleep), so that HIDI is off meanwhile. |
| `midi` | exists | MIDI message types and encoding (MIDI 1.0 bytes and UMP). No I/O. |
| `control` | exists | Platform-neutral input model: device identity, control codes, events. |
| `engine` | exists | Turns control events into MIDI messages for one instrument. Pure and deterministic. |
| `config` | exists | Profiles: their format and its version, reading, validation, editing. |
| `input` | exists | Input device interface, with one subpackage per platform: `evdev` on Linux, and on Windows `rawinput` for keyboards and most game controllers and `xinput` for Xbox controllers. |
| `output` | exists | MIDI output backend interface and the router that connects endpoints to existing ports and gives out the raw MIDI ports, with one subpackage per transport: `alsaseq` on Linux, `winmidi` (Windows MIDI Services) on Windows, `rtpmidi` for the network on both, and `blemidi` for Bluetooth and `serialmidi` for a serial port on Linux. The router, sending to existing ports, is Linux only so far. |
| `mdns` | exists | Announces a service on the local network, and finds the address of a `.local` name. |
| `instrument` | exists | Device lifecycle: matches devices to profiles, starts and stops instruments, turns them on and off, and grabs their devices. Before the engine it thins out axis input and drops the trembling of resting axes, and it shares out what a MIDI connection carries; it counts what comes in and goes out. |
| `backend` | exists | Selects the input and output implementations for the platform. |
| `logging` | exists | `log/slog` handler with coloured output and an in-memory buffer for the UIs, and the footer that keeps lines at the bottom of a terminal while the log runs above. |
| `light` | exists | What the keys of a keyboard show for the state of its instrument, and a hub that sends it to the keyboard's lights through an OpenRGB server (`light/openrgb` is the client). |
| `settings` | exists | HIDI's own settings, where HIDI keeps its files, and filling that directory on the first start. |
| `ipc` | exists | Local control protocol between the running HIDI and its clients. |
| `ui` | exists | The interfaces of the desktop. `ui/tray` is the icon in the notification area and `ui/gui` the window. The terminal views live in `cmd/hidi`. |
| `blink` | exists | The blinking of learning mode, by the clock alone, so that the icon, the window and a keyboard's lights blink together. |
| `crashlog` | exists | Keeps what the Go runtime prints when HIDI dies in a file, so that the next start can say where it is. |
| `priority` | exists | Has the system run HIDI before ordinary programs, where it may. |
| `e2e` | exists | The end-to-end tests on Linux: the real program, keyboards made in software, and a MIDI receiver. HIDI is played, stopped, killed, used at random and timed, and the power of its disk is cut. No code of its own. |

### Dependency rules

- `midi` and `control` import nothing from HIDI.
- `engine` imports only `midi`, `control` and the parsed configuration types.
  It performs no I/O and starts no goroutines, so its behaviour is fully
  covered by unit tests.
- Platform-specific code is confined to subpackages of `input`, `output` and
  `ui`. `backend` chooses among them with build constraints and is the only
  other package that may use `//go:build` or import a platform package. The
  exceptions are `away`, which listens to logind or to Windows' session
  notifications, `logging`, which has to switch on colour support in the
  Windows console, `ipc`, which locks the file beside its socket the way
  each system does, and `cmd/hidi`, which joins or opens a console on
  Windows and completes the desktop entry on Linux.
- `instrument` is the only package that wires devices to engines and
  outputs. It sees them through the interfaces of `input` and `output`.

## Design decisions

### Input model

Every control reports a value from 0 to 1. A digital key is a control that
only reports 0 and 1. Sticks, triggers, pressure-sensitive buttons and analog
keyboards use the same event type, so the engine has one binding model for all
of them.

Controls are named with the Linux input event names (`KEY_A`, `BTN_SOUTH`,
`ABS_X`). They identify physical positions rather than characters, which is
what an instrument needs. Other platforms translate their native codes to these
names in the input backend.

### Press-time resolution

A binding is resolved when a control is pressed, and the release always undoes
exactly what the press did. Changing octave, channel, mapping or layer while
controls are held therefore never leaves a note hanging. The same rule applies
to continuous controllers: the engine remembers what it last sent and returns
it to rest when its device disconnects or its profile changes, and, as far as
the settings say so, when HIDI or the device is turned off.

### MIDI messages

Messages are typed values with full-resolution fields. Output backends encode
them as MIDI 1.0 bytes or as Universal MIDI Packets, of MIDI 1.0 or, with
`midi_2`, of MIDI 2.0. HIDI generates channel voice messages only.

### Outputs

Each instrument writes to one output of its own, and to those all of them
share, see below. The default on every platform is a
virtual MIDI endpoint created for that instrument:

- Linux: an ALSA sequencer port, implemented in Go against the kernel
  interface.
- Windows: a virtual device created through the in-box Windows MIDI Services
  API (`Windows.Devices.Midi2`), which requires Windows 11 25H2 or later. The
  `winmidi` package calls this WinRT API without cgo, through the interface
  tables. Until Windows ships the API's DLL, which Microsoft announces for
  2027, the preview copy of `Windows.Devices.Midi2.dll` has to sit beside
  `HIDI.exe`; the package asks Windows first and falls back to that copy.
  `docs/research/windows-midi-abi.md` records the interface facts and where
  each comes from.

An instrument can also be connected to existing MIDI ports. That covers a
single-board computer bridging to a hardware MIDI interface or acting as a USB
MIDI gadget. The virtual endpoint stays in either case: a connection is a
subscription from the endpoint to the port, the same thing `aconnect` makes.
`output.Router` keeps the chosen connections in place by looking at the list
of ports once a second, so an interface that is plugged in later, or again,
is connected when it appears.

Programs that read raw MIDI devices only, as Bitwig Studio does on Linux,
see none of these ports. For them the router can also subscribe the kernel's
end of a Virtual Raw MIDI port (`snd-virmidi`) to each endpoint
(`output/raw.go`). Such a program knows a port by its place in the list, so
an instrument has to get the same one at every start, though devices arrive
in any order: a port the user chose is that device's; a port once given is
remembered (`rawmidi.json`) and given back; and devices without one wait
until none has arrived for a moment, and are then served in the order of
their names. With `raw_midi_ports = "manual"` only the user's choices count.

A MIDI 1.0 connection carries 3125 bytes a second, about a thousand
controller messages, and one stick can report as many positions. What is
sent beyond that is late, or dropped by the system without a look at what
it is, the end of a note included. So `instrument/pace.go` shares it out:

- A **signal** is something with positions to pass on: one axis, all that
  moves with time in an instrument, or the pointer. While its connection
  has room a signal is sent at once. Otherwise it waits, once, and its
  newest value goes out when its turn comes.
- The next turn is that of the signal that had the fewest. So all are
  updated equally often, whatever their devices report and whichever
  instrument they are of; one with less to say than its share gets all of
  it through; and one that was still for a while cannot save up turns.
- Notes, and all else that a press or a release causes, never wait. They
  count, and the signals get what they leave. An axis that acts as a button
  is a key here.
- Sending is at most 5 ms ahead of the connection, which is also the
  longest a note can sit behind controllers in an interface's buffer.
- Which instruments share a connection the router says (`output.Line`):
  those connected to the same port, directly or through another one that is
  connected to both. Every other instrument has its own.

This comes after `axis_rate`, which thins out each axis by itself.

What all instruments share, the network, Bluetooth and the serial port, is an `output.Bus`. A
bus is no endpoint: it never fails and never waits, so that a slow network
holds up no local MIDI device. `output.WithBuses` puts an instrument's own endpoint
and the buses together into the one endpoint the instrument sees. Without
`local_midi` it stands for the buses alone.

`output/rtpmidi` is that bus for the network: one AppleMIDI session with up
to 16 receivers, those that connect to HIDI and those HIDI connects to. MIDI
travels in RTP packets with the recovery journal of RFC 6295: every packet
also says what state the receiver should be in, for as long as it did not
confirm that it knows. After the last note HIDI repeats that a few times, so
that a lost note off never leaves a note hanging. One goroutine owns the
session, and its clock is a value, so that the tests move the time
themselves. HIDI receives no MIDI from the network.

`output/blemidi` is the bus for Bluetooth: MIDI over Bluetooth Low Energy,
with HIDI as the peripheral. BlueZ does the work with the radio; HIDI
registers a service, an announcement and, while pairing is allowed, an agent
with it over D-Bus. The service can be read and listened to over an encrypted
connection only, so by paired devices only. A packet goes out as a change of
the characteristic's value. BlueZ also offers a socket for that, but opens it
only when a device begins to listen, and it takes a paired device that comes
back for one that still does. BlueZ keeps everything it gets until the radio
took it, so positions are sent at most every 8 ms, and only the last one;
notes go at once. When HIDI leaves, it disconnects the devices it served, which would else wait
for a service that is gone. The unit tests have a made-up BlueZ on a private
bus; `TestBluetooth` has the real one, with adapters made in software.

`output/serialmidi` is the bus for a serial port: the bytes of MIDI 1.0, or
Universal MIDI Packets in frames, which the package's documentation describes.
What waits for the line is kept in HIDI and not in the buffers of the system,
which get a millisecond of it at a time: a newer position takes the place of
an older one, and a note overtakes positions that wait for longer than two
milliseconds. `firmware/pico` is the other end for a Raspberry Pi Pico;
`TestFirmware` builds the part of it that reads the line for the computer and
gives it what HIDI sends.

A bus carries MIDI 1.0 unless it is an `output.FineBus` that says otherwise.
As long as anything carries MIDI 2.0 the engine sends fine values, and
`output.WithBuses` spares the others the changes MIDI 1.0 cannot tell.

With `midi_2` the MIDI devices send MIDI 2.0. On Linux the sequencer client then
writes Universal MIDI Packets, and the kernel translates for clients without
MIDI 2.0. What has no MIDI 2.0 message of its own (`Message.UMP2`), a program
change or a controller that selects a bank or a parameter, goes out as a MIDI
1.0 event, of which the kernel makes the right one. A kernel built without
packets is found out by writing one before anything is connected. On Windows
the device sends both kinds of packet, and MIDI Services translates. The engine
sends a value again for a smaller change then (`Engine.SetFineValues`), and
`output.WithBuses` keeps from the buses what MIDI 1.0 cannot tell apart. How much
goes out in a second stays as `pacer` has it: an instrument cannot know whether
a cable is at the other end.

An output can break while HIDI runs: on Windows, a virtual device lives in
the MIDI service and is gone when that service's process ends. An
instrument whose send fails lets go of its output, gives its keys back to
the system and tries for a new output, after two seconds and then after
twice as long each time, up to thirty. An output may also say that it is
lost without anything being sent (`output.Checker`), and an instrument asks
every two seconds; the Windows output answers from the process the MIDI
service runs in, which it looks at once a second. A call into Windows that
does not return is given up after a time, and nothing more is asked of the
service for a while that grows from ten seconds to five minutes.

### Lights and MIDI input

`light.Paint` turns the state of an instrument into a colour for every key:
it is a pure function of what the keys do in the selected layout, the
instrument's state, the notes that sound and whether HIDI is on. A hub owns
the connection to OpenRGB, finds for each instrument the keyboard among the
server's controllers, and sends colours only when they changed.

A keyboard takes some tens of milliseconds to be written, and how OpenRGB
deals with updates that come faster differs between its versions. Before
1.0 (protocol versions up to 5) a controller notes that there is something
to write and forgets the note when the write in progress ends, so an update
that arrives during a write is lost until the next one. From 1.0 (protocol
6) an update waits until the write in progress is done, and the next write
is noted after it, so the last update always arrives; but every
controller's packets go through a queue of its own whose thread misses
being woken when a packet comes while it is busy, and the packet then waits
for the next one. The hub works with all of them at the keyboard's own
pace: it sends a change at once, then asks the server a question that is
answered in order, asked again every 20 ms until the answer comes (which
wakes the forgetful thread), and waits for the answer before it sends the
next change, which is then the newest scene. A server older than 1.0 is
sent what it was sent last a few more times over the following second; a
newer one is not, since every extra write would be one more that a change
has to wait for. Nothing is sent while nothing changes. The hub looks for a
keyboard's lights when it connects and when an instrument comes; a server
that says when its list of devices changed, as OpenRGB does, is asked again
then (the keyboards may have other numbers now) and every 30 seconds,
others every 3 seconds while a keyboard has none: asking stops the lights
for as long as the server takes to describe its devices. What the hub last sent is
also what the window draws as the glow of the keys. OpenRGB says where it reaches a keyboard, not which
input device that is, so the two are matched by model and, on Linux, by the
port the system reports for both.

What is done with one keyboard's lights is the user's choice, kept with
the devices that are turned off (`instrument.Prefs.Lights`): lit, as HIDI
comes; left alone, for which the instrument closes its lamp and the hub
leaves the keyboard evenly lit and lets go of it; or simulated, for which
the instrument takes a lamp of `Hub.Preview`, which never binds a keyboard
and only paints what it would show, for the window. A lamp that should
light its keyboard and does not says why (`Lamp.Why`): the hub is off, it
has no server, or the server has no lights for the keyboard.

HIDI does not talk to keyboards' lights itself. OpenRGB knows hundreds of
them and is what people who care about their lights run already; it stays a
separate program, reached over its network protocol.

So that the lights can show notes from elsewhere, an instrument's MIDI
device can be one that other programs also send to (`output.Receiver`). It
is only opened that way when the lights are on, because a device that
accepts MIDI has to keep reading it. What arrives is only looked at for
which notes are on; it is not passed on anywhere.

### What a device is

Whether hardware is a keyboard, a game controller, a mouse or none of them
decides whether it plays and which profile it gets. Windows says so itself.
Linux only lists the keys and axes of each evdev node, so `input/evdev`
works it out (`group.go`):

- A node with a key for every letter and no stick is a keyboard.
  Drivers give special keys and extra mouse buttons the codes of a game
  controller's buttons, so those that only carry on another numbering do
  not count.
- Axes without a button are the pedals or the handbrake of a game
  controller only where nothing else explains them: connected by USB, with
  the axes of a controller, and without the properties of a motion sensor
  or a touch surface.
- udev is asked about whatever looks like a game controller, and only to
  rule it out (`udev.go`): its hardware database knows devices, such as the
  LED controllers of some mainboards, that report a joystick they do not
  have. Without udev the rules stand alone.
- The nodes of one piece of hardware are then put together by kind, so that
  a keyboard with a joystick in it is an instrument of each.

`TestRealDevices` checks the rules against what 156 real devices report,
taken from the tests of SDL and libinput.

### Taking input away from the operating system

While an instrument is active its device does not type or click.

- Linux: the device is grabbed exclusively through evdev.
- Windows: there is no per-device grab. While HIDI is active, all keyboard
  input is suppressed with a low-level hook. Keys that pass are read per
  device through Raw Input. A key the hook swallows is not reported there,
  so the hook hands it to HIDI itself; the hook does not know the keyboard,
  and the key goes to the keyboard that Raw Input last saw typing
  (`rawinput.claims`). Windows has no way to keep a game controller from
  other programs, so `--grab-gamepads` has no effect there.

A profile can leave single keys to the system while the others play
(`"passthrough"`). The device is then shared instead of grabbed
(`input.Passer.Share`): on Windows the hook lets those keys through; on
Linux, where a device is grabbed whole or not at all, HIDI types them again
on a keyboard of its own, as it does to hide the toggle key. Which keys are open
follows the selected layout.

A keyboard that is a mouse as well, in one evdev node, is the other thing a
grab would take whole. Its pointer goes on through a second virtual device,
a mouse (`evdev.carrying`), packet by packet as the node reported it, wheels
included. That happens in every grab of such a device, not on request, so
that no way of holding it can leave the user without a pointer; only what
turns knobs asks to have the pointer for itself (`input.Combined`). Where
the virtual mouse cannot be made, the grab fails instead.

Game controllers on Windows are read in two ways, because no single
interface serves all of them well:

- Xbox controllers, and the many that imitate one, through XInput
  (`input/xinput`). Windows also presents them as HID devices, for older
  programs, but deliberately incomplete there: both triggers share one
  axis. XInput has no notifications, so HIDI asks it for the state of each
  connected controller every few milliseconds, and once a second whether
  another appeared. It knows four controllers at most.
- Every other controller, old ones included, from its HID device
  (`input/rawinput`): the controllers are found in the list Raw Input
  keeps, looked through once a second, and each is then opened and read
  by a goroutine of its own, which gets the HID reports exactly as the
  controller sends them; `hid.dll` takes the buttons and axes out of a
  report. They are not asked for through Raw Input itself: Windows takes
  input it delivers that way for somebody using the machine, so a stick
  that reports all the time, as one with a little play does, kept the
  screen from turning off for as long as HIDI ran. Values are told apart by the index Windows gives each, not by
  their usage, since a stick with four hats has four values of one usage.
  The same way also reads Xbox controllers, with the shared trigger
  axis split in two, should XInput be missing.

The newer interfaces of Windows for controllers were not chosen: they
deliver input only to the program whose window is in front, and an
instrument must keep playing while the DAW is.

A controller names its controls in the terms of the HID standard, or XInput
names them. Both are translated to the codes the Linux kernel gives the same
controller, so that one profile fits both systems: by the kernel's generic
rules for most, and by a table for Xbox and PlayStation controllers, which
have drivers of their own on Linux.

The toggle, a key or several pressed together, named by the profile or by
the settings, is watched inside HIDI's own input path, so that a user with a
single keyboard can always get it back. A keyboard that has no toggle is not
grabbed.

A grab takes effect only once no key of the device is down. A program that
saw a key go down and then loses the device never sees it come up and treats
it as held, which would otherwise happen to the Enter key that starts HIDI.
On Windows the hook reaches the same end differently: it lets the release of
a key through if other programs saw its press, and swallows a key to its
release if they did not.

On Windows a hidden window on a thread of its own receives the raw input and
runs the hook. That thread never waits for the rest of HIDI, because Windows
removes a hook whose thread is slow to answer; events leave it through a
queue that grows as needed.

### Virtual knobs

A virtual knob is an axis whose position the engine keeps (`engine/knob.go`).
Keys step, turn or set it, or grip it for the pointer, and what it sends goes
the way of an axis's value. Knobs belong to the profile, not to a layout.

Movement in time, a held turning key or a glide, needs a clock, and the
engine has none: the time comes with the events and with `Engine.Tick`,
which the session calls while `Engine.Moving` says so. A glide is a property
of what is sent, so it serves knobs, keys and axes alike.

The pointer is not an instrument. The manager's `pointerHub` knows which
instruments have a knob gripped; while one has, mice and touchpads are read
as they move and held (`input.Follower`), and their movement, or the place
of a finger, goes to those instruments, each of which turns its knobs on its
own goroutine. On Windows all mice and touchpads are one such device.

The names of knobs and their order are for the window. Bindings refer to a
knob by the key of its table, so neither renaming nor moving one touches a
binding.

### Away from the session

`away` reports that the screen is locked, another user has it, or the system
goes to sleep, from logind on Linux and from the session, power and desktop
notifications on Windows. The manager then behaves as if turned off
(`Manager.SetAway`) while `Active` stays what the user chose. Input may have
gone past HIDI meanwhile, so every device is then asked to set right what it
reported as held (`input.Resyncer`).

### Configuration

Configuration files are TOML and carry a schema version, 1 so far. A file of
another version is not read. Settings and values added since 2.0 are
optional, so files of older versions stay valid; an older HIDI refuses a
file that uses one it does not know. A format that changes what a released
file means will raise the version and read the files of this one. HIDI 1.x
configuration files are not supported.

Everything the user can change is in one directory named HIDI in the
system's place for configuration, which `settings` knows: HIDI's own
settings in `settings.toml`, and the profiles as files in `profiles`. The two
are kept apart on purpose: a profile says how one kind of device plays, the
settings say how HIDI behaves.

What HIDI notes for itself is kept apart from both, in a state directory
(`%LocalAppData%\HIDI`, `$XDG_STATE_HOME/HIDI`): the record of the files
it wrote, by which it knows a directory for its own, which devices are
turned off, what is done with their lights, which raw MIDI port each has,
and how the window was left. On Windows the settings follow the user
between machines and this does not. Nothing else is kept about the devices
HIDI has met.

HIDI carries its default settings and profiles inside the binary. The
profiles are written into `profiles/factory` and kept there exactly as the
binary has them, on every start: missing ones written, differing ones
replaced, ones HIDI no longer has removed. That directory is HIDI's, and
its files are marked read-only. The user's profiles are in `profiles/user`,
which HIDI creates and never writes to by itself; a profile there comes
before a factory profile that fits a device equally well, and can say
`enabled = false` to be left out. Keeping the two apart is what lets a new
HIDI improve its profiles without asking whether a file was changed, and
lets the window show which is which. The copies inside HIDI are used
directly only without a directory.

A directory without HIDI's record of what it wrote, and with anything in it
that HIDI 2 does not keep there, is never written to: a usual one is moved
aside, one named with `--config` is left alone (see "Where HIDI writes").

The profile directory is polled once
a second and loaded again when it changes; polling keeps this code free of
platform-specific file watching. A changed profile reaches a running
instrument through `Manager.SetProfiles`, which replaces the engine and keeps
the MIDI endpoint. Where it is the same profile, changed, the new engine
takes over the player's state and what was sent (`Engine.Handover`). A device that no profile selects stays open but is read
only twice a second, so that a profile added later can still claim it without
HIDI following every movement of a mouse.

### Logging

Every component logs through `log/slog` to one `logging.Log`, which writes
lines to the terminal and keeps the newest in memory, so that an interface
can show the log without reading a file. The output and the memory have
separate levels: an interface can keep debug lines while the terminal stays
quiet.

A line is `date time LEVEL [component] message key='value' ...`, coloured
when the output is a terminal. `--no-color`, `NO_COLOR` and `FORCE_COLOR`
override that; plain output is always available.
The names devices report end up in the log, so everything that is not
printable text is escaped: a device cannot forge a log line or send escape
sequences to the terminal.

### When HIDI dies

Little needs cleaning up. A grabbed keyboard returns to the system when the
process that grabbed it ends, on Linux with its file handle and on Windows
with its hook. The MIDI devices belong to the process as well and are removed
with it.

What would remain are the notes that sounded: a synthesizer is not told that
the program that played them is gone. HIDI therefore stops cleanly whenever it
is given the time: on an interrupt, when its terminal is closed (unless `nohup`
says otherwise), when the program its output goes to ends, and on Windows when
the user signs out, which a hidden window of `away` is told of. Where it is
given none, killed or after a crash, another process ends the notes on Linux,
the guard (`alsaseq.StartGuard`, in the process list `midi-guard`). It is the
same program, started along with HIDI, and holds a second handle on the
sequencer connection of every MIDI device, so that the devices outlive HIDI
until it has sent the note-offs through them. Which notes, pedals and pitch
bends are on is noted in memory both share, without a call into the system. On
Windows a MIDI device cannot outlive the process it belongs to, so there is no
guard.

A MIDI device stays for 150 ms after what it sent last, whether HIDI or the
guard closes it. PipeWire and `a2jmidid`, which brings the sequencer to JACK,
forget a device the moment it goes and read what it sent only once per period
of theirs, so the end of the notes would be lost. On Windows HIDI leaves a
device alone before it removes it for a reason of its own (`winmidi.Settle`).

What a crash leaves is its reason. The Go runtime prints it to the terminal,
and `crashlog` has it written to a file in HIDI's state directory too; the
next `hidi run` says that the last one did not end properly and names the
file. A crash cannot be turned into a friendlier message while it happens: a
failure in a goroutine other than the command's own, or inside a call into
the operating system, ends the process without running any more of its code.

Calls that leave the process are limited in time instead. A MIDI service that
does not answer is reported and the endpoint abandoned, so that HIDI itself
stays usable and can be stopped.

A HIDI that hangs is worse than one that died: it would keep the keyboards,
with no key on them to turn it off. `watchFrozen` therefore asks the manager
and every instrument that holds its device for a sign of life every two
seconds (`Manager.Answer`). When none came six times in a row, it ends HIDI as
a crash does, with the stacks of all goroutines in the report. Checks are
counted rather than time, so that a system that slept or a stopped process is
not taken for a frozen one. An instrument without a MIDI device is not asked:
it may be waiting for the MIDI service of the system, and never holds its
device meanwhile.

### Priority

A key is worth little work, and what makes it late is waiting for a processor
while other programs keep them busy. `priority` raises HIDI above ordinary
programs where the system lets it: on Windows by the priority class, on Linux
to a low real-time priority or else a nice level, if the user may have one.
Measured by `TestLatency` in an emulated machine with every processor busy, 99
of 100 keys took up to 3 to 4 ms at real-time priority, about 9 ms at the nice
level, and 18 to 33 ms without either. The window and whatever else HIDI
starts stays ordinary.

### Processes

`hidi` without a command is the application: one process runs the
instruments and shows the icon in the tray, and starts the window as a
second process when it is asked for. `hidi --headless`, or `hidi run`, is
the same process without icon and window. The terminal views (`hidi
status`, `hidi monitor`) and the window connect to it over a local control
socket, so closing a window never stops the instruments.

The window is a process of its own for two reasons: whatever a graphics
driver does stays away from the instruments, and a closed window gives all
its memory back. Started while HIDI runs, `hidi` finds the socket answered
and is the window of the HIDI that runs. Where the desktop shows no
icons, the window is opened in place of the icon, and closing it ends HIDI
unless the icon has appeared meanwhile.

There is one window at a time, whoever opens it: the icon, `hidi` started
again or `hidi gui`. Its process holds a lock for as long as it lives, on the
second byte of the lock file beside the control socket, and listens on a
socket next to it, `control-window.sock`. A process that finds the lock held
does not open a window: it asks the open one to come to the front, over that
socket, and ends. The system lets go of the lock with the process, so a crash
leaves nothing in the way, and it does not matter whether HIDI runs. If the
window is just closing, the other opens its own once that is done; if it does
not answer for ten seconds, the other gives up and says so. `ClaimWindow` in
the `ipc` package is all of this. With `--wait`, as HIDI starts its window,
the command goes on until the window that is open has closed, whoever opened
it, since without an icon that ends HIDI.

Bringing a window to the front is up to the desktop. On Windows the process
the user has just started may do it and passes that right on to the window's.
On X11 the window sends the request a task bar would, and moves to the
workspace the user is on. A window on Wayland can neither do that nor see
that it is minimized: if it does not get the keyboard within a moment, it is
hidden and shown again, which the compositor treats as a window that opens.
On Windows a release is built as a program without a console
(`-H windowsgui`), so that a double click opens no console window. Such a
program starts with nowhere to write; `findConsole` joins the console of
the command line that started it, if there is one, and gives the standard
streams that lead nowhere to that console, leaving redirected ones alone.
`--console` opens a console of HIDI's own. The price is that a command
line does not wait for such a program. A build without the linker flag is a
console program as before, and leaves the console Windows gave it when
started by a double click.

The socket is a Unix domain socket, which Windows has as well, in a directory
only the user can enter: `$XDG_RUNTIME_DIR/HIDI/control.sock` on Linux, and
`%LocalAppData%\HIDI\control.sock` on Windows, beside HIDI's state. The
protocol is one JSON object per line and is described in the `ipc` package. A
client asks for the state once, switches HIDI on or off, or watches: it then
receives a snapshot after every change, at most twenty a second unless it
asks for another pace, and the log lines as they are written. The window
asks for one as often as its monitor shows a picture, or its frame limit
allows, and no more than every two milliseconds, so that an axis moves as
smoothly as the monitor can show.

The icon is the same code in two places. In the application it follows the
HIDI of its own process, offers the window and ends HIDI. `hidi tray` is a
client like the others: an icon for a HIDI that runs headless, which can
say "not running" and whose removal leaves HIDI running. On Linux it speaks the StatusNotifierItem protocol and
offers its menu as a `com.canonical.dbusmenu` object, both over D-Bus, with
the pure Go library `godbus`. It registers again with every notification
area that appears and asks whether anything shows the icons, so that a
panel that starts after HIDI, or starts again, shows the icon too. On Windows it uses `Shell_NotifyIcon`. The
icon is drawn by the program in every size asked for, so there are no image
files to install.

`hidi gui` is the window, also a client. It is drawn with raylib through
the binding `raylib-go`, which loads raylib as a shared library it carries
with it, without cgo. That works on 64-bit Linux and Windows; elsewhere, in
a build with cgo turned on, which would compile raylib from C instead, and
in a build with the tag `headless`, `hidi gui` says that there is no window. The rest of HIDI is the same in
every build.

The window follows the decisions on the roadmap:

- It is drawn in step with the monitor it is on, at whatever rate that
  refreshes, and only when something it shows has changed: the state or
  log of HIDI, or the pointer. A lower limit can be set, and another for
  a window that is not in front.
- The settings are a sheet over the instruments, which stay in view and
  take no input while it is open.
- Nothing in it asks the system to stay awake.
- Text is set in DejaVu Sans, embedded in the program. Everything that
  changes while one looks at it, the numbers of an instrument and the log,
  is set in DejaVu Sans Mono with a fixed number of places, so that
  nothing moves sideways.
- The log is the bar at the bottom: its last line, coloured as in the
  terminal but faint, and the whole log when the bar is pulled up, with a
  choice of the least severe level to show.

To show what is played, the state HIDI reports for an instrument names the
notes that are on. To show what the device itself does, it also lists the
buttons and axes of the device and where each stands; `instrument` keeps
that list. A game controller says what it has when it is opened
(`input.Describer`): the kernel's lists on Linux, the HID capabilities and
the fixed set of XInput on Windows. The list is seeded with that, so the
window shows and numbers every control from the start, and it says which
axes are those of a hat. An axis that was only listed has no position yet,
and is not among those sent again when an instrument starts playing.

The same list is what a profile's `[generate]` rule works on. The engine
knows nothing of rules: `config.Profile.For` takes the controls of a device
and returns an engine profile in which every layout has, beside the
bindings the file names, one for each control that neither the layout nor
the toggle of `[global]` names. The manager builds a device's engine from that. Since the
rule sees nothing but the device's own list, in the order of its codes, the
same device gets the same instrument on every start, and the window can
work out for itself what the running HIDI plays.

What turns HIDI off and on is a command of the profile, `hidi_global_toggle`,
and what turns one device off and on another, `hidi_device_toggle`: the two
commands the engine does nothing for, since the engine does not run while
the instrument is off, which is when the keys matter most. The parser lifts
the keys of both bindings out of the profile (`config.Profile.Toggle` and
`DeviceToggle`), and the manager makes them the rules for each device that
plays with the profile, the first unless the settings name one toggle for
all. The loop of the device watches the keys in both states, combinations
before taps. A device plays while HIDI is on and it is not off by itself
(`Manager.wants`); which devices are off the manager keeps by `DeviceKey`,
and hands over to be written to `devices.json` whenever that changes. A
keyboard for which both rules come out empty is not grabbed.

The settings in use are the running HIDI's (`liveSettings` in `cmd/hidi`),
not the file's and not the window's. They start as the file's. The window
hands over what its sheet shows, change by change, and asks for them when
it opens; a file changed by hand is taken over in what it changed, compared
with how it was last read. Saving in the window writes the file and nothing
more, so that a write is never a reason for anything to be applied.

What moves in the window moves by time, not by frames. The curves are
placed by how old the newest step was when HIDI reported it plus the time
since that report arrived, so a frame that comes late draws them where
they are by then. A frame limit that is the monitor's rate divided by a
whole number is paced at the middle between two of the monitor's pictures,
so that the wait for the monitor lands every frame on the same picture and
they come at even distances (`FrameRate`).

A profile is changed from the window in its text. `config.Set` and
`config.Remove` find the line of one key in one section and change that
line; everything else in the file stays byte for byte, the notes a person
wrote there among it. A table of the profile itself that the file does not
have, such as `[global]` in the factory profile for game controllers,
`config.Set` writes before the first table, so that a toggle can be given
to any profile. They know the shapes a profile has, not all of TOML:
text written in a way they do not follow is left alone and the window says
so. The result is parsed as a profile before it is written, so the window
cannot write a file HIDI would refuse. The running HIDI learns of the
change like of any other, by watching the directory.

Whether a page has something to save is asked of the profiles, not of the
text: `config.Same` compares what is shown with what the file says as
parsed profiles, setting aside the order of lines. A change that is taken
back by hand leaves nothing to save.

The page names what it changes by a `Spot`: a control, or one half of an
axis. One function writes a role out as the right side of a binding, and
every change goes through it.

The − and + on a card, for octave, transpose, channel, velocity and layout,
are commands of a profile sent to the running HIDI (`device_command`):
`Manager.Command` queues them and the instrument carries them out as if a
key had run them. A command names the instrument's MIDI device, as two
devices of one model can share the name HIDI remembers them by. The snapshot names all layouts of the profile, so that the
frame of the layout has room for the longest and its buttons never move.

What the page shows of the device at work comes from an engine of its own
(`gui.Shadow`): the same `engine.Engine`, made of the profile as it is
shown and the one layout that is shown, fed with the buttons and axes of
the snapshot. The page asks it what is held, what each control sends and
where each axis rests. There is no second reckoning of dead zones, trigger
points or hysteresis for the eye, and what is shown is right while HIDI is
off as well.

The window's own widgets are a small kit over raylib (`kit` in `ui/gui`):
buttons, switches, fields and steppers that take the pointer and the scale
of the interface from one place, a layout helper that wraps rows, an
overlay for a question that has to be answered before anything else is
touched, and a hint that appears beside a widget the pointer rests on. The
sign of OpenRGB on a keyboard's card has one, what is done with the
lights now and what a click makes of it, and so have the answer of the
check for a newer HIDI in the status bar and the warning on Windows about
keyboards held as one.

The socket also makes HIDI a single instance. A second HIDI finds the first
one answering and stops before it opens any device, or opens the first
one's window.

## Where HIDI writes

HIDI writes in its own directories and nowhere else, as released:

| What | Windows | Linux |
|---|---|---|
| Settings and profiles | `%AppData%\HIDI` | `~/.config/HIDI` |
| HIDI's own notes (`written.json`, `window.json`, `devices.json`, `rawmidi.json`), crash reports, the control socket | `%LocalAppData%\HIDI` | `~/.local/state/HIDI`; the socket in `$XDG_RUNTIME_DIR/HIDI` |

A directory named with `--config` keeps its notes in `.state` inside it.
The two usual directories are claimed when HIDI starts, the one of the
notes before the crash report is opened in it: a directory that holds
anything HIDI 2 does not put there is renamed to `HIDI-old`, or
`HIDI-old_1` and on, and HIDI begins anew (`settings.ClaimState`,
`settings.Prepare`). That way nothing of another program by the same name
is written into or lost, which on Windows, where `hidi` and `HIDI` are one
name, could otherwise happen.

Two libraries HIDI draws its window with carry files inside the program
and write them out when it starts, as they come: raylib-go writes
`raylib.dll` into a new directory under `%TEMP%` (on Linux
`libraylib.so` under `$TMPDIR`, removed again at once), and the ffi
library, through which Go calls raylib, writes `libffi-8.dll` into
`%LocalAppData%\github.com\jupiterrider\ffi`. On Windows a HIDI that
never closes a window, which the main process never does, leaves the
directory under `%TEMP%` behind. The Windows release is built with the
tags `extlib` and `ffi_no_embed` and carries both files beside
`HIDI.exe` instead, where Windows looks first; it writes neither. A
`go build` without the tags writes them as described. On Linux, raylib
is not a library a system has: the 64-bit release with the window is
built with `extlib` and carries `libraylib.so.6.2.0` beside `HIDI`, and
the program is linked with `$ORIGIN` in its search path (`-r '$ORIGIN'`),
so that the dynamic loader finds the library in the folder the program is
in, also when it is started through a link; libffi comes from the system
(`libffi.so.8`). The Linux programs of the release for machines without a
desktop are built with the tag `headless`, which leaves the window and
both libraries out: they write nothing outside HIDI's directories and
load no library of the system.

