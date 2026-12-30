# HIDI guide

The details behind the [README](../README.md). The file formats are in the
[configuration reference](configuration.md).

- [Installing](#installing)
- [Starting](#starting)
- [Playing](#playing)
- [Virtual knobs](#virtual-knobs)
- [Turning HIDI off and on](#turning-hidi-off-and-on)
- [The window](#the-window)
- [Settings](#settings)
- [Editing a profile](#editing-a-profile)
- [Headless mode](#headless-mode)
- [Files](#files)
- [Hardware MIDI interfaces](#hardware-midi-interfaces)
- [Network MIDI](#network-midi)
- [Bluetooth MIDI](#bluetooth-midi)
- [Serial MIDI](#serial-midi)
- [MIDI 2.0](#midi-20)
- [DAWs under Linux](#daws-under-linux)
- [Key lighting](#key-lighting)
- [Windows](#windows)
- [Troubleshooting](#troubleshooting)
- [Building from source](#building-from-source)

## Installing

### Linux

HIDI reads `/dev/input` and creates MIDI devices through the ALSA
sequencer. It does not need root, but your user needs access to both.

- **Input devices:** install `70-HIDI.rules` (see the README). It gives the
  devices to whoever is logged in at the machine. The alternative is the
  `input` group (and `audio` where sound is not given by login), followed by
  logging out and in:

  ```bash
  sudo usermod -aG input,audio "$USER"
  ```

  Either way, any program you run can read every key pressed. Programs
  under X11 can do that anyway.
- **On your `PATH`:** link the program; do not copy it. It looks for
  `libraylib.so.6.2.0` next to itself.

  ```bash
  ln -s "$PWD/HIDI" ~/.local/bin/hidi
  ```

- **Desktop entry:** `HIDI.desktop` starts the `HIDI` beside it. Start HIDI
  once, by either of the two: it then writes its place and that of its icon
  into `HIDI.desktop`, which from then on works from anywhere. Copy it or
  link to it on the desktop, or put it into the menu:

  ```bash
  mkdir -p ~/.local/share/applications && cp HIDI.desktop ~/.local/share/applications/
  ```

  A desktop asks once whether to trust such a file: "Allow Launching" in the
  right-click menu in GNOME, a question at the first start in KDE and Xfce.
  GNOME's file manager starts no such files from an ordinary folder; use the
  menu there. After moving the folder or unpacking a new version, start HIDI
  from there once and copy the file again.

- **Libraries:** the build with a window needs glibc, `libX11.so.6`,
  `libffi.so.8` (`libffi8` on Debian and Ubuntu, `libffi` on Fedora and
  Arch) and `libraylib.so.6.2.0` from the archive. Without them, HIDI does
  not start, not even headless.
- **Wayland:** the title bar may show a generic icon; the task bar shows
  HIDI's when it matches `HIDI.desktop`.
- **No desktop:** use a build whose name ends in `-headless`. They need no
  libraries: `linux-amd64-headless` for PCs, `linux-arm64-headless` for a
  64-bit system on a Raspberry Pi 3, 4, 5 or Zero 2 W, and
  `linux-armv6-headless` for a 32-bit system on any Raspberry Pi, the first
  Zero included.

### Windows

- Windows 11 25H2 or later.
- Windows MIDI Services API: until Microsoft ships it with Windows (planned
  for 2027), `Windows.Devices.Midi2.dll` and its `.pri` file must sit next to
  `HIDI.exe`. The release archive includes them (Microsoft's "In-box
  Preview 11", 0.99.92-preview.11, under its own licence). When Windows has
  the API itself, Windows' copy is used. `hidi doctor` shows which one was
  found. For your own build, take both files from
  `Windows.Devices.Midi2.<version>.nupkg` (a zip) on the
  [microsoft/MIDI releases page](https://github.com/microsoft/MIDI/releases);
  do not use the copy from Microsoft's Tools installer.
- `raylib.dll` and `libffi-8.dll` draw the window and must sit next to
  `HIDI.exe`. Their licences are in `raylib-LICENSE.txt` and
  `libffi-LICENSE.txt`.
- `HIDI.exe` opens no console. From a command line it writes there, but the
  prompt returns at once: use `start /wait hidi doctor` or redirect the
  output (`hidi doctor > report.txt`). `--console` opens a console window of
  its own, for example in a shortcut: `HIDI.exe --console --headless`.

## Starting

Run `hidi`. The window opens and the tray icon appears. HIDI starts off:
your keyboard types until you turn HIDI on. Closing the window keeps HIDI
running in the tray. Starting `hidi` again opens the window of the running
one, or brings it to the front: HIDI has one window at a time.

Tray icon:

- Click: open the window, or bring it to the front.
- Middle click: turn HIDI on or off.
- Menu: whether HIDI is on and how many instruments it has, then on/off,
  learning mode and "Quit HIDI".
- Green keys: on. Grey keys: off. Blinking green and yellow: learning mode.
- While keys hold virtual knobs, bars over the icon show their values:
  up to three knobs in yellow, and one XY knob with X in red and Y in blue.
  The logo in the window shows the same.

Settings: **Open window at startup**, **Turn on at startup**.

On Linux the tray icon needs StatusNotifierItem support: KDE, Xfce, Waybar
and similar bars, or GNOME with the AppIndicator extension. Without it, HIDI
shows the window instead, and closing the window quits HIDI, unless a tray
appears later.

## Playing

### Keyboards

The default profile has three layouts: **Piano**, **Chromatic** and
**Control** (every key plays its own note number, from 0 up, for
triggering clips or pads). F11 and F12 switch between them, and so do the
− and + of the layout on the card in the window.
The function keys and Esc work as listed in the README. F7 and F8 change
the velocity by 16 by default (setting: **Velocity step**).

In Piano and Chromatic, these keys keep working for the system: modifiers,
Tab, Enter, Backspace, Backslash, Menu, Space, arrows, the navigation block,
Print Screen, Scroll Lock, Pause and media keys.

`` ` `` holds the pitch bend and `1` the modulation wheel: while held, the
mouse or touchpad moves them, and the pitch bend springs back on release.

### Game controllers

Any controller works without a profile of its own, also pedals and
handbrakes that have no button:

- Buttons play notes from C1 up, in button order. Hat and D-pad directions
  count as buttons.
- Axes send controllers from CC 16 up.
- The (left) stick bends the pitch.

The mapping is by control number, so it is the same every time the
controller is plugged in.

## Virtual knobs

A virtual knob is a controller, or the pitch bend, that HIDI keeps and that
keys move. The default keyboard profile has two: `vknob1` (pitch bend) and
`vknob2` (modulation).

A key bound to a knob can:

- **grip** it: while the key is held, the mouse or the touchpad turns it.
  With `grip = "toggle"` one press grips it and the next lets go.
  Any mouse will do, also the touchpad of a wireless keyboard that is
  playing.
- **step** it up or down: one step for each press.
- **turn** it up or down: it moves while the key is held, at an even
  speed. Turning both ways at once leaves it where it is.
- **set** it to a value.

A knob can glide, return to its start on release, or be endless (it sends
how far it turned, like an endless encoder). XY knobs move two values
together; with pointer input type "absolute" (`pointer_input =
"absolute"`) a touchpad places an XY knob where the finger is, like an XY
pad, and a mouse leaves it alone. Knobs belong to the profile,
so they keep their values when the layout changes.

A knob can have a name of yours, shown behind its own: `vknob1: "Filter"`.
On the card of the instrument it stands below what the knob sends.
Keys go by its own name, so renaming breaks nothing; nor does moving a
knob up or down in the list. Each of its values, like any note, controller,
pitch bend or program change, can play on a **fixed channel** instead of
the instrument's.

A right click while a knob holds the pointer gives the pointer back: every
grip ends, and a held key grips again at its next press (setting: **Right
mouse button releases the pointer**).

Keys that send a controller can also latch (tap on, tap off), send a value
of their own, and glide.

```toml
[vknobs.cutoff]
name = "Filter"
cc = 74
channel = 2         # always, whatever channel the instrument is on
starts_at = 64
glide = "150ms"

[vknobs.pad]
x = { cc = 20, centered = true }
y = { cc = 21 }
pointer_input = "absolute"

[[layout]]
name = "Knobs"

[layout.bindings]
KEY_Q = { vknob = "cutoff" }                # grip: the mouse turns it
KEY_W = { vknob = "cutoff", turn = "up" }   # while held
KEY_S = { vknob = "cutoff", turn = "down" }
KEY_R = { vknob = "cutoff", step = "up" }   # one step a press
KEY_F = { vknob = "cutoff", step = "down" }
KEY_E = { vknob = "cutoff", set = 127 }
KEY_T = { vknob = "pad", grip = "toggle" }  # toggle: the touchpad is an XY pad
```

Full reference: [Virtual knobs](configuration.md#virtual-knobs).

## Turning HIDI off and on

While HIDI is on, keyboards do not type. Tap **Caps Lock** (shorter than
half a second) to turn HIDI off or on. Held longer, Caps Lock works as
usual; a tap no longer switches capitals (setting: **Toggle on tap
only**). On Linux the pass-through on hold needs the udev rule.

When HIDI turns off, notes stop and the pitch bend resets. Controllers keep
their values unless **Reset controllers when turned off** is on. MIDI
devices stay in place. Game controllers are not taken from other programs
unless **Exclusive game controller access** is on (Linux only).

- **The toggle key belongs to the profile** (`hidi_global_toggle`). Any key
  or key combination can be used, or one toggle for all devices can be set
  with **Global toggle key**. A keyboard without any toggle is not grabbed: it plays
  and types, and its card says so.
- **Per device:** the switch on each card, or a key bound to
  `hidi_device_toggle`, turns one device off. It stays off until turned on
  again, also across restarts. It is remembered by name and port, or by
  model with **Remember keyboards by model** and **Remember game
  controllers by model**.
- **Away from the session:** HIDI is off while the screen is locked,
  another user has the screen, or the system is going to sleep. Keys typed
  then are ignored and not lit. HIDI comes back on afterwards, unless
  **Stay off after screen lock** is on.
  - Windows reports all of these, plus Ctrl+Alt+Del and UAC prompts.
  - Linux uses systemd-logind (or elogind). GNOME and KDE report screen
    locks; swaylock, i3lock and similar lockers do not. There, turn HIDI off
    before locking.
  - Afterwards HIDI releases keys that were held, so none stays stuck (for
    example the L of Win+L).

## The window

Each device has a card:

- **Name, type and profile.** The profile's colour shows its kind: grey
  for a factory profile, yellow for a customised factory profile (all
  devices of a type), green for a customised device profile (one model).
  A key to the colours sits at the bottom of the page; with many cards, it
  shows once the list is scrolled to its end.
- **State:** octave, transpose, channel, velocity and layout with −/+
  buttons, the number of notes playing, input and output rates, and the
  remembered chord. The buttons work while the device plays; those of the
  layout stop at the first and the last. In a narrow window the labels are
  shortened. A graph behind the card shows the last 12 seconds of input
  (green) and MIDI output (yellow).
- **show input / output:** draws the device (a full keyboard, or every
  button and axis of a controller) and what it sends: notes, controllers,
  pitch bend and knobs.
- **Switch on the left:** turns this device off and on.
- **OpenRGB sign** (keyboards): cycles between enabled, disabled and
  simulated (lights drawn in the window only).
- **Raw MIDI port** (Linux, with **Virtual raw MIDI ports** on): the port of
  the instrument; click it to choose another. See
  [DAWs under Linux](#daws-under-linux).

Controller numbers in the window match the profile. **Show control
names** adds names such as `BTN_SOUTH`. Hardware that
is several devices (a flight stick with keys) gets one card per part.

At the top: the on/off switch, **learning mode**, the MIDI version in use
(green for MIDI 2.0; yellow if it is enabled but unavailable, hover for the
reason), and how much comes in and goes out. In learning mode an axis sends
nothing until it moves half its range (setting: **Learning mode
threshold**), so a DAW's MIDI learn picks up only the control you mean.

The status bar at the bottom shows the last log line; click or drag it up
for the full log. On its right is what is known of new releases (with
**Check for updates** on), and left of that the warnings: unsaved
settings, unsaved profiles, and on Windows "2 keyboards treated as one". A new
warning joins the others on their left.

The window opens where it was closed, at the same size (setting:
**Remember window position and size**).

The window needs OpenGL 3.3 and a 64-bit system.

## Settings

The gear icon opens the settings. Changes apply at once and are saved with
the disk icon or Ctrl+S; "Revert" undoes them. A description that is cut off
shows in full on hover.

The profile list at the bottom has **Your profiles** (each can be switched
off, edited, shown in the folder or deleted) and **Factory profiles** ("View", or
"Customise" to make your own copy, which then replaces the factory one; once
you have one, the button is "Edit custom profile").

All settings are described in the
[configuration reference](configuration.md#settings).

## Editing a profile

Open it with "Edit profile" on a card or "Edit" in the settings. Factory
profiles are read-only; "Customise" makes your own copy.

- **Choose a control** by clicking it or pressing it on the device. Then
  make it play a note, send a controller or pitch bend, run a command, move
  a virtual knob, or do nothing. Pressing chooses nothing while a field is
  being typed in, and **Auto select on activity** (below Save) turns it
  off. Messages and warnings show in the header, in sight while scrolling.
- **Mouse:** drag to swap two controls, Ctrl+drag to copy. Right click
  empties a control, Ctrl+right click leaves a key to the system, Alt+right
  click restores the generated mapping. The page footer lists these.
- **Layouts:** the row at the top selects the layout to edit (green). The
  layout the device plays now has a white border. The checkbox marks the
  starting layout. Below it, layouts are added, removed and moved.
- **Combinations:** "+ Combination", then click or press the keys or
  buttons. The last one is the trigger, the others must be held. Ctrl+right
  click removes one.
- **Axes:** controller or pitch bend (centered for sticks, reversible, with a
  dead zone), a note or command triggered at a point, or split into two
  halves. "Detect axes rest position" sets sticks to centered and can
  reverse levers; leave the controller alone while pressing it.
- **Game controllers:** generated mappings are drawn hollow, your own
  filled. "Restore automatic mapping" resets one; "Reset" rebuilds the whole
  profile.
- **One device only:** "Customise for specific device" makes a profile for
  that model alone.
- **Channel:** a note, controller, pitch bend or program change plays on the
  instrument's channel, or on a fixed one. A control with a fixed channel
  has an orange mark over its corner: a MIDI socket and the channel's number.
- **Virtual knobs:** listed below the controls, with what they send, how
  they behave, their current value and the controls that move them.
  "Rename" gives one a name of yours, ▲ and ▼ move it in the list.
- **Axis names:** "Rename" beside an axis that sends a controller or the
  pitch bend names what it sends: `ABS_X: "Filter"`. The name is also shown
  on the card of the instrument.
- **Only in the file:** which program a program change sends, the velocity of
  a single note and `touch`, `latch`, `value` and `glide` of a key, a
  `channel_offset`, and the name of a layout or a profile. The page keeps
  what the file says of them. See the
  [configuration reference](configuration.md#profile-files).

The device plays the profile as shown, saved or not, so changes can be
tried at once. Save with the disk icon or Ctrl+S; Undo/Redo with Ctrl+Z and
Ctrl+Y; "Revert" goes back to the file. Saving rewrites only the changed
lines, so comments in the file stay. While HIDI is on and the keyboard is
grabbed, the shortcuts do not reach the window: use the buttons.

## Headless mode

```bash
hidi --headless
```

Runs without window or tray until Ctrl+C, with a live status at the
bottom of the terminal. Add `--on` to start turned on (or set `start_on`).
Turn HIDI off before Ctrl+C, or use `--no-grab`, so your keyboard still
types.

From another terminal: `hidi status`, `hidi monitor`, `hidi on`/`off`/`toggle`,
`hidi pair` (see [Bluetooth MIDI](#bluetooth-midi)), `hidi gui` (window for a running HIDI) and `hidi tray` (icon for a running
HIDI). All commands: `hidi --help`.

### Starting with the system

A Raspberry Pi without a screen can start HIDI by itself with
`hidi.service`, which is in the `-headless` archives. It is optional. Nobody
logs in at such a machine, so the udev rule does not help there; use the
groups instead:

```bash
sudo usermod -aG input,audio "$USER"
```

Link the program as `hidi` and install the
service for your user from the unpacked folder:

```bash
mkdir -p ~/.local/bin ~/.config/systemd/user && ln -sf "$PWD/HIDI" ~/.local/bin/hidi && cp hidi.service ~/.config/systemd/user/
```

Let your services run without a login, and restart for the groups to apply:

```bash
systemctl --user enable hidi && loginctl enable-linger && sudo reboot
```

HIDI is then on from the start, so an attached keyboard plays and does not
type; the toggle key (Caps Lock) turns it off. `hidi status` and
`journalctl --user -u hidi` tell how it is doing.

## Files

| | Linux | Windows |
|---|---|---|
| Settings and profiles | `~/.config/HIDI` | `%AppData%\HIDI` |
| HIDI's own state | `~/.local/state/HIDI` | `%LocalAppData%\HIDI` |

`settings.toml` holds the settings; `profiles/factory` the built-in
profiles (rewritten at every start); `profiles/user` your own, which take
precedence. Profile changes apply while HIDI runs. `hidi config` prints the
paths. Details: [configuration reference](configuration.md).

## Hardware MIDI interfaces

HIDI can also send straight to an existing MIDI port, for example a USB
MIDI interface on a Raspberry Pi (Linux only for now):

```bash
hidi ports
```

```bash
hidi --headless --connect "USB MIDI"
```

The port name can be partial. HIDI connects when the port appears and
reconnects after it is unplugged. To keep it, pick the port under **Extra
MIDI outputs** in the settings.

Several devices can send to one port. When all their sticks and levers
together have more to say than the MIDI cable carries, every axis is
updated equally often, and notes go first.

## Network MIDI

HIDI can send MIDI over the network with RTP-MIDI, also called AppleMIDI,
which macOS and iOS have built in. A Raspberry Pi with a keyboard can play a
computer or a tablet in the same network this way. Turn on **Network MIDI**
under **MIDI** in the settings, or, without a window, in `settings.toml`:

```toml
[output]
network_midi = true
```

HIDI then appears on the network as "HIDI" followed by the host name, for
example "HIDI raspberrypi". Connect to it from the other side:

- **macOS**: open Audio MIDI Setup, then the MIDI Studio window and its
  network settings. Turn on a session, choose HIDI in the directory and click
  Connect.
- **iPad and iPhone**: use an app that lists network MIDI devices.
- **Linux**: run [rtpmidid](https://github.com/davidmoreno/rtpmidid). It
  finds HIDI and offers it as an ALSA port.
- **Windows**: network MIDI is a preview feature of
  [Windows MIDI Services](https://microsoft.github.io/MIDI/).

HIDI can also connect by itself, and connects again whenever the other side
comes back. Add the address under **Network receivers**, or in the file:

```toml
[output]
network_midi = true
network_connect = ["studio.local", "192.168.1.20:5004"]
```

All instruments share one connection. Give them different MIDI channels to
tell them apart. `local_midi = false` turns off HIDI's own MIDI devices on the
machine it runs on, so that it sends to the network only.

`hidi status` shows who is connected and how long MIDI takes to arrive.

- There is no password and no encryption: use it in networks you trust.
- HIDI uses the UDP ports 5004 and 5005, or the next free pair, and 5353 to
  be found. A firewall has to let them in.
- Cable is better than Wi-Fi. Lost packets do not leave notes hanging, but
  they are late. On a Raspberry Pi with Wi-Fi, turn power saving off, which
  can add a tenth of a second:

```bash
sudo iw wlan0 set power_save off
```

## Bluetooth MIDI

On Linux, HIDI can act as a Bluetooth MIDI device: a Raspberry Pi with a
keyboard becomes a wireless MIDI keyboard for a phone, a tablet or a computer.
It uses the computer's own Bluetooth or a USB adapter, with BlueZ 5.63 or
newer. Turn on **Bluetooth MIDI** under **MIDI** in the settings, or in
`settings.toml`:

```toml
[output]
bluetooth_midi = true
```

A new device has to be paired once. Click **Pair new device** in the settings,
or run:

```bash
hidi pair
```

For three minutes, or until a device has paired, HIDI accepts a new one.
Paired devices can connect at any time. Look for "HIDI" followed by the host
name, for example "HIDI raspberrypi"; some systems show the host name alone.

- **Android**: connect from the Bluetooth MIDI list of a music app. For apps
  without one, use an app that connects Bluetooth MIDI devices for others,
  such as MIDI BLE Connect. The Bluetooth page of the Android settings alone
  is not enough.
- **iPad and iPhone**: connect from the Bluetooth MIDI list of a music app,
  such as GarageBand, not from the Bluetooth page of the system's settings.
- **macOS**: open Audio MIDI Setup, then its Bluetooth window, and click
  Connect.
- **Windows**: pair HIDI under Bluetooth in the settings of Windows. Which
  apps can use it depends on the version of Windows; Bluetooth in
  [Windows MIDI Services](https://microsoft.github.io/MIDI/) is a preview
  feature.

Good to know:

- One device can be connected at a time.
- All instruments share the connection. Give them different MIDI channels to
  tell them apart.
- `hidi status` shows who is connected.
- When HIDI stops or Bluetooth MIDI is turned off, the device is disconnected.
  Connect it again once HIDI is back, if it does not do so by itself.
- If a device has forgotten HIDI and cannot pair again, HIDI's computer still
  knows it. Remove it there with `bluetoothctl remove` and its address, which
  `bluetoothctl devices` lists, and pair again.
- If Bluetooth cannot be turned on, it may be blocked: `sudo rfkill unblock
  bluetooth`.

The other device decides how often it listens. BlueZ asks for every 30 to
50 ms, which can be felt while playing. To ask for 11 to 15 ms, put this into
`/etc/bluetooth/main.conf`, under the existing `[LE]`, and restart Bluetooth
with `sudo systemctl restart bluetooth`:

```ini
[LE]
MinConnectionInterval=9
MaxConnectionInterval=12
```

## Serial MIDI

On Linux, HIDI can send MIDI to a serial port, such as the one on the pins of a
Raspberry Pi. There it reaches a synthesizer through a MIDI cable, or a
microcontroller that appears as a USB MIDI device on a computer: a Raspberry Pi
Zero cannot be that itself while a keyboard is plugged into it.

Turn on **Serial MIDI** under **MIDI** in the settings, or in `settings.toml`:

```toml
[output]
serial_midi = true
```

All instruments share the port. Give them different MIDI channels to tell them
apart. The port, its speed and the MIDI version can be changed below the switch,
or with `serial_port`, `serial_baud` and `serial_midi_2`.

On a Raspberry Pi, turn the serial port on first: in `sudo raspi-config`, under
**Interface Options**, **Serial Port**, answer no to the login shell and yes to
the hardware, and restart. The port sends on GPIO 14, pin 8 of the header.

**To a synthesizer.** Leave the version at 1.0 and the speed at automatic. The
pin must not be wired to a MIDI socket directly: use a MIDI output for 3.3 V, on
a HAT for instance. A MIDI cable takes one millisecond for a note, so give
fast sticks and levers to few instruments at once. HIDI sends notes first.

**To a microcontroller, MIDI 1.0.** The port carries plain MIDI bytes, so any
firmware that passes serial MIDI on to USB will do. If it can be told to use a
higher speed than 31250 baud, set the same one in HIDI.

**To a microcontroller, MIDI 2.0.** HIDI's own firmware for the Raspberry Pi
Pico and Pico 2 takes MIDI 2.0 at 1000000 baud, a tenth of a millisecond for a
note, and passes it on as a USB MIDI 2.0 device. A computer without MIDI 2.0
gets MIDI 1.0 from it. The kernel of the Raspberry Pi needs no MIDI 2.0 support
for this. The firmware is new: it has run in an emulator, but not on a board
yet.

Connect two wires and choose version 2.0 in HIDI. The Pico gets its power from
the computer it is plugged into, so connect nothing else:

| Raspberry Pi | Pico |
|---|---|
| pin 8 (GPIO 14, TXD) | pin 2 (GP1) |
| pin 6 (ground) | pin 3 (ground) |

To build it, install CMake and the Arm compiler, and get the Pico SDK and
TinyUSB:

```bash
sudo apt install cmake build-essential gcc-arm-none-eabi libnewlib-arm-none-eabi libstdc++-arm-none-eabi-newlib
```

```bash
git clone --depth 1 -b 2.3.1 https://github.com/raspberrypi/pico-sdk ~/pico-sdk
```

```bash
git clone --depth 1 -b 0.21.0 https://github.com/hathach/tinyusb ~/tinyusb
```

Then, in HIDI's source, with `pico` in place of `pico2` for the first Pico:

```bash
PICO_SDK_PATH=~/pico-sdk PICO_TINYUSB_PATH=~/tinyusb cmake -S firmware/pico -B build/pico -DPICO_BOARD=pico2
```

```bash
cmake --build build/pico
```

Hold the button of the Pico while plugging it in, and copy
`build/pico/hidi-serial.uf2` to the drive that appears. The LED is on while the
Pico hears HIDI.

Good to know:

- `hidi status` and the settings show whether the port could be opened. HIDI
  only sends, so it cannot tell whether anything is connected.
- When HIDI may not open the port, add your user to the group it names, usually
  `dialout`: `sudo usermod -aG dialout $USER`, and log in again.
- While nothing is played, HIDI sends Active Sensing, so that a synthesizer that
  knows it ends its notes when the cable is pulled. The firmware does the same.
- Other microcontrollers can be used too. The format of MIDI 2.0 on the line is
  described in
  [`doc.go`](../internal/output/serialmidi/doc.go), and
  [`receiver.h`](../firmware/pico/receiver.h) reads it with nothing of the Pico
  in it.

## MIDI 2.0

MIDI 1.0 divides the travel of a stick, a trigger or a virtual knob into 128
steps. With MIDI 2.0, HIDI sends its whole resolution, so that slow filter
sweeps have no audible steps. Turn on **MIDI 2.0** under **MIDI** in the
settings, or in `settings.toml`:

```toml
[output]
midi_2 = true
```

Applications without MIDI 2.0 support work as before: the system translates
for them. Turning it on or off makes HIDI's MIDI devices disappear for a
moment, and an application may have to be connected again.

With **MIDI 2.0** off, as HIDI comes, its devices are plain MIDI 1.0 ones. Turn
it off if an application misses notes or controllers: some systems and
applications do not handle MIDI 2.0 well yet.

- **Linux**: needs kernel 6.5 or newer, built with MIDI 2.0 support
  (`CONFIG_SND_SEQ_UMP`), as Ubuntu's is. The kernel of Raspberry Pi OS is
  built without it. HIDI then uses MIDI 1.0 and shows that in the window, in
  `hidi status` and in the log.
  PipeWire 1.4 or newer receives MIDI 2.0.
- **Windows**: needs an application made for Windows MIDI Services. Others
  receive MIDI 1.0.
- Network MIDI and Bluetooth MIDI always send MIDI 1.0. Serial MIDI has a switch
  of its own (see [Serial MIDI](#serial-midi)).
- Notes keep HIDI's velocities from 1 to 127.
- HIDI announces its devices as MIDI 2.0 ones but does not negotiate with other
  devices (MIDI-CI).

## DAWs under Linux

Many DAWs on Linux, such as Bitwig or Reaper, read raw MIDI devices only, not
ALSA sequencer ports. Create virtual raw MIDI devices and let HIDI use them:

```bash
sudo modprobe snd-virmidi enable=1,1 midi_devs=4,4
```

```bash
hidi --raw-midi
```

This makes eight ports (four per card). Turn on **Virtual raw MIDI ports**
in the settings to keep it. Each instrument's card has a button with its
port, for example "Raw MIDI 2-0" (card 2, device 0).

**Raw MIDI port assignment** in the settings says who chooses the port:

- **automatic**: HIDI gives each instrument a port, and the same one at
  every start, in whatever order the devices come up. The first time, the
  ports go to the devices in the order of their names, about two seconds
  after the last one was connected.
- **manual**: an instrument has a port only if you choose one.

Click the button on the card to choose a port. This works in both modes. In
automatic mode the device that had the port gets another one, if one is
free. Two devices you choose the same port for share it. With more devices
than ports, some have none: make more ports, or choose who gets them.

In Bitwig, add a controller (Settings → Controllers) with the port as
input. Bitwig names the ports "Virtual Raw MIDI", "Virtual Raw MIDI 2" and
so on, with "#2" for the second card, and lists each 16 times ("/0" to
"/15"); any of the 16 works. To find which port is which, play and watch
Bitwig's activity indicator.

Load the module at boot:

```bash
echo "options snd-virmidi enable=1,1 midi_devs=4,4" | sudo tee /etc/modprobe.d/snd-virmidi.conf
```

```bash
echo snd-virmidi | sudo tee /etc/modules-load.d/snd-virmidi.conf
```

## Key lighting

Requires [OpenRGB](https://openrgb.org) running with its SDK server on.
Turn on **Key lighting (OpenRGB)** in the settings, or start with
`--openrgb 127.0.0.1:6742`. HIDI
connects whenever the server is there.

- Playing keys: C, other white keys and black keys in three colours. Unused
  keys are dim red; system keys have their own colour.
- A sounding note turns white.
- Command keys show state: octave and transpose brighter the further they
  went, channel keys in the channel's colour, learning mode yellow
  (blinking while on), velocity keys cyan by velocity, chord key bright while
  a chord is remembered.
- Knob keys light X red and Y green, brighter with the knob's value; a key
  that toggles a grip is dimmer while its grip is off. Latched controller
  keys are lit while on.
- While HIDI is off, the keyboard is lit evenly.
- On Linux, notes that other programs send to an instrument's MIDI device
  light the keys too.

All colours can be changed under **Key colours**.

## Windows

HIDI on Windows is a preview, built on Windows MIDI Services, which is
new and still has bugs.

Differences from Linux:

- **All keyboards stop typing while HIDI is on.** Windows cannot grab one
  keyboard and leave another.
- **Grabbed keyboards act as one.** Windows does not say which grabbed
  keyboard a key came from, so keys go to the keyboard that typed last
  before HIDI turned on. The status bar warns about it (right click hides
  the warning). `--no-grab` keeps every keyboard separate, but they type.
- **Game controllers are never grabbed.**
- **Xbox controllers** (and imitations) use XInput, all named "Xbox
  controller", at most four. Other controllers are read as HID devices
  with all their buttons (up to 128).
- **Virtual knobs** read raw mouse movement, unaffected by acceleration or
  screen edges. The touchpad works as an XY pad only on precision
  touchpads, and while one is gripped every pointer is held, not only the
  touchpad.
- Sending to existing MIDI ports and lighting keys from incoming notes are
  not available yet.

### If MIDI stops working on Windows

The Windows MIDI service can hang after a program removes its MIDI devices
or quits
([microsoft/MIDI#1047](https://github.com/microsoft/MIDI/issues/1047),
[#1236](https://github.com/microsoft/MIDI/issues/1236)). Symptoms: HIDI is
slow to quit, the next start cannot create MIDI devices, and other programs
lose MIDI too. Microsoft has fixed it and says the fix comes with a Windows
update between November 2026 and March 2027, so install Windows updates
first.

Fix without restarting Windows (as administrator):

```
taskkill /F /IM midisrv.exe
```

`Restart-Service midisrv` does not work. A running HIDI recreates its
devices within seconds; your DAW may need to rescan.

## Troubleshooting

```bash
hidi doctor
```

Checks input access and MIDI device creation step by step, and plays a
test chord until Ctrl+C. On Windows it also shows the build and where
Windows MIDI Services was found.

| Problem | Fix |
|---|---|
| A device plays the wrong things | `hidi devices` shows which profile it uses. |
| Some keys do not sound when several are held | [Key rollover](#key-rollover) of the keyboard. |
| A device is missing, or taken for another kind | `hidi devices` shows what HIDI takes each device for. Please report a wrong one, with its name and model. |
| A profile is ignored | `hidi profiles` lists what is wrong with it. |
| Nothing in the DAW (Linux) | `aconnect -l` lists HIDI's MIDI ports. |
| Keys sound late while the computer is busy (Linux) | Allow your user real-time priority, as for other audio programs: with your distribution's `realtime` or `audio` group, or an `rtprio` limit in `/etc/security/limits.d/`. `hidi --headless -v` logs "process priority raised" when HIDI has it. |
| HIDI crashed | The next start names a crash report file; attach it to your bug report. |
| More detail | `hidi --headless -v` logs ignored devices, `--log-midi` every MIDI message. |

### Key rollover

How many keys a keyboard can report at once is its **key rollover**. Many
keyboards, most laptops and office keyboards among them, report only some
combinations of three or more keys; the others never reach the computer, so
no program can see them, and a chord misses a note.

- To find out: open Notepad or any text field with HIDI off and hold the
  keys of the chord. If a letter is missing there too, it is the keyboard.
- Another place for the chord often helps: which keys get in each other's
  way depends on the keyboard. The Chromatic layout spreads them another
  way than Piano.
- A keyboard with **N-key rollover** (NKRO, sold for gaming mostly) reports
  every key. Some need it switched on, or have it only over a cable; "6KRO"
  is six keys at once.

### Many buttons and hats on Linux

The Linux kernel supports at most **80 buttons** and **one hat** per
controller; the rest are dropped for every program. A VKB stick with 128
buttons has 80 on Linux and 128 on Windows.

- Easiest: in the controller's configuration tool (such as VKBDevCfg), put
  the important buttons in the first 80 and make extra hats send buttons.
- To keep extra hats, add a kernel quirk with the controller's USB IDs
  (from `lsusb`) to the kernel command line, then reboot. Example for a VKB
  Gladiator EVO:

  ```
  usbhid.quirks=0x231d:0x0200:0x100000
  ```

  This does not raise the button limit.

### Steam Controller

- **Linux:** works through the kernel's `hid-steam` driver. Quit Steam
  first. The 2026 controller and the Steam Deck need a recent kernel and
  start as mouse and keyboard: hold Start (three lines) for half a second
  to switch to controller mode. Motion sensors appear as a separate
  "Motion Sensors" part. An example profile is in
  [examples](examples/profiles).
- **Windows:** HIDI reads the 2026 controller directly (cable, Bluetooth,
  receiver); quit Steam first. It is a mouse and keyboard again when HIDI
  quits. The 2015 controller and the Steam Deck work through Steam as an
  Xbox controller.

### Input remappers

Tools such as input-remapper take the keyboard and forward it through a
device of their own. Play that forwarded device in HIDI instead.

## Building from source

Go 1.27 or later, no C toolchain:

```bash
CGO_ENABLED=0 go build -o HIDI ./cmd/hidi
```

```bash
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o HIDI.exe ./cmd/hidi
```

- Without `CGO_ENABLED=0` the window is left out; `-tags headless` leaves
  it out on purpose and needs no system libraries.
- Windows releases also run `go generate ./cmd/hidi` (icon and version,
  needs [go-winres](https://github.com/tc-hib/go-winres)) and use
  `-ldflags "-H windowsgui"` (no console window), plus
  `-tags extlib,ffi_no_embed` with `raylib.dll` and `libffi-8.dll` shipped
  next to the program. Without the tags the libraries are embedded and
  written to `%TEMP%` and `%LocalAppData%` at start.
- Linux releases use `-tags extlib` and `-ldflags "-r \$ORIGIN"` with
  `libraylib.so.6.2.0` next to the program. Without them raylib is written
  to `$TMPDIR` at every start.

### Before a release

`cmd/hidi/testdata/releases` keeps the settings, profiles and notes every
released version wrote, and what its profiles played. `TestUpgrade` checks
that HIDI reads them all as that version did. For a new version, copy
`profiles/user` of the version before, add what is new to a profile, and
write the rest:

```bash
HIDI_WRITE_RELEASE=2.2.0 go test -run TestWriteRelease ./cmd/hidi
```

### Checking a release

Releases are reproducible: `scripts/release.sh` builds the same files byte
for byte from the same commit.

```bash
scripts/release.sh VERSION dist
```

Compare `dist/SHA256SUMS` with the release's. Release files also carry a
build provenance attestation:

```bash
gh attestation verify HIDI-VERSION-linux-amd64.tar.gz --repo gethiox/HIDI
```

### Working on HIDI

See [architecture](architecture.md) and the [roadmap](roadmap.md). One script
checks everything, and CI runs the same one. Before a push:

```bash
scripts/check.sh --quick lint test
```

Before you open a pull request:

```bash
scripts/check.sh
```

The whole takes up to five minutes with four processors. It says in the end
what it could not run for lack of a tool. `scripts/check.sh --quick` does all
of it too, but plays HIDI at random for a few seconds rather than a minute, as
CI does. Name parts to run only those:

| Part | What it does | Needs |
|---|---|---|
| `lint` | gofmt, `go mod tidy`, go vet and staticcheck, for HIDI with the window and headless, for Linux and Windows | – |
| `build` | builds and vets HIDI for every system there is a release for | – |
| `test` | `go test` with the race detector | a C compiler |
| `test-32bit` | `go test` as on older Raspberry Pis | an amd64 processor |
| `vm` | the tests with the kernel's input and MIDI interfaces, in a virtual machine: HIDI is played, killed, stopped, used at random, and heard through PipeWire and JACK, over Bluetooth and by rtpmidid | virtme-ng, QEMU, a generic kernel; PipeWire, WirePlumber, JACK 2 and a2jmidid; BlueZ and its test tools; rtpmidid |
| `window` | opens the window on a display nobody sees and clicks through it, then uses it at random | Xvfb, xdotool, Mesa |
| `fuzz` | feeds random data to whatever reads files, MIDI and reports of devices | – |
| `vulnerabilities` | looks for known faults in Go and the packages used that HIDI's own calls reach | the network |

`vm`, `window` and `fuzz` are scripts of their own too, `scripts/vm-test.sh`,
`scripts/window-test.sh` and `scripts/fuzz.sh`, which take the name of a test
or a time.

Only CI runs the tests on Windows and on ARM. The tests with PipeWire, JACK,
Bluetooth and rtpmidid run only on your machine: CI does not install those.

These are run by hand:

| Script | What it does | Needs |
|---|---|---|
| `scripts/windows-midi-test.sh` | runs HIDI on Windows and listens to it as another program does; CI runs it too | Windows 11 25H2, Git Bash |
| `go run ./scripts/mutate DIRECTORY` | puts small faults into the code, one at a time, and lists those no test of the package notices; minutes for a package | – |
| `scripts/clean.sh` | lists what killed tests and the fuzzing left on the disk, and with `--remove` removes it; with `--go-cache` also the build cache of Go, which all your Go projects share | – |
