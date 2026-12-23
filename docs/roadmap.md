# HIDI roadmap

What HIDI 2.0 is made of, what it does not do yet, and what comes after
it. Update this file in the commit that completes or changes an item. How
2.0 came to be, round by round, is in the history of `dev` and its pull
requests.

## How the work is organised

- `main` holds the released code. `dev` is the integration branch.
- The last work before 2.0 is on `v2/pre-release`. It goes into `dev` by
  one pull request, and `dev` into `main` by a second, squashed, so that
  `main` gets HIDI 2 as one commit on top of 1.x, without the screenshots
  and files that came and went on the way. After the release `dev` is
  reset to `main`.
- A commit is written as a pull request would be: one area that can be
  tried in one go, or one topic of fixes. Its message says what it
  contains, why, what was tried, and what could not be tried. Before
  anything is pushed, the checks that CI runs pass.
- Pictures of an interface that changed go to the maintainer with the
  change.
- Nothing is written on GitHub beyond the pull requests themselves, and to
  nobody but the maintainer.

## Decisions

| Topic | Decision |
|---|---|
| Language | Go, with no cgo anywhere: the window calls raylib through purego and libffi. |
| Platforms | Linux and Windows 11 (25H2 or later). macOS is out of scope for 2.0. |
| Devices | Every input device is one independent instrument with its own MIDI device, which appears and disappears with the hardware. Merging several devices into one instrument is out of scope. |
| MIDI | MIDI 1.0 messages. Values are kept at full resolution internally so that MIDI 2.0 output can be added later. HIDI has its own MIDI code and no MIDI library. |
| Linux output | ALSA sequencer, through the kernel interface. A virtual device is the default; sending to an existing port stays possible for single-board computers. |
| Windows output | Windows MIDI Services through the `Windows.Devices.Midi2` API, with no fallback. Windows' own copy of the API is used where Windows has one; until it does, Microsoft's preview copy sits beside `HIDI.exe`. |
| Windows input | While HIDI is on, all keyboard input is suppressed, and devices are told apart through Raw Input. Suppressing one keyboard and not another would need a driver and is left for later. |
| Grabbing | Recognised devices do not reach the rest of the system while HIDI is on. Game controllers are the exception unless the user asks otherwise. |
| Configuration | TOML, with a schema version: 1 in the first release, and migrations only from there on, none for the builds before it. HIDI 1.x files are not read. |
| Where things are kept | One directory named HIDI in the system's place for configuration (`~/.config/HIDI`, `%AppData%\HIDI`) for `settings.toml` and the profiles, and one for HIDI's own notes (`~/.local/state/HIDI`, `%LocalAppData%\HIDI`). HIDI writes nowhere else. A usual `HIDI` directory with anything in it that HIDI 2 does not make is moved aside to `HIDI-old` (`-old_1` and on), never written into or removed. |
| Writing files | A file HIDI changes is changed in the text, one key at a time, never written anew from what HIDI understood of it. The new text goes to a file beside the old one, is brought to the disk, and takes its place in one step. |
| Configuring | The window is the first-class way to configure everything; nobody should have to edit a file. Files can still be edited by hand, and every mistake in one is reported clearly. |
| Interfaces | A terminal interface for headless use, a tray icon, and a window built with raylib. They are clients of the running HIDI. |
| Window | Draws at the monitor's refresh rate, only when something it shows has changed, with optional lower limits. It never keeps the system or the display awake. |
| Fonts | DejaVu Sans, and DejaVu Sans Mono for the log and for every text that changes while it is watched, padded to a fixed width so that nothing around it moves. |
| Releases | Immutable releases, reproducible builds, build provenance attestations. The programs are not signed. A tag with a suffix, such as `v2.0.0-beta.1`, is published as a pre-release. |
| Linux programs | With the window for 64-bit desktops, carrying `libraylib.so.6.2.0` beside `HIDI`; `-headless` without it for machines without a desktop, which need no library of the system. No 32-bit programs. |
| Logging | Structured, coloured log lines: time, level, component, message, and `key='value'` fields. HIDI logs little, since the interfaces show its state. |
| OpenRGB | Supported through a server the user runs. HIDI does not bundle one. |

## What HIDI 2.0 has

### Instruments

- Every keyboard and game controller is an instrument with a MIDI device
  of its own, named after the device, from the moment it is plugged in.
- Linux: input through evdev, with hot-plugging, the nodes of one device
  merged, and grabbing. Windows: Raw Input for keyboards and most game
  controllers, XInput for Xbox controllers, and a low-level hook that keeps
  keyboards from typing while HIDI is on. HIDI's own reader for the Steam
  Controller of 2026 on Windows.
- HIDI as a whole turns off and on by a tap of Caps Lock (a profile's
  `hidi_global_toggle`, or one toggle for every device from the settings),
  and every device by itself, by the switch on its card or a key bound to
  `hidi_device_toggle`. Devices that are off are remembered by port, or by
  model where the settings say so.
- Learning mode, from a key, the window or the icon: axes stand still
  until moved by a share of their way, up to 75 %.

### Profiles

- TOML, schema 1. A keyboard profile with Piano, Chromatic and Control
  layouts, and one for game controllers that names the stick for the pitch
  bend and gives everything else a part by its number (`[generate]`).
- Notes, controllers, the pitch bend, program changes, commands, keys left
  to the system, and silence; combinations of keys and of buttons; several
  controls on one note, each press ending and starting it again; layouts
  with commands of their own; axes bound whole or by halves, centred or not, reversed, with
  dead zones and trigger points; velocity from how fast a control is
  pressed; chord memory; what happens to a controller on a change of
  channel or layout.
- Profiles of the user in `profiles/user`, before the factory ones; a
  profile for one product; followed while HIDI runs. Examples for single
  products in `docs/examples/profiles`.

### Output

- Linux: virtual ALSA sequencer devices, and sending to existing ports
  (`--connect`), which reconnects when a port comes back. For programs
  that read raw MIDI devices only, such as Bitwig Studio, each instrument
  can have a Virtual Raw MIDI port of its own (`raw_midi`, snd-virmidi).
- Windows: Windows MIDI Services, through the API Windows has, or else the
  preview copy beside `HIDI.exe`; HIDI refuses Windows older than 25H2. A
  long burst of messages is sent in parts. A restarted MIDI service is
  noticed and the devices are made anew.

### Lights

- OpenRGB: what each key plays, the state of the command keys, the notes
  that sound, and on Linux notes another program sends to the instrument.
  Per keyboard: enabled, disabled, or simulated in the window only. All
  colours can be changed.

### The window and the icon

- The instruments as cards: state, a curve of what came in and went out,
  and on request the device's input (a drawn keyboard, or every button and
  axis) and what goes out (notes, controllers, the pitch bend).
- The settings as a sheet, in use as they are changed and written when
  saved: among them frame limits of one's own, from 0 to 1000, and the
  step of the velocity. Profiles of the user that stand in for a factory
  profile are listed first.
- The profile page: a keyboard drawn and coloured by what its keys do,
  other keys and key combinations in rows of their own, with a builder for
  combinations; a game controller's buttons, their combinations, axes and
  hats; drag to swap,
  Ctrl to copy, undo and redo; generated parts drawn hollow, "Back to the
  rule" and "Reset"; detecting which axes rest in the middle, within a
  distance that can be set, and reversing levers that rest at their upper
  end; the toggles on any profile, also one without `[global]`; "Customise
  for specific device". The page runs the profile through the engine, fed
  by the device, so what lights up is what plays.
- The log in a bar at the bottom, with a level filter. A check for newer
  releases, when turned on. A warning on Windows while two or more
  keyboards are held as one.
- The icon in the tray, on Linux (StatusNotifierItem), also on a panel
  that starts after HIDI, and on Windows.

### The terminal

- `hidi --headless`, with the state of HIDI and its instruments kept in
  the last lines and the log above; `hidi status`, `monitor`, `on`, `off`,
  `toggle`, `devices`, `ports`, `config`, `profiles`, `doctor`, `gui`,
  `tray`.

### Release

- `scripts/release.sh` builds every archive reproducibly; the workflow
  builds twice, compares, attests and makes a draft release. Archives for
  Linux (amd64 and arm64, with and without the window) and
  Windows (amd64, arm64). A udev rule, so HIDI needs no root, and a desktop
  entry.

## Since 2.0

### Knobs (gethiox/HIDI#59)

Emulated analog controls for keyboards; the plan and its status are in
`docs/plans/analog-controls.md`.

- Knobs have a name of the user's beside their own, and an order that is
  that of the file. Knobs, and everything else that plays on a channel, can
  have a fixed one.
- Knobs in profiles (`[vknobs]`): a controller or the pitch bend HIDI
  keeps, or an XY knob of two; a start or the middle to rest at, a release
  that stays or returns, a glide, and endless knobs that send their turns
  (offset, two's complement or signed bit).
- Keys step a knob, turn it while held, set it, or grip it for the
  pointer, while held or toggled: the mouse turns it, and a touchpad
  places an XY knob with `pointer_input = "absolute"` where the finger is (Linux: evdev; Windows: Raw Input while gripped,
  for mice and precision touchpads, the pointer confined to its pixel). The pointer
  stays still unless the settings say otherwise.
- Controller keys latch and send a value of their own; controller and
  pitch bend keys glide.
- The settings: step size, turn time, the pointer's travel, holding the
  pointer, the right mouse button giving the pointer back.
- The window: knob controllers marked on the card; the profile page makes
  knobs, binds controls to them and lists them with their controls. The
  lights show knobs and latches; the tray icon shows a moving knob in its
  middle key.

Decided against for now: the wheel and two-finger scrolling as knob
input, LFOs, and knobs in the factory profiles. 14-bit controllers could
come later as an option of a knob.

## Known limits of 2.0

Windows:

- Keyboards cannot be told apart while they are kept from typing: keys go
  to the keyboard that typed last before HIDI was turned on, and turning
  one keyboard off does not give it back alone. The window warns.
- Game controllers cannot be taken from other programs.
- No sending to existing MIDI ports, and no MIDI input for the lights.
- Windows MIDI Services can hang after a program's devices are removed
  (microsoft/MIDI#1047). Microsoft's fix comes with a Windows update;
  until then, ending `midisrv.exe` clears it.
- The window stands still while it is moved or resized. A change to
  raylib's Win32 backend that fixes this is on the maintainer's forks
  (`win32-modal-loop-frames`), not in 2.0.
- The Steam Controller of 2015 and the Steam Deck's controls are read only
  through Steam.

Everywhere:

- 64-bit only. The window needs 64-bit Linux or Windows with OpenGL 3.3;
  on 32-bit ARM it could not be had (the ffi library HIDI calls raylib
  through has no 32-bit ARM support, raylib-go ships no library for it,
  and most GPUs of the 32-bit Raspberry Pi OS lack OpenGL 3.3), so the
  release has no 32-bit programs at all.
- Changed in the file only: program changes, the options of a note,
  renaming a layout or a profile, and a profile from nothing; a channel
  offset, a key's own release and glide for a knob, and a key's latch, value
  and glide for a controller. A combination cannot be left to the system.
- A profile tried and not saved stays in use if the window ends without a
  word, until its file changes or HIDI starts again.
- Two keyboards with lights are written one after the other.
- No start at login. The window does not remember its size and place. The
  check for updates is the window's.

## Before the release

- The maintainer's tests on Windows and Linux of the last changes: the
  per-device switch and its key, remembering by model, OpenRGB per
  keyboard, combinations of keys and of game controller buttons on the
  profile page, detecting the rest of axes with reversing, frame limits of
  one's own, the icon on a Linux panel that starts late, the libraries
  beside the program on Linux, and the archives the workflow builds.
- The tag, which is also the first run of the release workflow; the text
  of the release, edited from the draft.
- The pull request from `v2/pre-release` into `dev`, then `dev` into
  `main`, squashed; `dev` reset to `main` afterwards.

Once Windows has the MIDI API itself on the releases HIDI supports, a
later release leaves the DLL out of the Windows archives. HIDI uses
Windows' copy wherever there is one already, so there is no hurry.

## After 2.0

- The raylib change for moving and resizing on Windows, once it is in
  raylib, with raylib-go 0.63.
- Start at login; the window remembering its size and place.
- The rest of the profile page: program changes, note options, renaming,
  new profiles.
- Sending to existing ports and MIDI input on Windows.
- Ports chosen per instrument instead of `--connect` for all.
- Colours of the lights per profile; an axis on a keyboard's light strip.
- Telling keyboards apart on Windows while they are kept from typing,
  which needs a driver, or retyping the keys of keyboards that do not play
  with `SendInput`.
- The Steam Controller of 2015 and the Steam Deck on Windows.
- Bluetooth and network MIDI, analog keyboards through their vendors'
  SDKs, MIDI 2.0 messages, macOS, an arpeggiator and a sequencer.

### Another toolkit for the window

raylib draws the window well enough for 2.0, at the cost of placing every
rectangle by hand, a text field of HIDI's own, and on Windows a window
that stands still while moved. Two candidates if that starts to hurt:

- [gogpu/ui](https://github.com/gogpu/ui): pure Go, no cgo, drawn
  through WebGPU, with layout and widgets of its own. The likelier way: the
  window stays Go and keeps running the engine for the profile page. Very
  young (0.1.x at the end of 2026); worth a trial of one card first, for
  the size of the program, what it needs of the system, and how it runs
  on Windows.
- [GPUI](https://github.com/zed-industries/zed/tree/main/crates/gpui),
  Zed's Rust toolkit: proper text, layout and widgets
  ([gpui-component](https://github.com/longbridge/gpui-component)). It has
  no Go bindings and no C interface, and its API does not lend itself to
  one, so it only makes sense if HIDI moves away from Go altogether.

## Not yet checked on real hardware

- The MIDI devices through PipeWire and JACK.
- `--connect` with a real USB MIDI interface, unplugged and plugged back.
- The icon in GNOME (with the AppIndicator extension) and KDE.
- A DualShock 4 or DualSense on Windows, also over Bluetooth, and the
  Steam Controller of 2026 there, whose reader was written from the Linux
  driver.
- HIDI beside the real input-remapper.
- A keyboard and a mouse in one on Linux (Logitech K400, mice of Lightspeed
  receivers), whose pointer HIDI passes on; tested with a virtual one.
- Knobs: the pointer on Windows (the hook, holding the pointer still) and
  a precision touchpad there, whose reports Raw Input should deliver in
  the background; on Linux, a real mouse and touchpad grabbed while a
  knob is gripped; and whether the step, turning and travel speeds
  HIDI comes with feel right.
