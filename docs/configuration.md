# Configuration

HIDI keeps everything you can change in one directory:

| System | Directory |
|---|---|
| Linux | `~/.config/HIDI` (or under `$XDG_CONFIG_HOME`) |
| Windows | `%AppData%\HIDI` |

```
HIDI/
  settings.toml    how HIDI itself behaves
  profiles/
    factory/       the profiles HIDI comes with, one file for each; read-only
    user/          your own profiles, which come before the factory ones
```

What HIDI notes for itself is not in this directory: which files it wrote
there (`written.json`), which devices are turned off, what HIDI does with
their lights and which raw MIDI port you chose for them (`devices.json`),
which Virtual Raw MIDI port each instrument had last (`rawmidi.json`), and
how the window was left (`window.json`): its place, its size and whether it
was maximized, which instruments show their input and output, whether
"Auto select on activity" is off, and whether the warning about keyboards
treated as one was hidden. That is state, not something you set, and it stays
on the machine:

| System | Directory |
|---|---|
| Linux | `~/.local/state/HIDI` (or under `$XDG_STATE_HOME`) |
| Windows | `%LocalAppData%\HIDI` |

A directory named with `--config` that is not the usual one keeps its state
in a directory `.state` inside itself. HIDI keeps no list of the devices it
has met beyond what these files say of some: the settings offer the devices
seen since it started.

`hidi config` prints these places. The `--config DIR` option of the commands
that read the directory (`hidi`, `hidi run`, `gui`, `devices`, `profiles`
and `config`) names another directory, and `--config ""` uses no directory
at all: HIDI then runs with what it comes with.

On its first start HIDI creates the directory and fills it: the
settings with their defaults, and the profiles HIDI comes with in
`profiles/factory`. From then on the directory is what counts.
Where the factory profiles cannot be written, on a full disk for instance,
HIDI plays with those inside it.

- `profiles/factory` is HIDI's: every start makes it exactly what this HIDI
  comes with, so a newer HIDI brings its improved profiles along. The files
  are marked read-only. What you change there does not last.
- `profiles/user` is yours: HIDI never changes or removes a file there by
  itself. A profile of yours is used before a factory profile that fits a
  device as well, so the way to change how a device plays is a copy of its
  factory profile in `profiles/user`. "Customise" in the window makes that
  copy, and "Customise for specific device" makes one for a single
  product.
- A `HIDI` directory that HIDI 2 did not make, with something in it that
  HIDI 2 does not keep there, of another program with the same name for
  instance, is moved aside to `HIDI-old` (`HIDI-old_1`, `HIDI-old_2` and so
  on where that name is taken), and HIDI makes a new one. Nothing in it is
  removed, and HIDI logs where it went. The same goes for HIDI's own notes
  in `%LocalAppData%\HIDI` or `~/.local/state/HIDI`. A directory named with
  `--config` is never moved: HIDI leaves it untouched, says so and runs
  with what it comes with.

## Settings

`settings.toml` is read when HIDI starts. A setting that is left out keeps
its default, and an option given on the command line comes before the file.
A file with a mistake is not used: HIDI says what is wrong and runs with the
defaults.

The running HIDI holds the settings it goes by. They are the file's until
something else is handed to it:

- Everything here can also be changed in the window, on the sheet the gear
  opens. What is changed there is in use at once, without being written:
  the toggle, what is grabbed, which devices play, the MIDI ports, and the
  lights, down to a colour following its slider. The window says that it
  is not saved for as long as it differs from the file. Closing the window
  changes nothing; opened again, it shows what is in use.
- Saving on that sheet writes the file and does nothing else. Nothing is
  read back or applied again because of it.
- A file changed by hand is noticed within about two seconds, and what
  changed in it is taken over. A changed file with a mistake is reported
  and changes nothing.

`start_on` and `show_at_start` matter when HIDI starts, by their nature.

```toml
schema = 1

[input]
toggle = []
grab_keyboards = true
grab_gamepads = false
start_on = false
stay_off_after_lock = false
toggle_tap = true
learn_threshold = 50
hysteresis = 2
velocity_step = 16

[vknobs]
step_size = 8
turn_time = 1000
pointer_travel = 600
lock_pointer = true
anchor_pointer = false
right_button_releases = true

[devices]
mode = "blacklist"
list = []
by_model = []

[output]
local_midi = true
midi_2 = false
network_midi = false
network_connect = []
bluetooth_midi = false
serial_midi = false
serial_port = "/dev/serial0"
serial_baud = 0
serial_midi_2 = false
connect = []
raw_midi = false
raw_midi_ports = "automatic"
reset_pitch_bend = true
reset_controllers = false

[lights]
openrgb = false
address = ""

[lights.colours]
white = "#005500"
black = "#000055"
c = "#555500"
unbound = "#440000"
playing = "#ffffff"
external = "#ffffff"
command = "#ff00ff"
panic = "#ff0000"
learn = "#ffd000"
velocity = "#00e0ff"
vknob = "#ff9000"
other = "#003030"
passthrough = "#404040"
idle = "#181818"
pressed = "#ffffff"

[window]
show_at_start = true
fps = 0
background_fps = 60
scale = 100
check_updates = false
control_names = false
remember_place = true
```

| Setting | Meaning | Option |
|---|---|---|
| `input.toggle` | One toggle for every device: a key, or several to be pressed together, that turns HIDI off and on whatever the profiles say. Empty, as HIDI comes, leaves it to the profiles, each of which binds a key to `hidi_global_toggle`. The toggle of a device alone is always its profile's. | `--toggle` |
| `input.grab_keyboards` | Keep keyboards from typing while HIDI is on. A keyboard that has no toggle, by its profile or by the setting above, is left typing all the same: nothing on it could turn HIDI off again. HIDI says so in its log and on the instrument's card. | `--no-grab` |
| `input.grab_gamepads` | Also keep game controllers from other programs. | `--grab-gamepads` |
| `input.start_on` | Whether HIDI is on when it starts. | `--on`, `--off` |
| `input.stay_off_after_lock` | HIDI is off while you are away from your session: its screen is locked, another user has the screen, or the system sleeps. Coming back, it is on again if it was on, unless this keeps it off; a prompt of the User Account Control alone does not. See "Turning HIDI off and on" in the [guide](guide.md#turning-hidi-off-and-on). | |
| `input.toggle_tap` | Pass a toggle of one key through to the system when it is held: a tap toggles and is hidden, held longer the key does what it normally does. Off, the key toggles as it is pressed and is HIDI's alone. See below. | `--toggle-tap` |
| `input.learn_threshold` | How far an axis has to move to get through in learning mode, in hundredths of the longest way it can go from where it stood, 1 to 75; 50 as HIDI comes. See the `learn` command. | |
| `devices.mode` | How `devices.list` is read: with `"blacklist"` (shown as "all except selected") every keyboard and game controller plays except the listed ones, with `"whitelist"` ("only selected") only the listed ones do. | |
| `devices.list` | Names of devices, as HIDI shows them. Two devices of one name are treated alike. | |
| `devices.by_model` | The kinds of device, `"keyboard"` and `"gamepad"`, that HIDI remembers by their model rather than by the port they are plugged into: whether one is turned off by itself, what is done with its lights, and which raw MIDI port you chose for it. Such a device keeps that in any port, and every device of one model shares it: two keyboards of one model are turned off and on together. Empty as HIDI comes. | |
| `input.hysteresis` | The hysteresis of an axis that acts as a button, in hundredths of its travel, 0 to 100; 2 as HIDI comes. An axis that plays a note or runs a command has to pass its trigger point by half of this to count as pressed, and to come back behind the point by half of this to count as let go, so that an axis resting near the point does not trigger over and over. Neither goes past the ends of the travel: with the point at 50 % and a hysteresis of 100, the axis is pressed at its far end and let go at rest. 0 turns it off. | |
| `input.velocity_step` | How far `velocity_up` and `velocity_down` move the velocity, 1 to 127 ("Velocity step" in the window). The velocity goes along the values this far apart from the velocity the profile starts with, and stops at 127 and 1; the step back from either end goes to the value before, so the velocity of the profile is always reached again. With 16, as HIDI comes, and a profile at 64: 80, 96, 112, 127 up, and 48, 32, 16, 1 down. | |
| `vknobs.step_size` | How far a press of a stepping key moves a knob, in steps of a controller, 1 to 64; 8 as HIDI comes, a sixteenth of the way ("Step size" in the window). See "Virtual knobs". | |
| `vknobs.turn_time` | How long a turning key that is held takes to move a knob all the way, in milliseconds, 50 to 10000, at the same speed all the way; 1000 as HIDI comes ("Turn time"). Two keys that turn a knob opposite ways, held together, leave it where it is. | |
| `vknobs.pointer_travel` | How far the pointer moves to turn a knob all the way while a key grips it, in the counts of the mouse, 50 to 10000; 600 as HIDI comes. A finger across the whole of a touchpad counts as 600: at 1200 it turns a knob half the way. | |
| `vknobs.lock_pointer` | `true`, as HIDI comes, keeps the pointer where it is while it turns a knob: its movement goes to the knob alone. `false` lets it move on the screen as well. | |
| `vknobs.right_button_releases` | `true`, as HIDI comes, has a right click give the pointer back to the system while a virtual knob holds it: every knob the pointer moves is let go of, a key that grips grips again only at its next press, and a grip that toggles is off. The click itself goes neither to the system nor to an instrument. `false` leaves the right button to the mouse. See "Virtual knobs". | |
| `vknobs.anchor_pointer` | `true` keeps what the pointer moves a knob past an end while a key grips it: having gone 100 counts past the top, the pointer comes back those 100 before the knob turns down, as a slider stuck at its end would. `false`, as HIDI comes, turns the knob back at once, however far the pointer went past. A new grip starts afresh. | |
| `output.local_midi` | Create a MIDI device on this system for every instrument. `true` as HIDI comes. With `false`, instruments send only to the network, over Bluetooth and to the serial port. | |
| `output.midi_2` | Send MIDI 2.0 messages on these devices: controllers and pitch bend in full resolution. The system translates for applications without MIDI 2.0. On Linux it takes kernel 6.5 or newer, built with MIDI 2.0 support; without, HIDI logs a warning and uses MIDI 1.0. Network and Bluetooth MIDI always use MIDI 1.0. `false` as HIDI comes. See "MIDI 2.0" in the [guide](guide.md#midi-20). | |
| `output.network_midi` | Send to the network as RTP-MIDI (AppleMIDI). All instruments share one session and are told apart by their MIDI channels. There is no password: anyone on the network can connect. `false` as HIDI comes. See "Network MIDI" in the [guide](guide.md#network-midi). | |
| `output.network_connect` | Receivers HIDI connects to by itself, by host name or IP address, with an optional port (5004 without one): `["studio.local", "192.168.1.20:5004"]`. One that is not there is tried again every few seconds. Others can still connect to HIDI. | |
| `output.bluetooth_midi` | Act as a Bluetooth MIDI device, which phones, tablets and computers connect to. New ones can pair for three minutes after `hidi pair`, or a click on **Pair new device** in the settings. Linux only. `false` as HIDI comes. See "Bluetooth MIDI" in the [guide](guide.md#bluetooth-midi). | |
| `output.serial_midi` | Send to a serial port: to the MIDI input of a synthesizer, or to a microcontroller. All instruments share it and are told apart by their MIDI channels. Linux only. `false` as HIDI comes. See "Serial MIDI" in the [guide](guide.md#serial-midi). | |
| `output.serial_port` | The serial port, by its path. `"/dev/serial0"`, as HIDI comes, is the one on the pins of a Raspberry Pi; USB adapters and boards are in `/dev/serial/by-id`. One that is not there is tried again every two seconds. | |
| `output.serial_baud` | The speed of the serial port, from 9600 to 4000000 baud. `0`, as HIDI comes, chooses it: 31250 for MIDI 1.0, which a MIDI cable requires, and 1000000 for MIDI 2.0. | |
| `output.serial_midi_2` | Send MIDI 2.0 to the serial port. Only for a microcontroller whose firmware expects it, such as the one in `firmware/pico`. `false` as HIDI comes. | |
| `output.connect` | Existing MIDI ports every instrument also sends to. | `--connect` |
| `output.raw_midi` | Give every instrument a Virtual Raw MIDI port of its own too (made by the kernel module `snd-virmidi`), for programs such as Bitwig Studio that read raw MIDI devices only. Linux only. `false` as HIDI comes. | `--raw-midi` |
| `output.raw_midi_ports` | Who chooses which of those ports an instrument has. `"automatic"`, as HIDI comes: HIDI gives every instrument one, the same at every start, unless you chose another for it on its card in the window. `"manual"`: only the instruments you chose one for have one. | |
| `output.reset_pitch_bend` | Turning HIDI off puts the pitch bend back to no bend. `true` as HIDI comes. | |
| `output.reset_controllers` | Turning HIDI off puts every controller back to its rest. `false` as HIDI comes: a controller stays as it was last sent, and is not sent again on turning on while its axis is where it was. | |
| `lights.openrgb` | Light the keys of keyboards through an OpenRGB server. | `--openrgb` |
| `lights.address` | Where that server listens, as `"host:port"`. Empty, which is the default, means `127.0.0.1:6742`. | `--openrgb ADDRESS` |
| `lights.colours` | The colours of the keys, each as `"#rrggbb"`. See below. | |
| `window.show_at_start` | Open the window when HIDI starts; without it HIDI starts as an icon in the tray. | |
| `window.check_updates` | Let the window ask GitHub, once when it opens and once a day after, whether a newer HIDI has been released. The answer is shown in the lower right corner; a click opens the release. Nothing is installed, and the request says nothing but the version of HIDI that asks. Off unless turned on. | |
| `window.remember_place` | Open the window where it was last, at the size it had, and maximized if it was ("Remember window position and size"). On as HIDI comes; off, the window opens in the middle of the screen at its usual size, and its place is not noted. | |
| `window.control_names` | The window numbers the buttons and axes of game controllers from 0, in an order that is the same whenever a controller of that kind is plugged in. With this the names profiles use, such as `BTN_SOUTH`, stand beside the numbers. | |
| `window.fps` | The most the window is drawn per second; 0 sets no limit, and the window keeps to the monitor's refresh rate. The window offers none, 30, 60, 120, 144 and 240, and takes any number from 0 to 1000 typed beside "custom". | `hidi gui --fps` |
| `window.background_fps` | The same limit for while another window has the focus: 60 as HIDI comes; 0 sets none of its own. The window offers 10, 15, 30 and 60, and takes any number from 0 to 1000 typed beside "custom". | `hidi gui --background-fps` |
| `window.scale` | The size of everything the window draws, in hundredths of its ordinary size, 50 to 300; the window offers 85 to 200. | |

What a fresh HIDI does, then: Caps Lock, which the keyboard profile binds
to `hidi_global_toggle`, turns it off and on with a tap and does nothing else any
more, and HIDI starts turned off with its window open, so that the keyboard
types until it is asked to play.

`toggle_tap` is about a toggle of one key, wherever it comes from. A
toggle of several keys is pressed, and it does not apply.

A setting that only one system has, `grab_gamepads` for one, is shown on
the sheet of the other system too, greyed out and not to be changed there.

#### The colours of the lights

| Colour | What it lights |
|---|---|
| `white`, `black`, `c` | Keys that play a white key of a piano, a black one, and a C. |
| `unbound` | Keys that do nothing. |
| `playing` | A key whose note sounds because of this instrument, or a key that sends something else (a controller, a program change, a pitch bend) while it is held; a latching controller key while its controller is on. |
| `external` | A key whose note another program sent on the instrument's channel. |
| `command` | The keys that run commands, magenta as HIDI comes. They show state in three steps of brightness, of which this colour is the brightest; the chord key is dim until a chord is remembered. |
| `panic` | The panic key. |
| `learn` | The key of learning mode: dim while the mode is off; while it is on, it blinks between dim and this colour, together with HIDI's icon in the tray and in the window. Yellow as HIDI comes. |
| `velocity` | The keys that move the velocity, both alike: dim at velocity 1, this colour at 127, and in proportion between. Cyan as HIDI comes. |
| `vknob` | The keys of a virtual knob in the window. Orange as HIDI comes. On the keyboard a knob's keys light its X in red and its Y in green (a knob of one value in both, yellow), each dim at the bottom and bright at the top; a key that toggles a grip shows at a third of that while its grip is off. |
| `other` | Keys that send something else: a controller, a program change, a pitch bend. |
| `passthrough` | Keys that are left to the system. |
| `idle` | Every key while HIDI is off. |
| `pressed` | A key that is held while HIDI is off, or a key left to the system that is held while HIDI is on. |

The keys that change the MIDI channel take the colour of the channel, and a
note another program sends on another channel takes that channel's colour;
those sixteen colours are fixed.

#### One key that turns HIDI off and on

This is how HIDI comes: the keyboard profile says

```toml
[global]
KEY_CAPSLOCK = "hidi_global_toggle"
```

and the settings say

```toml
toggle = []
toggle_tap = true
```

Tap the key, pressed and let go within half a second, and HIDI turns off or
on. The key plays nothing, and the tap is hidden from the rest of the
system: Caps Lock does not switch capitals. Hold it longer and it does not
toggle; it is passed through to the system and does what it normally does.

With `toggle_tap = false` ("Toggle on tap only" off in the window) the key
turns HIDI off and on as it is pressed, and is HIDI's alone: the system never sees it, tapped or held, with HIDI on
or off.

Another key is another line in a profile of your own, and several keys
pressed together are written as a combination:
`"KEY_LEFTCTRL+KEY_LEFTSHIFT+KEY_LEFTALT" = "hidi_global_toggle"`. A profile
has one such line, in `[global]`, since the toggle has to work in every
layout and while HIDI is off. The window writes it there when you give a
key or a button that command, also in a profile that has no `[global]` yet,
such as the one for game controllers HIDI comes with.
`toggle = ["KEY_SCROLLLOCK"]` in the settings
names one toggle for every device instead, and the profiles' are then not
looked at. A combination is never kept from the system.

`hidi_device_toggle` is the same for one device alone: bound in `[global]`,
to a key or a combination of keys other than those of `hidi_global_toggle`,
it turns the device it is pressed on off and on, as the switch on its card
in the window does. A device that is off plays nothing and is given back to
the system; it plays only while HIDI is on and it is on, so turning HIDI off
and on leaves it as it was. A key of one does the same with `toggle_tap` as
that of HIDI's toggle, and both are kept from the system while the device
is off. Where both share a key, as Caps Lock and Ctrl+Caps Lock, the
combination comes first and is no tap of the key alone. Which devices are
off HIDI keeps in `devices.json` among its notes, by the name of the device,
its kind and the port it is plugged into: the same keyboard in another port
is another device, unless `devices.by_model` names its kind.

The key is kept from the system only where keyboards are grabbed
(`grab_keyboards`, as HIDI comes); otherwise the keyboard is the system's,
and so is the key. On Windows a key is hidden whichever keyboard it is
pressed on.

Linux cannot keep one key of a keyboard from the system: a keyboard is
grabbed whole or not at all. So to hide the toggle while HIDI is off, HIDI
keeps the keyboard grabbed then as well, and types every key but the
toggle again on a keyboard of its own, named after yours with "(through
HIDI)". Everything you type then passes through HIDI for as long as it
runs. If HIDI were ever to hang, the keyboard would do nothing until HIDI
is ended from elsewhere; when HIDI ends or is killed, the keyboard is yours
again at once. It needs write access to `/dev/uinput`, which the udev rule
that comes with HIDI gives; without it the keyboard is the system's while
HIDI is off, toggle key and all, and HIDI says so in its log. A part of a
keyboard that has a wheel or a pointer stays with the system and is not
held.

# Profile files

A profile describes one instrument: which devices it applies to, the state it
starts in, and what each control does. Profiles are [TOML](https://toml.io)
files.

HIDI comes with two profiles, one for keyboards and one for game
controllers of every kind, so a device works without any configuration.
They are the files in `profiles/factory`, and the best starting point for
your own. Neither is written for one product: what the profile for game
controllers does not name plays by a rule (see `[generate]` below), so a
pad of ten buttons and a stick of forty are both instruments from the
start.

Profiles written for single products are kept as examples in
[`docs/examples/profiles`](examples/profiles): a PS4 controller with its
touchpad, the two halves of a Saitek X-56, the Steam Controller. Copy one
into `profiles/user` to use it.

HIDI checks a profile completely when it loads it and reports every problem it
finds at once.

## Where your profiles live

HIDI reads every `.toml` file in `profiles/factory` and in `profiles/user`.
The first are HIDI's and kept as they come; the second are yours.

```
hidi profiles            list the profiles, with their kind, and check the files
```

To change what a device plays, copy its factory profile into `profiles/user`
and change the copy; "Customise" beside a factory profile in the window does
the copying and opens the copy. That copy is for every device of the kind,
as the factory profile is.

For one device to play differently from the others of its kind, it needs a
profile that names it. On the page of a profile in the window, "Customise
for specific device" unfolds the devices that are playing with that
profile. A click on one makes a profile of yours that is the one shown,
named after the device, for that product alone:

```toml
[match]
type = "gamepad"
vendor = 0x231d
product = 0x0200
```

The device plays with it from then on, and every other device stays with
what it had. Two devices of the same product share the profile.

A profile of yours can be switched off without removing it, with the switch
beside it in the window or by writing

```toml
enabled = false
```

at the top of the file. The device then plays by its factory profile again.
"Delete" beside it removes the file, after asking.

On the page of a profile, "not saved" means that what is shown differs from
the file: a change that is taken back by hand, a key dragged away and back
for one, leaves nothing to save. "Revert" puts the page back to what the
file says and forgets the steps that could be undone.

The `--profiles DIR` option reads profiles from another directory instead of
HIDI's own. Those are used beside the profiles inside HIDI, not in place of
them, and win over them. `hidi profiles --export --profiles DIR` writes the
profiles HIDI comes with into such a directory.

When several profiles select a device, the one that describes it most closely
wins: a profile for one product beats one for all keyboards. Between two that
are equally close, yours wins over a factory profile, and of two of the same
kind the file that sorts later by name.

### Changes apply while HIDI runs

A running HIDI notices within about two seconds when a file in the directory
is added, changed or removed, and loads the profiles again.

- An instrument whose profile did not change keeps playing undisturbed.
- An instrument whose profile changed releases its notes and continues with
  the new profile. Its MIDI device stays, so connections in other programs
  survive. It starts again from the profile's defaults.
- A device that had no profile becomes an instrument when one appears, and an
  instrument whose profile was removed stops.

A file with a mistake is not used, and HIDI logs what is wrong with it and
where. Until it is fixed, the device falls back to the next best profile,
if there is one. `hidi profiles` shows the same report and exits
with status 1, which makes it usable as a check.

## Example

```toml
schema = 1
name = "My keyboard"

[match]
type = "keyboard"

[defaults]
channel = 1
velocity = 100
layout = "Piano"

[global]
KEY_CAPSLOCK = "hidi_global_toggle"

[[layout]]
name = "Piano"

[layout.bindings]
KEY_F1 = "octave_down"
KEY_F2 = "octave_up"
"KEY_LEFTSHIFT+KEY_F1" = "transpose_down"
KEY_ESC = "panic"
KEY_Z = "C1"
KEY_S = "C#1"
KEY_X = "D1"
KEY_SPACE = { cc = 64 }
```

## Top level

| Setting | Meaning |
|---|---|
| `schema` | Required. The version of this format the file is written for: `1`. A file written for another version is not read; one of a later version says to update HIDI. |
| `name` | A name for the profile, shown in logs and the user interface. |
| `enabled` | `false` switches a profile of your own off: HIDI reads it and does not use it. Left out, the profile is used. A factory profile is always used. |

## `[match]`: which devices use the profile

Every setting is optional. A device must agree with all the settings that are
present. When several profiles fit a device, the one with the most settings
wins, so a profile for one specific model takes precedence over a general one.

| Setting | Meaning |
|---|---|
| `type` | `"keyboard"`, `"gamepad"` or `"mouse"`. |
| `bus`, `vendor`, `product`, `version` | The hardware identifiers the device reports, usually written in hexadecimal, such as `vendor = 0x054c`. |
| `serial` | The serial number of one particular device. Many devices, keyboards especially, do not report one. |

## `[defaults]`: the starting state

These are also the values the reset combinations return to.

| Setting | Default | Meaning |
|---|---|---|
| `octave` | `0` | Octave shift applied to every note, from -10 to 10. |
| `transpose` | `0` | Shift in semitones, from -127 to 127. |
| `channel` | `1` | MIDI channel, from 1 to 16. |
| `velocity` | `100` | Note velocity, from 1 to 127. |
| `layout` | the first layout | Name of the layout selected at start. |
| `axis_on_change` | `"keep"` | What happens to a controller when a change of channel or layout takes its axis away. See below. |
| `axis_rate` | `120` | How many positions a second an axis passes on, from 1 to 1000; `0` passes every one. |
| `axis_threshold` | `0.01` | How far a resting axis has to move before it counts as moved, as a fraction of its travel, from 0 to 0.5; `0` passes everything. See below. |
| `deadzone` | `0` | The dead zone of every axis in the profile that names none of its own, bound by a line or by the `[generate]` rule: the fraction of travel next to the rest position that is ignored, from 0 to below 1. |

Axes when the channel or layout changes: pitch bend, and a controller driven
by an axis marked `centered`, always return to rest, so that nothing stays
bent on the channel you left. For an axis that stays where you put it, such as
a throttle lever driving volume, you choose:

| `axis_on_change` | The controller on the old channel |
|---|---|
| `keep` | keeps its value, so a volume does not jump to zero |
| `rest` | returns to zero, so nothing is left behind |

`axis_rate` thins out the positions of sticks, triggers and levers, which can
report a thousand times a second. The last position always arrives. Keys are
never delayed.

Whatever the rate, HIDI sends no more than a MIDI 1.0 connection carries,
which is about a thousand controller messages a second. One axis with
`axis_rate = 0` may use all of it. When several axes together have more to
say than that, each gets the same number of updates, and so do virtual
knobs that turn or glide. Notes go first and never wait. Every instrument
has a connection to itself, except that instruments sending to the same
existing port share its one. With the default of 120 a controller with six
axes is far below the limit.

`axis_threshold` keeps a lever that is left alone quiet. Few axes report one
steady position at rest: they waver between two neighbouring ones, and each
waver would be sent as a controller message, without end. So HIDI takes the
position an axis is at as its rest position and ignores what stays within
the threshold of it. Once the axis is further away than that it is moving,
and every position is passed on in full detail, small steps included. When
it has stayed in one place for a quarter of a second, that place is its new
rest position. A slow movement is not lost: it leaves the rest position
behind like a fast one. The two ends of the travel always arrive. Raise the
value for a worn lever that wanders more; `0` turns this off.

## `[generate]`: the controls the profile does not name

A game controller can have a dozen controls or a hundred, under names that
differ from one to the next. A profile does not have to list them:

```toml
[generate]
notes = "C1"        # button n plays the n-th note from C1
controllers = 16    # axis n sends the n-th controller from 16
```

Either setting can be left out. With them, every button and axis of a
device that has no line gets a part by its number:

- The numbers are the ones the window shows controls by: the buttons of the
  device in the order of their codes, counted from 0, and the axes
  likewise. They depend on nothing but what the device has, so the same
  device is the same instrument every time.
- The directions of a hat are buttons, after the last button: two for each
  of its axes.
- Controllers that mean something of their own are stepped over: 0 and 6,
  32 to 69, 96 to 101, and 120 to 127. From 16 that is room for sixty axes.
- In each layout, a control is filled in if it has no line in that layout
  and is not the toggle in `[global]`. A line for one half of an axis counts
  as a line; a combination that ends in the control does not, so the
  control alone keeps its part.
- Only the main part of a device is filled in, not a touchpad or motion
  sensors, which would send all the time. Name those to use them.
- A device that cannot say what it has gets what the profile names and
  nothing more. Every controller on Linux and on Windows can.

A control that should stay silent says so:

```toml
BTN_TL = "nothing"
```

The factory profile for game controllers is this rule and one line, the
pitch bend on the stick. Every button and every direction of a hat plays a
note, and every other axis sends a controller.

## Layouts and `[global]`

A profile has one or more `[[layout]]` sections. Each has a `name` and a
`[layout.bindings]` table. One layout is selected at a time, and the
`layout_next` and `layout_previous` commands switch between them.

Every layout has all of its bindings, commands included: a key can change
the octave in one layout and play a note in another, and each layout that
should lead to the next says so itself. A key holds on to what it did when
it was pressed: the key that changes the layout does nothing in the new
layout when it is let go of, whatever it does there, and a note held while
the layout changes ends when its key is let go of. The window gives a new
layout the commands of the one it is made from, and the keys that one
leaves to the system or keeps silent; they can be changed apart from then
on.

`[global]` holds the bindings of `hidi_global_toggle` and
`hidi_device_toggle`, one of each at most, which turn HIDI and the device
off and on the same way in every layout and while they are off. Nothing else
may stand there.

## Bindings

A binding is one line: the control on the left, what it does on the right.

### Naming the control

Controls use the Linux input event names on every platform: `KEY_A`,
`BTN_SOUTH`, `ABS_X`. The names describe positions on the device, not the
characters printed on it, so `KEY_Q` is the key to the right of Tab whatever
your keyboard layout is. A control without a name is written with its number,
such as `KEY_0x2f5`.

The name can be extended. A name containing anything but letters, digits and
underscores must be put in quotes.

| Form | Meaning |
|---|---|
| `KEY_A` | The control itself. |
| `"KEY_LEFTSHIFT+KEY_A"` | A combination: `KEY_A` while `KEY_LEFTSHIFT` is held. Any number of keys can be required, and the buttons of a game controller combine the same way, `"BTN_TL+BTN_SOUTH"`. When several bindings fit, the one requiring the most held keys is used. A combination cannot be `"passthrough"`. |
| `"ABS_Y+"`, `"ABS_Y-"` | The upper or lower half of an axis, starting from its middle. This lets the two directions of a stick or a hat do different things. |
| `"Touchpad:ABS_X"` | A control on a named part of a device that has several, such as the touchpad of a game controller. Hardware that is also a keyboard, such as a VKB stick that types, is two devices, a game controller and a keyboard, on Linux as on Windows; their keys are not parts. |

### What it does

The short forms cover the common cases:

```toml
KEY_Z = "C1"            # play a note, by name
KEY_X = 38              # play a note, by number
KEY_F2 = "octave_up"    # run a command
KEY_SPACE = "passthrough"   # leave the key to the system
KEY_F7 = "nothing"      # do nothing
```

**`"nothing"`** makes a control do nothing where something else would give
it a part: in a profile with a `[generate]` rule. A control without any
line does nothing in a profile that has no such rule.

**`"passthrough"`** leaves a key to the rest of the system. It plays nothing,
and it types what it always types, also while HIDI is on and the other keys
of the keyboard do not. That is for the keys the program you play into
needs: the space bar that starts and stops a recording, for one. Only a key
of the main part of a device, pressed alone, can be passed through, and
which keys are follows the layout that is selected.

On Windows, which cannot tell keyboards apart while HIDI holds them, every
key plays on the keyboard typed on last, and a key gets through when the
layout of that keyboard passes it. On Linux HIDI types the key
again on a keyboard of its own, which needs access to `/dev/uinput` (the
udev rule that comes with HIDI gives it); without that access the key does
nothing while HIDI is on, and HIDI says so in its log.

Note names are a letter, an optional `#` or `b`, and an octave from -2 to 8.
Middle C (note 60) is `C3`.

The long form is a table with exactly one of these settings:

| Setting | Meaning |
|---|---|
| `note = "C1"` | Play a note while the control is pressed. Optional `velocity` (1 to 127) fixes the velocity of this note. Optional `touch = true` takes the velocity from how fast the control is pressed; see below. |
| `cc = 64` | Send a controller, 0 to 127. An axis sends its position. A key sends 127 while held and 0 when released; see `latch`, `value` and `glide` below. |
| `pitch_bend = true` | Bend the pitch. A centered axis bends both ways. Anything else bends one way; write `"down"` instead of `true` to bend down. See `glide` below. |
| `vknob = "cutoff"` | Move a virtual knob of the profile; see "Virtual knobs" below. |
| `program = 5` | Send a program change, 0 to 127, when the control is pressed. |
| `command = "panic"` | Run a command; the same as the short form. |

**`touch = true`** on a note makes it louder the faster its control is
pressed. HIDI takes the time the control needs from its rest position to the
point where the note triggers, halfway: 4 ms or less plays at full velocity,
160 ms or more at the lowest, and in between the velocity falls evenly with
each doubling of the time. It is for controls that report how far or how
hard they are pressed: the trigger of a game controller, an analog key, a
pad.

```toml
ABS_RZ = { note = "C1", touch = true }
```

A control that is only on or off has no such time; with `touch` it plays as
without. How finely the time is measured depends on how often the axis is
passed on: with the default `axis_rate` of 120 the steps are about 8 ms, and
`axis_rate = 0` passes on everything the device reports. A note never waits
for the controllers of other axes.

The table can have these options beside:

| Option | Meaning |
|---|---|
| `channel` | Always plays on this channel, 1 to 16, whatever channel the instrument is on; the channel commands leave it alone. "Channel" of a control in the window: the instrument's, or a fixed one. |
| `channel_offset` | Instead of `channel`: added to the current channel, 0 to 15, wrapping around after channel 16. It lets one layout play several channels that move together with the channel commands. It is set in the file; the window keeps it until a fixed channel takes its place. |
| `centered` | Set to `true` for an axis that rests in the middle of its travel, such as a stick. The dead zone is then placed around the middle, pitch bend treats the middle as no bend and bends both ways from there, and a controller counts 64 as its rest, to which it returns when a change of channel or layout takes the axis away. Without a dead zone a controller sends the same values either way. Not needed with the `+` and `-` forms. |
| `invert` | Set to `true` to reverse the direction of the control. |
| `deadzone` | The fraction of travel next to the rest position to ignore, from 0 up to 1, for this binding alone. Left out, the axis has the dead zone of the profile (`deadzone` in `[defaults]`). |
| `threshold` | For a note, a program change or a command on an axis: how far the axis has to move for it to trigger, from above 0 to below 1; half of the way unless set. Of the half, for the `+` and `-` forms, and of what is left after the dead zone. The hysteresis of the settings is laid around this point. |

A controller and a pitch bend have these too:

| Option | Meaning |
|---|---|
| `name` | A name for the controller or the pitch bend an axis sends, up to 32 characters of your own, such as `{ cc = 16, name = "Filter" }`. It is only shown: behind the axis on its page, and on the card of the instrument below what the axis sends. Only for axes and their halves. |
| `glide` | How long a move to a new value takes, such as `"120ms"` or `"1.5s"`, up to 10 seconds: the value eases there instead of going at once, most of the way in the first part of the time and arriving at its end, and follows a moving control a little behind without going past it. A key that bends the pitch bends over that time, and back over it when let go; on an axis it smooths the movement. |
| `latch` | For a key that sends a controller: `true` makes it a switch. A tap sends 127 (or `value`), the next tap 0, and letting go does nothing. A sustain pedal from a key: `KEY_SPACE = { cc = 64, latch = true }`. A change of channel or layout switches a latched controller off. |
| `value` | For a key that sends a controller: what it sends while held, or latched, 1 to 127, instead of 127. |

Notes and commands work on axes too: they trigger when the axis passes half of
its travel, or the point `threshold` names:

```toml
ABS_Z = { note = "C3", threshold = 0.2 }                # a trigger as a pad
"ABS_X+" = { command = "octave_up", threshold = 0.8 }   # a stick pushed far right
```

The two halves of an axis can each send a controller of their own, which
is how a stick that springs back to the middle sends 0 at rest and not 64:

```toml
"ABS_RX+" = { cc = 20 }
"ABS_RX-" = { cc = 21 }
```

"Split into two halves" on the page of a profile in the window writes
that.

### Virtual knobs

A virtual knob, or knob for short, is a controller or the pitch bend that
HIDI keeps for the instrument and keys move: a filter cutoff or a modulation for a keyboard
that has no knob or wheel of its own. The profile describes each knob once,
under `[vknobs]`, and its keys name it.

```toml
[vknobs.cutoff]
name = "Filter"          # shown behind its own name: cutoff: "Filter"
cc = 74                  # or pitch_bend = true
starts_at = 64           # where it starts and rests, 0 to 127
on_release = "returns"   # back to rest when the last key is released
glide = "150ms"          # how long a move takes

[vknobs.expression]
cc = 11

[vknobs.pad]             # an XY knob: two values that move together
x = { pitch_bend = true, on_release = "returns", glide = "50ms" }
y = { cc = 1, output = "endless" }

[vknobs.xy]              # an XY pad: a touchpad places it where the finger is
x = { cc = 20 }
y = { cc = 21 }
pointer_input = "absolute"

[[layout]]
name = "Piano"

[layout.bindings]
KEY_F2 = { vknob = "cutoff", step = "down" }
KEY_F3 = { vknob = "cutoff", step = "up" }
KEY_F4 = { vknob = "cutoff", set = 127 }
KEY_F5 = { vknob = "expression", turn = "up" }
KEY_F6 = { vknob = "expression", turn = "down" }
KEY_LEFT = { vknob = "pad", turn = "left" }
KEY_UP = { vknob = "pad", turn = "up" }
KEY_F7 = { vknob = "cutoff" }                    # the pointer turns it while held
KEY_F8 = { vknob = "xy", grip = "toggle" }       # from one press to the next
```

A knob has these settings, named as the profile page of the window names
them:

| Setting | Meaning |
|---|---|
| `cc`, `pitch_bend` | What it sends: a controller, 0 to 127, or the pitch bend (`pitch_bend = true`). |
| `channel` | Always sends on this channel, 1 to 16, whatever channel the instrument is on, as for a binding. |
| `channel_offset` | Instead of `channel`: added to the current channel, as for a binding. |
| `starts_at` | Where a controller starts, and where it rests, 0 to 127; 0 unless set. A pitch bend starts and rests in the middle, which is no bend. |
| `centered` | `true` starts and rests a controller in the middle, at 64. |
| `on_release` | What happens on release, when the last key that holds the knob is let go or its grip ends (a toggled grip turned off, the right button, a finger lifted from a touchpad that places the knob): `"stays"`, the knob stays where it is, or `"returns"`, it goes back to its rest. `"stays"` unless set. |
| `glide` | How long a move takes, such as `"150ms"`: the value eases there instead of going at once, as a `glide` above does; pushed on past its end, the knob is there that long after it got to the end. A held key that turns the knob moves the value smoothly, a little behind. |
| `output` | `"absolute"`, the knob sends where it stands, or `"endless"`: it sends how far it turned, as an endless encoder does. See below. |
| `pointer_input` | How the pointer moves the knob while a key grips it ("pointer input type" in the window): `"relative"`, as HIDI comes, the mouse and a finger moving on a touchpad turn it; or `"absolute"`, a touchpad places it where the finger is, and a mouse does not move it. `"absolute"` is for an XY knob whose values are not endless, and needs a touchpad that tells where the finger is; see below. Written for the knob as a whole. |
| `encoding` | For `output = "endless"`: how a turn is written, `"offset"` (64 and the change: 65 is one step up, 63 one down), `"twos"` (two's complement: 1 up, 127 down) or `"signed"` (1 up, 65 down). `"offset"` unless set. |

Beside these a knob can have a `name`, up to 32 characters of your own,
which is only shown: behind the knob's own, `cutoff: "Filter"`, and on the
card of the instrument below what the knob sends. The keys of
the profile name the knob as its table does, so that a change of `name`
never touches them. The knobs are listed in the order they have in the
file, which means nothing else.

An XY knob writes `x` and `y` as tables with these settings each: each
value sends, starts, lets go and glides as it says, and one may be endless
beside one that is not. `on_release`, `glide`, `output` and `encoding` written
for the knob as a whole are those of both values, unless a value says
otherwise; an endless value takes no `on_release` or `glide` from the knob,
as it has no place to rest at and turns without a glide. A knob with an endless value is not set to a value by a key.

A key of a knob does one of these:

| Binding | What the key does |
|---|---|
| `{ vknob = "cutoff", step = "up" }` | Each press moves the knob a step: 8 steps of a controller unless the settings say otherwise (`vknobs.step_size`). Holding the key does nothing more. `"down"` moves it the other way; an XY knob has `"up"` and `"down"` for Y and `"left"` and `"right"` for X. A knob stops at its ends. |
| `{ vknob = "cutoff", turn = "up" }` | The knob moves while the key is held, at the same speed all the way (`vknobs.turn_time`). A short tap barely moves it; `step` is for that. A key that turns the knob the other way, held at the same time, cancels it out. The directions are those of `step`. |
| `{ vknob = "cutoff", set = 0 }` | The knob goes to a value when the key is pressed: 0 to 127 for a controller, -8192 to 8191 for a pitch bend, one number for both values of an XY knob or `[x, y]`. |
| `{ vknob = "cutoff" }` | Grips the knob for the pointer: while the key is down, moving the mouse or a finger on the touchpad up raises it, and down lowers it; an XY knob follows every way, right and up raising X and Y. A knob with `pointer_input = "absolute"` goes where the finger is on a touchpad instead, as on a pad. See below. |
| `{ vknob = "cutoff", grip = "toggle" }` | Grips the knob from one press to the next: the first press grips it, the next lets go of it. `grip = "while_held"` is the same as no `grip`: while held. |

A key may say `on_release` and `glide` for itself, in place of the knob's:
one key can set a knob and spring it back (`on_release = "returns"`), another
leave it. `glide = "0s"` makes a key's moves immediate on a knob that
glides.

A knob belongs to the profile, not to a layout: it stays where it was put
when the layout changes. When the channel changes, a knob that was moved
says where it is on the new channel, and a knob that bends the pitch first
returns the bend of the old channel to rest. Turning HIDI off keeps the
knobs where they are, unless the settings return the pitch bend or the
controllers to rest (`reset_pitch_bend`, `reset_controllers`): those knobs
are back at rest then. A change of the profile, in the window or in its
file, leaves every knob and controller the profile still sends where it
stands, and sends nothing for it; one it no longer sends goes back to
rest, and a knob that sends another controller now starts where that one
stood, or, if HIDI never sent it, at its start.

**The pointer** turns the knobs that keys grip, on every instrument that
has one gripped: a key on the keyboard and a hand on the mouse or the
touchpad, as a knob is turned. Every mouse and touchpad turns them, whether
it is an instrument or not; several gripped knobs turn together. How far
the pointer moves for the whole travel is `vknobs.pointer_travel` in the settings,
and the pointer stays where it is meanwhile unless `vknobs.lock_pointer` is
`false`. A knob turned past an end turns back at once, or, with
`vknobs.anchor_pointer`, once the pointer has come back as far. A finger
that is put down on a touchpad turns nothing until it moves. The wheel
turns nothing.

The movement is what the mice report, in their own counts: on Linux as
evdev has it, on Windows through Raw Input. Neither the system's
acceleration of the pointer, nor the scaling of the display, nor the
edges of the screen change it. On Windows a held pointer is confined to
the pixel it is on.

**A touchpad is an XY pad** for a knob with `pointer_input = "absolute"` that a
key grips: the finger puts the knob where it is on the touchpad, X from 0
at the left edge to 127 at the right and Y from 0 at the bottom to 127 at
the top (a thin strip along each edge counts as the edge, which a finger
hardly reaches otherwise). Lifting the finger is a release: the knob stays
there, or returns to rest where the knob or the gripping key says
`on_release = "returns"`. A mouse does not move such a knob, nor does a
touchpad that only moves the pointer: without a touchpad that tells where
the finger is, nothing moves it, and the page of the profile says "no
supported devices detected".
Where the finger is, Linux tells of most touchpads, and Windows of
precision touchpads, which most laptops of the last years have.

**Which devices are taken.** While only knobs that a touchpad places are
gripped, on Linux only the touchpads are taken from the system, and every
mouse stays the system's. On Windows the pointer is one for every mouse
and touchpad, and all of them are held together.

**The right button gives the pointer back.** A right click while a knob
holds the pointer lets go of every knob the pointer moves: a key that
grips grips again only at its next press, a grip that toggles is off, and
each knob does what it does on release. The click itself goes nowhere: on
Linux the mouse stays taken until the button is up, on Windows a
low-level mouse hook keeps the press and the release from the system.
Only the right button does this, of a mouse or of a touchpad that has
one; on Linux the click of a clickpad's right corner is the touchpad's
left button, and taps on a touchpad are left clicks. `vknobs.right_button_releases
= false` turns this off. Turning HIDI off, by any means, lets go of
everything as ever.

On Linux the mouse is held by taking it from the system for as long as a
knob is gripped, once none of its buttons is down. On Windows the pointer
is followed only while a knob is gripped, through Raw Input, and held by
confining it to the pixel it is on.

**A keyboard and a mouse in one.** Some hardware is both in a single device
on Linux: wireless keyboards with a touchpad, such as Logitech's K400, and
some wireless mice. Linux gives such a device to one program whole or not
at all, so while HIDI holds the keyboard, it passes the movement, the
wheels and the buttons on through a mouse of its own, named after yours
with "pointer (through HIDI)". The pointer thus works while the keyboard
plays, but for mouse buttons the selected layout binds, and turns knobs
like any other. That needs write access to `/dev/uinput`, which the udev
rule that comes with HIDI gives; without it HIDI does not take the device
from the system at all, so the keyboard goes on typing while it plays, and
the log says so. Windows keeps keyboards and mice apart by itself.

**Seeing a knob.** On the card a controller that a knob sends is lettered
in yellow, with a small dial in front of its name and a line at its level;
the two values of an XY knob are marked X and Y. A knob's keys are lit in
red for X and green for Y, the brighter the further each is turned; a
key that toggles a grip is at a third of that while its grip is off. While a
key holds a knob, HIDI's icon in the tray shows its value in a bar over
its keys, and the icon is as before as soon as no key holds a knob. The
knobs of one value take the white keys from the left, in the order they
were taken hold of, in yellow; a fourth held at once is not shown. The
first XY knob held takes the black keys, X in red on the left and Y in
blue on the right; another one is not shown. The icon at the top of
HIDI's window shows the same. A knob keeps its bar while
it is held. A controller fills its bar from the bottom, a pitch bend from
the middle up or down, and a line marks the value, so that the bottom
and the middle show too.

**On the page of a profile** in the window, a control that is chosen has a
row of the profile's knobs: clicking one binds the control to it, and "New
virtual knob" makes one, on the first controller the profile does not send
yet, and binds the control to that. A control bound to a knob has its "control
type": with the pointer (it grips it, "while held" or "toggle"), stepping
it one way, turning it one way, or setting it to a value, which is typed or
stepped beside. Below the
controls, "Virtual Knobs" lists every knob with, for each of its values,
what it sends, where it starts, whether it is absolute or endless and how
an endless one writes its turns (the pointer resting on a choice says
what it does), whether it stays or returns on release and its glide; and
for the knob its "pointer input type": "relative" or "absolute"
(`pointer_input`), with "no supported
devices detected" while no touchpad that tells where the finger is is
connected; then where it stands now, and the controls it is controlled
by, layout by layout, lit while held. Where it stands now is what the
device the page is for says, or the first that plays with the profile,
which plays with it as the page shows it, saved or not: the bar and the
number are what the knob last sent, and the white line marks where the
page has it start. With no such device, the bar is empty and the number
is where the knob starts. A knob that changes takes its controls along: a
value they set stays where it was on the knob's travel, a way of stepping
or turning the knob no longer has becomes one it has, and the controls of
an endless knob lose their own `on_release` and `glide`. "Remove" takes a
knob out together with the lines that bind controls to it. "Rename" gives
it a `name`, and the arrows beside move it up and down among the knobs:
neither changes what any control does. `on_release` and `glide` of a key of
its own are changed in the file; the page keeps them as they are when the
key is changed otherwise.
A knob whose `x` and `y` are written as tables of their own
(`[vknobs.pad.x]`), or that a control of another part of the device moves,
is changed in the file too.

**An endless knob** (`output = "endless"`) sends how far it turned rather
than where it stands, as the "relative" controller modes of many programs
expect: a parameter changed in the program with the mouse then never jumps
when the knob turns. Such a knob has no ends and nothing to rest at, so its
keys grip, step or turn it, without a glide, and none sets it to a value. Its controller is not
shown on the card, since it has no place to show.

### Commands

| Command | Effect |
|---|---|
| `octave_up`, `octave_down` | Shift all notes by an octave. |
| `transpose_up`, `transpose_down` | Shift all notes by a semitone. |
| `channel_up`, `channel_down` | Change the MIDI channel. |
| `layout_next`, `layout_previous` | Switch to the next or the previous layout, up to the last and the first. |
| `velocity_up`, `velocity_down` | Change the velocity of the notes that name none of their own, by the step of the settings (`input.velocity_step`). Pressed together, back to the profile's velocity. |
| `panic` | Silence everything on every channel the instrument has played on. |
| `chord` | Remember a chord, or forget it. See below. |
| `learn` | Turn learning mode on, or off: axes stand still until they are moved far. See below. |
| `hidi_global_toggle` | Turn HIDI off and on, for all instruments. One for a profile, in `[global]`, on a key or on several pressed together. See "One key that turns HIDI off and on". |
| `hidi_device_toggle` | Turn the device it is pressed on off and on by itself. One for a profile, in `[global]`, on other keys than `hidi_global_toggle`. |

Holding both commands of an up/down pair at once resets that value to its
default.

The − and + on an instrument's card in the window run the first five pairs
of these commands.

**`chord`** turns one key into a chord. Hold two or more notes and press the
command: HIDI remembers how far the notes are above the lowest of them, and
from then on every note you play sounds together with notes that far above
it. Hold C, E and G, press the command, and every key plays a major chord.
Press the command with fewer than two notes held to forget the chord. The
chord stays through `panic` and through turning HIDI off and on; it is
forgotten when the profile is loaded again.

**`learn`** turns learning mode on, and off again. The mode is for teaching
a program which controller or note to listen to ("MIDI learn"). Such a
program takes the first one it hears, and a game controller has many axes
that are touched by accident or do not rest quite still: a change of one
step is enough to be taken.

Learning mode is one for all instruments. When it begins, every axis is
taken to stand where it stands, and everything it does stays exactly there
until the axis has moved by half of its way (`learn_threshold` in the
settings): the controller or the pitch bend it drives, and the note, program
change or command it plays as a button. Beyond that it acts on where it is,
so the program hears just the one you mean. Back within that distance it
acts on the place it stood at again. When the mode ends, every axis that was
held back acts on where it really is.

How far that is:

- The way is measured on what the device reports, before the dead zone.
- It is a share of the longest way the axis can go from where it stood. From
  the middle of a stick that is the way to either end, whether or not the
  profile says the stick is `centered`; from the rest of a trigger, a pedal
  or a throttle, all of its way. An axis that stood near one end is measured
  against the way to the other, so a tremble there does not get through.
- An axis split into two halves (`ABS_X-`, `ABS_X+`) is measured on each
  half, from the middle to its end.
- An axis that first says anything during the mode, or after HIDI was turned
  off and on in it, only says where it stands and does nothing until it is
  moved.
- An axis held back does only what it did: when a modifier key, a layout or
  a channel gives it another controller or note, it lets go of the old one
  and waits until it is moved before it touches the new one.

Keys are never held back, also keys that send a controller.

The mode is also turned on and off with the small switch at the top of the
window and from the menu of the icon in the tray, which blinks between green
and yellow while HIDI is on and learning. The keyboard profile that comes
with HIDI has the command on F10.

## What happens while you play

- A note always ends correctly. Changing octave, transposition, channel or
  layout while holding keys does not leave notes hanging.
- Several controls can play the same note. Each press is heard: a note
  that sounds already is ended and started again. It ends when the last
  control holding it is let go.
- When you change channel or layout, pitch bend and the controllers driven by
  keys and centered axes return to rest on the old channel, so nothing is left
  bent or modulated. An axis that is not centered, such as a throttle lever,
  keeps the value it had.
- When HIDI is turned off, every note is released and the pitch bend
  returns to rest; controllers stay as they were last sent. The settings
  `reset_pitch_bend` and `reset_controllers` say otherwise.
- When a device is unplugged, its profile changes or HIDI ends, every note
  is released and every controller and pitch bend returns to rest.
