# HIDI roadmap

What HIDI is made of, what it does not do yet, and what may come. Update
this file in the commit that completes or changes an item. How things came
to be is in the pull requests and, for 2.1, in `docs/plans`.

## How the work is organised

- `main` holds the released code. A round of work is on a branch of its own
  and goes into `main` by one pull request, squashed. (`dev`, where 2.0 was
  put together, is no longer used.)
- A commit is written as a pull request would be: one area that can be
  tried in one go, or one topic of fixes. Its message says what it
  contains, why, what was tried, and what could not be tried. Before
  anything is pushed, `scripts/check.sh --quick` passes, which is what CI
  runs, and before a pull request `scripts/check.sh`.
- General upkeep that belongs to no feature, of the scripts and of the
  window, is on a maintenance branch.
- Pictures of an interface that changed go to the maintainer with the
  change.
- Nothing is written on GitHub beyond the pull requests themselves, and to
  nobody but the maintainer.

## Decisions

| Topic | Decision |
|---|---|
| Language | Go, with no cgo anywhere: the window calls raylib through purego and libffi. |
| Platforms | Linux and Windows 11 (25H2 or later). macOS is out of scope for now. |
| Devices | Every input device is one independent instrument with its own MIDI device, which appears and disappears with the hardware. Merging several devices into one instrument is out of scope. |
| MIDI | MIDI 1.0 messages, and MIDI 2.0 ones as an option. Values are kept at full resolution internally. HIDI has its own MIDI code and no MIDI library. |
| Linux output | ALSA sequencer, through the kernel interface. A virtual device is the default; sending to an existing port stays possible for single-board computers, and a Virtual Raw MIDI port for programs that read raw MIDI devices only. |
| Network output | RTP-MIDI (AppleMIDI), in one session for all instruments, beside the MIDI devices or instead of them. Sending only. On Windows no driver of its own: receiving there is up to Windows MIDI Services. |
| Bluetooth output | On Linux HIDI is the Bluetooth MIDI device itself, through BlueZ, for single-board computers first of all. Sending only, to one paired device at a time. |
| Serial output | On Linux, to a serial port: MIDI 1.0 for synthesizers and for microcontrollers that pass it on by USB, or MIDI 2.0 for microcontrollers only, in frames of HIDI's own. Sending only, one port for all instruments. The firmware for the Raspberry Pi Pico is a small one to build oneself; releases do not contain it. |
| Windows output | Windows MIDI Services through the `Windows.Devices.Midi2` API, with no fallback. Windows' own copy of the API is used where Windows has one; until it does, Microsoft's preview copy sits beside `HIDI.exe`. |
| Windows input | While HIDI is on, all keyboard input is suppressed, and devices are told apart through Raw Input. Suppressing one keyboard and not another would need a driver and is left for later. |
| Grabbing | Recognised devices do not reach the rest of the system while HIDI is on. Game controllers are the exception unless the user asks otherwise. The pointer of a keyboard and a mouse in one device is passed on. |
| Configuration | TOML, with a schema version, 1 so far. Compatibility is with released versions only; nothing is kept for builds between them. HIDI 1.x files are not read. |
| Where things are kept | One directory named HIDI in the system's place for configuration (`~/.config/HIDI`, `%AppData%\HIDI`) for `settings.toml` and the profiles, and one for HIDI's own notes (`~/.local/state/HIDI`, `%LocalAppData%\HIDI`). HIDI writes nowhere else. A usual `HIDI` directory with anything in it that HIDI 2 does not make is moved aside to `HIDI-old` (`-old_1` and on), never written into or removed. |
| Writing files | A file HIDI changes is changed in the text, one key at a time, never written anew from what HIDI understood of it. The new text goes to a file beside the old one, is brought to the disk, and takes its place in one step. |
| Configuring | The window is the first-class way to configure everything; nobody should have to edit a file. Files can still be edited by hand, and every mistake in one is reported clearly. |
| Interfaces | A terminal interface for headless use, a tray icon, and a window built with raylib. They are clients of the running HIDI. |
| Window | Draws at the monitor's refresh rate, only when something it shows has changed, with optional lower limits. It never keeps the system or the display awake. |
| Fonts | DejaVu Sans, and DejaVu Sans Mono for the log and for every text that changes while it is watched, padded to a fixed width so that nothing around it moves. |
| Releases | Immutable releases, reproducible builds, build provenance attestations. The programs are not signed yet (gethiox/HIDI#57). A tag with a suffix, such as `v2.0.0-beta.1`, is published as a pre-release. |
| Linux programs | With the window for 64-bit desktops, carrying `libraylib.so.6.2.0` beside `HIDI`; `-headless` without it for machines without a desktop, which need no library of the system. The only 32-bit program is a headless one for the older Raspberry Pis (ARMv6). |
| Logging | Structured, coloured log lines: time, level, component, message, and `key='value'` fields. HIDI logs little, since the interfaces show its state. |
| OpenRGB | Supported through a server the user runs. HIDI does not bundle one. |

## What HIDI has

### Instruments

- Every keyboard and game controller is an instrument with a MIDI device
  of its own, named after the device, from the moment it is plugged in.
- Linux: input through evdev, with hot-plugging, the nodes of one device
  merged, and grabbing. What a device is follows from the controls it has,
  tested against 156 real devices from SDL and libinput, and from udev's
  corrections for what only looks like a game controller. Windows: Raw
  Input for keyboards and most game controllers, XInput for Xbox
  controllers, and a low-level hook that keeps keyboards from typing while
  HIDI is on. HIDI's own reader for the Steam Controller of 2026 on
  Windows.
- HIDI as a whole turns off and on by a tap of Caps Lock (a profile's
  `hidi_global_toggle`, or one toggle for every device from the settings),
  and every device by itself, by the switch on its card or a key bound to
  `hidi_device_toggle`. Devices that are off are remembered by port, or by
  model where the settings say so.
- HIDI is off while the user is away: the screen locked, another user at
  it, or the system asleep.
- A keyboard and a mouse in one device (Linux, such as Logitech's K400): the
  pointer goes on working while the keyboard plays.
- Learning mode, from a key, the window or the icon: axes stand still
  until moved by a share of their way, up to 75 %.
- No note is left sounding when HIDI ends: it stops cleanly when its terminal
  is closed or the user signs out, and on Linux a small process ends the notes
  of a HIDI that was killed or crashed. A HIDI that hangs ends itself and
  gives the keyboards back.
- HIDI runs before ordinary programs where the system lets it, so that keys
  are not late on a busy computer.

### Profiles

- TOML, schema 1. A keyboard profile with Piano, Chromatic and Control
  layouts, and one for game controllers that names the stick for the pitch
  bend and gives everything else a part by its number (`[generate]`).
- Notes, controllers, the pitch bend, program changes, commands, keys left
  to the system, and silence; combinations of keys and of buttons; several
  controls on one note, each press ending and starting it again; layouts
  with commands of their own; axes bound whole or by halves, centred or
  not, reversed, with dead zones and trigger points; velocity from how fast a control is
  pressed; chord memory; what happens to a controller on a change of
  channel or layout; a fixed channel for anything that plays on one.
- Virtual knobs, latching controller keys and glides; see below.
- Profiles of the user in `profiles/user`, before the factory ones; a
  profile for one product; followed while HIDI runs. Examples for single
  products in `docs/examples/profiles`.

### Output

- Linux: virtual ALSA sequencer devices, and sending to existing ports
  (`--connect`), which reconnects when a port comes back. For programs
  that read raw MIDI devices only, such as Bitwig Studio, each instrument
  can have a Virtual Raw MIDI port of its own (`raw_midi`, snd-virmidi),
  the same at every start, or one the user chose on its card.
- Windows: Windows MIDI Services, through the API Windows has, or else the
  preview copy beside `HIDI.exe`; HIDI refuses Windows older than 25H2. A
  long burst of messages is sent in parts. A restarted MIDI service is
  noticed and the devices are made anew.

- MIDI 2.0 on HIDI's own MIDI devices, as an option: controllers and the
  pitch bend in full resolution, which the system translates for programs
  without MIDI 2.0. The window and `hidi status` show the version in use.
- Network, on Linux and Windows: RTP-MIDI to up to 16 receivers, which
  find HIDI by its announcement or are named in the settings. Every packet
  carries what a lost one said, so that no note hangs.
- Bluetooth, on Linux: a MIDI device for phones, tablets and computers.
  Pairing is open for three minutes after `hidi pair` or a click in the
  settings.
- A serial port, on Linux: MIDI 1.0 at the speed of a MIDI cable or a higher
  one, and MIDI 2.0 for a microcontroller, with a firmware for the
  Raspberry Pi Pico that is a USB MIDI 2.0 device.

### Lights

- OpenRGB: what each key plays, the state of the command keys, knobs and
  latches, the notes that sound, and on Linux notes another program
  sends to the instrument. Per keyboard: enabled, disabled, or simulated in the window only. All
  colours can be changed.

### The window and the icon

- The instruments as cards: state, with − and + for octave, transpose,
  channel, velocity and layout, a curve of what came in and went out, and
  on request the device's input (a drawn keyboard, or every button and
  axis) and what goes out (notes, controllers, the pitch bend).
- The settings as a sheet, in use as they are changed and written when
  saved: among them frame limits of one's own, from 0 to 1000, and the
  step of the velocity. Profiles of the user that stand in for a factory
  profile are listed first.
- The profile page: a keyboard drawn and coloured by what its keys do,
  other keys and key combinations in rows of their own, with a builder for
  combinations; a game controller's buttons, their combinations, axes and
  hats; drag to swap, Ctrl to copy, undo and redo; generated parts drawn
  hollow, "Restore automatic mapping" and "Reset"; the number of the channel
  on every control that has a fixed one; detecting which axes rest in
  the middle, within a distance that can be set, and reversing levers that rest at their upper
  end; the toggles on any profile, also one without `[global]`; "Customise
  for specific device". The page runs the profile through the engine, fed
  by the device, so what lights up is what plays.
- The log in a bar at the bottom, with a level filter. A check for newer
  releases, when turned on. Warnings for unsaved settings and profiles,
  and on Windows while two or more keyboards are treated as one.
- It opens where it was, at the size it had, unless told not to.
- The icon in the tray, on Linux (StatusNotifierItem), also on a panel
  that starts after HIDI, and on Windows. It shows the knobs that keys
  hold.

### The terminal

- `hidi --headless`, with the state of HIDI and its instruments kept in
  the last lines and the log above; `hidi status`, `monitor`, `on`, `off`,
  `toggle`, `pair`, `devices`, `ports`, `config`, `profiles`, `doctor`, `gui`,
  `tray`.

### Release

- `scripts/release.sh` builds every archive reproducibly; the workflow
  builds twice, compares, attests and makes a draft release. Archives for
  Linux (amd64 and arm64, with and without the window, and ARMv6 without)
  and Windows (amd64, arm64). A udev rule, so HIDI needs no root, a desktop
  entry that starts the `HIDI` beside it, and in the headless archives a
  systemd service.

### Virtual knobs

Emulated analog controls for keyboards (gethiox/HIDI#59); the plan and its
history are in `docs/plans/analog-controls.md`.

- Knobs in profiles (`[vknobs]`): a controller or the pitch bend HIDI
  keeps, or an XY knob of two; a start or the middle to rest at, a release
  that stays or returns, a glide, and endless knobs that send their turns
  (offset, two's complement or signed bit). The factory keyboard profile
  has two, the pitch bend and the modulation wheel.
- A knob can have a name of the user's beside its own and a fixed channel;
  knobs are listed in the order of the file, which the window changes.
- Keys step a knob, turn it while held, set it, or grip it for the
  pointer, while held or toggled: the mouse turns it, and a touchpad
  places an XY knob with `pointer_input = "absolute"` where the finger is
  (Linux: evdev; Windows: Raw Input while gripped, for mice and precision
  touchpads, the pointer confined to its pixel). The pointer stays still
  unless the settings say otherwise.
- Controller keys latch and send a value of their own; controller and
  pitch bend keys glide.
- The settings: step size, turn time, the pointer's travel, locking and
  anchoring the pointer, the right mouse button giving the pointer back.
- The window: knob controllers marked on the card; the profile page makes
  knobs, binds controls to them and lists them with their controls.

## Which release brought what

- **2.0.0** (November 2026): HIDI 2, written anew.
- **2.1.0** (December 2026): virtual knobs, latches and glides; off while
  the user is away; the buttons on the cards; the window's place and size.
- **2.1.1** (December 2026): fixed channels; names and order of knobs, and
  names for axes, both also on the cards; raw MIDI ports that stay the same
  and can be chosen; a keyboard and a mouse in one device on Linux; the
  layout's buttons on the card; a desktop entry that works; release files
  named `HIDI` in capitals; axes that share a full MIDI connection evenly;
  Bluetooth keyboards that are recognised, on Linux and Windows; keyboards,
  mice and tablets no longer taken for game controllers, and pedals and
  handbrakes without a button, on Linux.
- **Not released yet**: notes end when HIDI is killed or its terminal is
  closed; HIDI ends itself when it hangs; it runs before ordinary programs;
  it plays with its built-in profiles where it cannot write them, on a full
  disk for instance; network MIDI; Bluetooth MIDI and serial MIDI on Linux;
  MIDI 2.0; fixed channels shown in the profile editor; a program and a
  service for Raspberry Pis without a screen, the 32-bit ones included. On
  Linux a stick nobody has moved yet no longer bends the pitch when HIDI is
  turned on, and simulated lights go off in the window at once. HIDI has one
  window: opened again, it comes to the front.

## Known limits

Windows:

- Keyboards cannot be told apart while they are kept from typing: keys go
  to the keyboard that typed last before HIDI was turned on, and turning
  one keyboard off does not give it back alone. The window warns.
- Game controllers cannot be taken from other programs.
- No sending to existing MIDI ports, and no MIDI input for the lights.
- Windows MIDI Services can hang after a program's devices are removed
  (microsoft/MIDI#1047). Microsoft has fixed it for a Windows update between
  November 2026 and March 2027; until it is installed, ending `midisrv.exe`
  clears the hang.
- The window stands still while it is moved or resized. A change to
  raylib's Win32 backend that fixes this is on the maintainer's forks
  (`win32-modal-loop-frames`), and not in raylib-go 0.63.0.
- The Steam Controller of 2015 and the Steam Deck's controls are read only
  through Steam.
- Keys typed into a program that runs as administrator may not reach HIDI
  while HIDI itself does not.

Linux:

- Screen lockers that do not tell logind (swaylock, i3lock and the like)
  are not noticed.
- A grip that begins while a finger moves the pointer takes the touchpad
  only once the finger is lifted; until then the pointer moves as well.
- At most 80 buttons and one hat of a game controller: the kernel's limit.
- The key of a press that ends while another program holds the keyboard
  stays down for HIDI until it is pressed again or the user was away.

Everywhere:

- Network and Bluetooth MIDI only send, and MIDI 1.0 only. Network MIDI has no password, and
  Bluetooth MIDI serves one device at a time and needs Linux.
- Serial MIDI only sends, to one port, and needs Linux.
- The window needs 64-bit Linux or Windows with OpenGL 3.3;
  on 32-bit ARM it could not be had (the ffi library HIDI calls raylib
  through has no 32-bit ARM support, raylib-go ships no library for it,
  and most GPUs of the 32-bit Raspberry Pi OS lack OpenGL 3.3), so the
  only 32-bit program has no window.
- Changed in the file only: which program a program change sends, the
  velocity and `touch` of a note, renaming a layout or a profile, and a
  profile from nothing; a channel offset, a key's own release and glide for
  a knob, and a key's latch, value and glide for a controller.
- A combination cannot be left to the system.
- A profile tried and not saved stays in use if the window ends without a
  word, until its file changes or HIDI starts again.
- Two keyboards with lights are written one after the other.
- No start at login. The check for updates is the window's.
- In a window close to its smallest width, the end of a card's line is cut,
  the + of the layout with it.

## Ideas for later

None of these is promised, and their order is only a suggestion.

Next:

- Signed programs for Windows (gethiox/HIDI#57), so that Windows knows whose
  they are and SmartScreen warns less.
- Start at login.
- The rest of the profile page: program changes, note options, latch, value
  and glide of keys, renaming, new profiles.
- MIDI ports chosen per instrument instead of `--connect` for all, as raw
  MIDI ports are already.
- "Copy device details": a button that copies what a device reports, for a
  report on GitHub about one that is not recognised, without its serial
  number and Bluetooth address. Such reports would also be the test data
  for Windows, which has none yet.
- Choosing what a device is where HIDI gets it wrong: a keyboard, a game
  controller, or nothing HIDI should use.

Windows:

- Sending to existing ports, and MIDI input for the lights.
- The raylib change for moving and resizing, once raylib and raylib-go have
  it.
- Telling keyboards apart while they are kept from typing, which needs a
  driver, or retyping the keys of keyboards that do not play with
  `SendInput`.
- The Steam Controller of 2015 and the Steam Deck.
- Newer previews of `Windows.Devices.Midi2.dll` than the one the archives
  carry (`packaging/windows/midi-api`), and archives without it once Windows
  has the API itself. HIDI uses Windows' copy wherever there is one already.

Playing:

- 14-bit controllers as an option of a knob (see the note in
  `docs/plans/analog-controls.md`), and channel pressure from a key.
- Colours of the lights per profile; an axis on a keyboard's light strip.
- An arpeggiator and a sequencer.
- Analog keyboards through their vendors' SDKs.

Further away: receiving MIDI over the network and over Bluetooth,
macOS.

Decided against for now: the wheel and two-finger scrolling as knob input,
and LFOs.

### Another toolkit for the window

raylib draws the window well enough, at the cost of placing every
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

- `--connect` with a real USB MIDI interface, unplugged and plugged back,
  and with more axes moving than its cable carries.
- The icon in GNOME (with the AppIndicator extension) and KDE.
- A DualShock 4 or DualSense on Windows, also over Bluetooth, and the
  Steam Controller of 2026 there, whose reader was written from the Linux
  driver.
- HIDI beside the real input-remapper.
- A keyboard and a mouse in one on Linux (Logitech K400, mice of Lightspeed
  receivers), whose pointer HIDI passes on; tested with a virtual one.
- Pedals and handbrakes without a button on Linux; tested with virtual ones.
- Network MIDI with macOS, iOS and Windows, and between machines at all;
  tested on one, with receivers made in software and with rtpmidid.
- MIDI 2.0 with a program that uses it on Windows, and with real ones on
  Linux.
- Bluetooth MIDI with a real phone, tablet or computer; tested with
  a second BlueZ and adapters made in software.
- Serial MIDI with a real port, synthesizer or microcontroller; tested with a
  pseudo terminal. The firmware for the Pico ran in an emulator of the first one only.
- HIDI on a Raspberry Pi, and its service.
- A precision touchpad on Windows placing an XY knob, whose reports Raw
  Input should deliver in the background.
- The desktop entry in a full desktop session; tested with GNOME's and
  KDE's launch tools.
