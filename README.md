<p align="center">
  <img src="docs/hidi-logo.png" alt="HIDI logo" width="320">
</p>

# HIDI

HIDI turns computer keyboards and game controllers into MIDI instruments.
Play notes on the letter keys, bend pitch with a stick, send control changes
from a throttle: every input device becomes a MIDI device of its own that a
DAW or a synthesizer can listen to.

It runs on Linux and on Windows 11, with a window and an icon in the tray,
or in a terminal on a machine without a screen. On Windows it rests on
Windows MIDI Services, which Microsoft still has in preview; see
[Windows](#windows).

[![Latest release](https://img.shields.io/github/v/release/gethiox/HIDI)](https://github.com/gethiox/HIDI/releases/latest)
![Platforms](https://img.shields.io/badge/platform-Linux%20%7C%20Windows%2011-blue)
![Go version](https://img.shields.io/github/go-mod/go-version/gethiox/HIDI)
[![License](https://img.shields.io/github/license/gethiox/HIDI)](LICENSE)

**[Download HIDI](https://github.com/gethiox/HIDI/releases/latest)** ·
[Installing](#installing) ·
[Configuration reference](docs/configuration.md) ·
[Coming from HIDI 1.x](#coming-from-hidi-1x)

![The window with a keyboard lit through OpenRGB and a flight stick, both showing what comes in and what goes out](docs/images/gui.png)

## What it does

- Every keyboard and game controller becomes one MIDI device, named `HIDI`
  followed by the device's name. It appears when the device is plugged in
  and goes when it is unplugged.
- Keyboards do not type while you play them. A tap of Caps Lock turns HIDI
  off and gives them back, and on again; every device can also be turned
  off by itself.
- What each key, button and axis does is written in a profile, a text file
  for each kind of device. HIDI follows changes to it while it runs, and the
  window can change it for you.
- A keyboard without knobs gets them: controllers and the pitch bend that
  HIDI keeps and keys step, turn and set, or that the mouse or the
  touchpad turns while a key grips them, the touchpad as an XY pad.
- It runs as an icon in the tray with a window, or in a terminal on a
  machine without a screen.
- It can send to a hardware MIDI interface directly, and light the keys of a
  keyboard by what they play.

### Coming from HIDI 1.x

HIDI 2.0 is written anew. It runs without root, on Windows too, has a
window that shows and changes everything, and keeps its settings and
profiles in a directory of its own. The configuration files of HIDI 1.x
are not read: start from the profiles HIDI 2.0 comes with and change them
in the window. HIDI 1.x stays on its
[releases page](https://github.com/gethiox/HIDI/releases).

## Contents

- [Coming from HIDI 1.x](#coming-from-hidi-1x)
- [Installing](#installing)
- [Starting HIDI](#starting-hidi)
- [Playing](#playing)
- [The window](#the-window)
- [In a terminal](#in-a-terminal)
- [Settings and profiles](#settings-and-profiles)
- [Sending to a hardware MIDI interface](#sending-to-a-hardware-midi-interface)
- [Lighting the keys](#lighting-the-keys)
- [Windows](#windows)
- [When something does not work](#when-something-does-not-work)
- [Building from source](#building-from-source)

More to read: the [configuration reference](docs/configuration.md) for the
settings and the profile format, [how HIDI is built](docs/architecture.md),
and [what is done and what remains](docs/roadmap.md).

## Installing

HIDI is the program `HIDI` (`HIDI.exe` on Windows), and beside it in the
archive the libraries that draw its window, except in the `-headless`
archives for Linux, which have no window: keep the files of the archive
together. Take the archive for your system from the
[releases page](https://github.com/gethiox/HIDI/releases) and unpack it, or
[build it from source](#building-from-source).

### Linux

HIDI reads input devices from `/dev/input` and creates MIDI devices through
the ALSA sequencer. It does not need root. It needs your user to have access
to both; most distributions give sound to whoever is logged in at the
machine already. For the input devices there are two ways.

The udev rule that comes with HIDI, `70-hidi.rules`, gives them to whoever
is logged in at the machine's own screen and keyboard, for as long as they
are:

```bash
sudo cp 70-hidi.rules /etc/udev/rules.d/
```

```bash
sudo udevadm control --reload
```

```bash
sudo udevadm trigger --subsystem-match=input --subsystem-match=misc
```

Or make your user a member of the `input` group, and of `audio` where sound
is not handed out by login, then log out and back in:

```bash
sudo usermod -aG input,audio "$USER"
```

Either way, every program you run can then read every key pressed on the
machine, which programs under X11 can do anyway.

To have `hidi` on your `PATH`, the command this README writes, link the
program there under that name rather than copying it: it finds
`libraylib.so.6.2.0`, which draws its window, in the folder it really is
in. (On Windows `HIDI.exe` answers to `hidi` as it is.)

```bash
ln -s "$PWD/HIDI" ~/.local/bin/hidi
```

`hidi.desktop` is an entry for the desktop's menu, and `hidi.png` its
icon. Copy them where the desktop looks, once `hidi` is somewhere on your
`PATH`:

```bash
cp hidi.desktop ~/.local/share/applications/
```

```bash
mkdir -p ~/.local/share/icons/hicolor/256x256/apps && cp hidi.png ~/.local/share/icons/hicolor/256x256/apps/
```

HIDI with the window (`linux-amd64`, `linux-arm64`) needs a few
libraries of the system, which a desktop has: the C library (glibc),
`libX11.so.6` for the window, and `libffi.so.8` (`libffi8` on Debian and
Ubuntu, `libffi` on Fedora and Arch), and `libraylib.so.6.2.0` from its
archive beside it. Without them it does not start at all, also without a
window. On Wayland the window is a Wayland window of its own. Wayland
takes a window's icon from the desktop entry that names it, which the
library HIDI draws its window with cannot do, so the title bar may show
a generic icon there; a task bar that matches the program to
`hidi.desktop` shows HIDI's.

For a machine without a desktop, a server or Raspberry Pi OS Lite, take
`linux-amd64-headless` or `linux-arm64-headless`: HIDI without the window,
which needs no library at all and runs in a terminal or as a service.
There are no programs for 32-bit systems, such as the 32-bit Raspberry Pi
OS; take the 64-bit one.

### Windows

HIDI needs Windows 11 25H2 or later, because it creates its MIDI devices
through Windows MIDI Services. `HIDI.exe` is not signed, so on the first
start Windows SmartScreen may warn about it: "More info", then "Run
anyway". See [Windows](#windows) for what else there is to know before the
first start.

## Starting HIDI

Start `hidi` from the desktop's menu, by a double click, or from a terminal:

```bash
hidi
```

The window opens, and an icon appears in the tray. HIDI starts turned off:
the keyboard types as always until you turn HIDI on, with a tap on Caps
Lock or the switch at the top of the window. Closing the window leaves HIDI
running as the icon.

- A click on the icon opens the window.
- A click with the middle button turns HIDI off and on, every click, however
  quick.
- While learning mode is on, the icon blinks between green and yellow.
- While keys hold knobs, the icon shows their values in bars over its
  keys: up to three knobs in yellow on the white keys, and one XY knob on
  the black keys, X in red and Y in blue. The icon is as before as soon
  as no key holds a knob. The icon at the top of HIDI's window shows the
  same.
- The icon's menu lists the instruments, turns HIDI on and off, and ends it
  with "Quit HIDI".
- The icon tells whether HIDI is on or off: its keys are green while HIDI
  is on and grey while it is off.

To start as the icon alone, turn off "The window opens when HIDI starts" in
the settings; `hidi --window` then opens it once. "HIDI is on when it
starts" is there too. Starting `hidi` while it runs already opens the
window of the one that runs.

On Linux the icon needs a desktop that shows such icons the modern way
(StatusNotifierItem): KDE, Xfce, the bars of Wayland compositors such as
Waybar, and GNOME with the AppIndicator extension. On a desktop without one,
HIDI opens its window instead, and closing the window ends HIDI, unless
the icon has appeared by then: HIDI shows its icon also where the panel
that shows such icons starts after HIDI, or starts again.

For a machine without a screen, or to have nothing but the instruments, see
[In a terminal](#in-a-terminal).

## Playing

With the profiles HIDI comes with, a keyboard plays notes on its letter
rows, laid out like a piano.

| Keys | What they do |
|---|---|
| F1, F2 | Octave down, up |
| F3, F4 | Transpose down, up |
| F5, F6 | MIDI channel down, up |
| F7, F8 | Velocity down, up, by 16 from 64 as HIDI comes (the settings change the step) |
| F9 | Remember the chord that is held; every key then plays it |
| F10 | Learning mode |
| F11, F12 | Previous, next layout |
| Escape | Silence everything |

Tab, the modifier keys, Enter, Backspace, Backslash, the menu key, the
space bar, the arrows, the six keys above them, Print Screen, Scroll Lock
and Pause, and the media keys (previous, play/pause, next, stop, mute,
volume down and up) are left to the system in the two layouts that play
notes: they type, also while HIDI plays, so that the program played into
can still be worked. The tilde key, left of 1, holds the pitch bend
(virtual knob vknob1) and 1 the modulation wheel (vknob2): while one is
held, the mouse or the touchpad turns it, and the pitch bend springs back
when the key is let go (see [Virtual knobs](#virtual-knobs)). Every layout
has its own commands
and keys of this kind, and the window changes them layout by layout.

A game controller of any kind, a pad, a stick, a throttle or a wheel,
plays notes on its buttons, from C1 up in the order of their numbers, and
sends a controller from each axis, from controller 16 up. The stick, or the
left one of two, bends the pitch, and that is the one thing the profile
names: every button, the directions of a hat or a direction pad among them,
plays a note. HIDI has no profiles for single products: it asks each controller what it has and gives
everything a part by its number, the same every time. What exactly, and
everything else, is in the [profiles](#settings-and-profiles).

### Virtual knobs

A keyboard has no knobs or wheels, so a profile can give it virtual ones:
a virtual knob is a controller, or the pitch bend, that HIDI keeps for the
instrument and keys move. The keyboard profile HIDI comes with has two,
vknob1 the pitch bend and vknob2 the modulation wheel; a profile of your
own names them under `[vknobs]`, and the window makes them too (see
[Changing a profile](#changing-a-profile)).

```toml
[vknobs.cutoff]
cc = 74
starts_at = 64
glide = "150ms"

[vknobs.pad]              # two values that move together
x = { cc = 20, centered = true }
y = { cc = 21 }
pointer_input = "absolute"   # a touchpad places it where the finger is

[[layout]]
name = "Knobs"

[layout.bindings]
KEY_Q = { vknob = "cutoff" }                # held: the mouse turns it
KEY_W = { vknob = "cutoff", turn = "up" }   # on while held
KEY_S = { vknob = "cutoff", turn = "down" }
KEY_R = { vknob = "cutoff", step = "up" }   # one step a press
KEY_F = { vknob = "cutoff", step = "down" }
KEY_E = { vknob = "cutoff", set = 127 }
KEY_T = { vknob = "pad", grip = "toggle" }  # from one press to the next
```

A key steps a knob once a press, turns it while held at an even speed (up
and down held together leave it where it is), or sets it to a value. A
key that grips a knob hands it to the pointer, while the key is held or,
with `grip = "toggle"`, from one press to the next: moving the mouse or a
finger up turns the knob up, and an XY knob follows every way; the
pointer stays where it is meanwhile. With `pointer_input = "absolute"` an XY
knob goes where the finger is on a touchpad, as on a pad, and a mouse
leaves it alone. A right click while a knob holds the pointer gives the
pointer back: every grip ends ("Right mouse button releases the pointer"
in the settings). A knob can glide to where it is sent, return to its
start on release, and be endless, sending how far it turned as an
encoder does; each value of an XY knob does so as it says, so that one
can bend the pitch and spring back while the other is an endless
controller. Knobs belong to the profile, not to a layout: they stay
where they were put when the layout changes.

Keys that send a controller can latch it (`latch = true`: a tap on, the
next tap off), send a value of their own (`value = 90`) and glide there;
a key that bends the pitch can glide too. All of it is in the
[configuration reference](docs/configuration.md#virtual-knobs).

### Turning HIDI off and on

While HIDI is on, keyboards are taken away from the rest of the system, so
that playing does not type. That includes the keyboard you started HIDI
with. To get it back, tap the toggle key:

**Caps Lock**, pressed and let go within half a second.

Another tap turns HIDI back on. While HIDI is off the instruments are
silent and their MIDI devices stay in place. Turning off ends every note
and puts the pitch bend back to no bend; controllers stay as they were last
sent, a volume for one, and both can be set otherwise. Game controllers are not taken
away, so they keep working in other programs.

A tap of Caps Lock no longer switches capitals, whether HIDI is on or off;
held for longer than half a second, the key is passed through to the
system and does what it normally does. With "Pass the toggle key through
to the system when held" turned off in the settings, the key is HIDI's
alone, tapped or held. On Linux this needs the udev rule that comes with
HIDI; see "One key that turns HIDI off and on" in the
[configuration reference](docs/configuration.md).

The toggle belongs to the profile: the keyboard profile HIDI comes with
binds Caps Lock to the command `hidi_global_toggle`, and a profile of your
own can bind another key, or several pressed together such as left Ctrl,
Shift and Alt. The settings can name one toggle for every device instead. A
keyboard that has no toggle either way is not taken away: it plays and keeps
typing, since nothing on it could turn HIDI off again, and its card in the
window says so.

Every device can also be turned off and on by itself, with the switch at
the left of its card in the window, or with a key its profile binds to
`hidi_device_toggle`. A device that is off plays nothing and is given back
to the system while the others play on; it plays again only when HIDI is
on and it is on too, so turning HIDI off and on leaves it off. While HIDI
is off, the switch of a device that is on is half lit. HIDI remembers which
devices are off, by name and the port they are plugged into, also after a
restart, in its notes (`devices.json`, see
[Settings and profiles](#settings-and-profiles)). The settings can have
keyboards or game controllers remembered by model instead, in any port;
every device of one model then shares one switch. On Windows, mind that a
device that is off gives its keys back only where no other keyboard is kept
from typing: Windows keeps all keyboards or none.

### Away from the session

HIDI is off while you are away from your session, as far as the system
tells it: while the screen is locked, while another user has the screen,
and before the system sleeps. Nothing plays then, game controllers
included, the keyboards are the system's, so that a lock screen can be
typed on, and the lights show HIDI off. What you type while away is not
looked at: the keys do not light up, so a password does not show on the
keyboard, and the toggle does nothing, so a Caps Lock typed into a
password is not taken. When you are back HIDI is on again if it was on;
"HIDI stays off after the screen was locked" in the settings
(`stay_off_after_lock`) keeps it off instead. Before the system sleeps
HIDI holds it back for a moment, until the notes have ended and the lights
are set.

Whenever this changes, HIDI sets right which keys are down, so that none
stays lit: the L of Win+L, say, whose release went to the lock screen.
On Linux the keyboards are asked which of their keys are down. Windows
cannot tell that of one keyboard, so there every key HIDI took for down is
let go of; one you really hold lights up again when pressed again.

- Windows tells every program: the session's lock and unlock, another
  user taking the screen, and sleep. It also tells when a secure desktop
  takes the input: the screen of Ctrl+Alt+Del or a prompt of the User
  Account Control, which no program can read the keys of either. HIDI is
  off for those as well, and on again after them even with
  `stay_off_after_lock`.
- On Linux HIDI asks systemd-logind (or elogind), whatever the desktop.
  Sleep and another session taking the screen are always told. A locked
  screen is told where the screen locker says so to logind, as GNOME and
  KDE Plasma do; some lockers, such as swaylock or i3lock, do not, and
  neither X11 nor Wayland tells other programs. There, a keyboard HIDI has
  is not the lock screen's: turn HIDI off with its toggle, or type on
  another keyboard. Without logind HIDI notices none of this.

## The window

Each instrument has two lines: its name and profile, and its state. Behind
them runs a curve of the last twelve seconds, a tenth of a second at a
time: green for what came in from the device, yellow for what went out as
MIDI. The two numbers for it take
the same colours while they are not zero, and the top of the window has them
for all instruments together.
The switches "input" and "output" beside "show" add what the device reports
and what goes out as MIDI because of it: the notes that are on, and a bar
for every controller the instrument sends and for the pitch bend, with the
value last sent (0 to 127, and -100% to +100% for the pitch bend), in the
order of the axes that drive them. What a knob sends follows, lettered in
yellow, with a small dial before its name and a line where the knob
stands; the two values of an XY knob are marked X and Y. The window
remembers the switches for every device.

A keyboard is drawn as a full-size keyboard. Every key has the colour of
what it does in the layout that is selected, and the keys that are down
stand out. Where HIDI lights the keyboard through OpenRGB, the keys also
glow in the colours of their lights, so the drawing shows what the keyboard
shows. A game controller shows all the buttons and axes it has, numbered
from 0: the numbers are the same whenever a controller of that kind is
plugged in. "Name the controls of game controllers" in the settings shows
the names profiles use beside the numbers, such as BTN_SOUTH and ABS_X. A
controller that cannot say what it has shows its controls by name as they
are used. Hardware that is more than one kind of device is an instrument of
each kind, on Linux as on Windows: a flight stick that also types keys, as
VKB's do, is a game controller and a keyboard, each with a card of its own,
and a mouse in it is left alone, as every mouse is but for turning knobs. A part of a controller
that repeats its axes, such as the touchpad of a pad, is shown after the
controller on a line of its own with the part's name.
While HIDI is off, what is pressed shows in grey.

Every keyboard has the sign of OpenRGB, a ring of colours, beside "show". A
click on it goes round what HIDI does with the keyboard's lights:

- **Enabled**, as HIDI comes: the sign is in colour where HIDI drives the
  lights, and grey where it cannot: OpenRGB is off in the settings, no
  OpenRGB server runs, or OpenRGB does not know the keyboard.
- **Disabled**: HIDI leaves the lights alone, and the sign is faded.
- **Simulated**: HIDI leaves the lights alone too, and the drawn keyboard
  shows what they would show; the sign is yellow, and choosing it turns on
  "input" so that the drawing is there. Nothing is sent to the keyboard.

A keyboard HIDI cannot light goes from Enabled to Simulated at once. With the
pointer resting on the sign, a note says what it is now and what a click
makes it. HIDI remembers the choice for each keyboard, also after a restart,
with the devices that are turned off.

Every card has a switch at its left end, which turns the device off and on
by itself; see [Turning HIDI off and on](#turning-hidi-off-and-on).

The switch at the top turns HIDI on and off.

The smaller switch beside it, "learning mode", is for teaching a program
which controller or note to listen to: every axis stands still until it is
moved by half of the way it can go, a stick from the middle to an end, so
that the program hears only the one you mean. The icon in the tray blinks
green and yellow meanwhile, and its menu has the switch too.

The log lives in the bar at the bottom, which shows its last line, faint.
Pull the bar up, or click it, for the whole log; the row below the bar
chooses the least severe level to show. What an instrument does as it is
played, a changed octave or channel, a chord, and HIDI being turned on and
off, is logged at the lowest level, DEBUG, and shows when that is chosen.
The window always opens with the log folded away.

### Settings

The gear in the upper right corner opens the settings as a sheet over the
instruments. A click beside the sheet closes it.

What is in `settings.toml` can be changed there, in sections: state
control, the window, the devices, MIDI, the lights, and the profiles.
A change is in use at once: the running HIDI follows it as you make it, so
turning on the lights lights them, and a colour changes on the keyboard
while its slider moves. It is not written, though, until you save, with the
disk in the corner of the sheet or Ctrl+S. Saving writes the file and does
nothing else. The disk is yellow while something is in use that is not
saved, and "Revert" beside it takes it back. Closing the window changes
nothing: HIDI keeps going by what is in use, and the window shows that, and
that it is not saved, when it opens again. A few settings matter only when
HIDI starts, and say so. A setting that only the other system has is shown
greyed out. A number of the devices section has a slider beside it over
the values that usually make sense; a number beyond them, as far as the
setting goes, can still be typed. A description cut short shows whole
when the pointer rests on it.

While settings or profiles are changed and not saved, the status bar says
so, "unsaved settings" and "unsaved profile" (or how many), and keeps
saying it until they are saved or taken back; a click on one opens the
settings, or the first profile not saved.

- "One toggle for every device" shows "by profile" as HIDI comes: each
  profile says which key turns HIDI off and on. "Set one" takes a key, or
  several pressed together, from the keyboard and makes it the toggle for
  all devices; "Change" takes another, and "Use the profiles'" goes back.
- "Pass the toggle key through to the system when held" lets a toggle of
  one key, such as Caps Lock, work by a tap and do what it normally does
  when it is held; turned off, the key is HIDI's alone, held or tapped.
- "Reset the pitch bend when HIDI is turned off", on as HIDI comes, and
  "Reset controllers when HIDI is turned off", off as HIDI comes: what
  turning off puts back to rest beside ending the notes.
- "Keyboards do not type while HIDI is on", on as HIDI comes, and "Game
  controllers are kept from other programs", off as HIDI comes and on
  Linux only. "Keyboards are remembered by model" and "Game controllers are
  remembered by model" make every device of one model share its switch,
  and a keyboard its lights, in any port.
- "Learning mode lets an axis through": how far an axis has to move in
  learning mode, from 1 to 75 % of its way; 50 % as HIDI comes.
- "Hysteresis of axes that act as buttons": how far past its trigger point
  an axis has to go to count as pressed, and behind it to count as let go,
  half of the value each way. 2 % as HIDI comes; 100 % means pressed at
  the far end and let go at rest.
- "Velocity increment value": how far F7 and F8 (`velocity_down` and
  `velocity_up`) move the velocity, from 1 to 127; 16 as HIDI comes.
- The knobs: how far a press of a stepping key moves a knob (8 steps of a
  controller), how long a held turning key takes for the whole way (a
  second, at an even speed), how far the pointer moves for the whole way
  (600 counts of a mouse; a touchpad's width is 600), whether the pointer
  stays still while it turns a knob (on), whether it is anchored where it
  gripped one (off): moved past an end, it then comes back as far before
  the knob turns back, and whether the right mouse button gives the
  pointer back to the system while a knob holds it (on).
- "Devices that play" chooses which devices become instruments: with
  "blacklist" every one except those you tick, with "whitelist" only those
  you tick. The list has the devices that are connected and, after them and
  in grey, those that were unplugged since HIDI started and those the
  settings name.
- "Also send to MIDI ports" lists the MIDI ports that exist. A click on one
  makes every instrument send there as well.
- "OpenRGB server" is where the lights are sent: an address and a port.
  Left empty it is the usual place, shown faintly. It can be changed while
  the switch above it is off. The square beside it shows how HIDI stands
  with the server: a green tick while it has it, a red cross while it
  cannot reach it (the pointer on it says why), and empty while the
  lights are off or no keyboard is to be lit yet.
- "Colours of the keys" are the colours of the lights. Click one and move
  the three sliders.
- "Size of the interface" draws everything in the window smaller or larger,
  from 85 % to 200 %. The window follows at once, and keeps the size when
  you save.
- "Look for a newer HIDI" lets the window ask GitHub once a day whether
  there is a newer release. It is off unless you turn it on. The answer is
  in the lower right corner of the window, grey while HIDI is up to date
  and yellow when there is a newer one; a click opens its page. Nothing is
  downloaded or installed.

Below them is HIDI's directory, with a button that opens it in the file
manager, and every profile, also those of devices that are not connected,
in two groups. "Yours" are your own: each has a switch that turns it off
without removing it, "Edit", "Show in folder", and "Delete", which asks
before it removes the file. Those that stand in for a factory profile,
for every device of a kind, come first, say "(factory override)" in
yellow and have a yellow switch; those for a single product follow,
a little apart. "Factory" are the ones HIDI comes with, which it keeps as
they are: "View" shows one, and "Customise" makes a copy of your own,
used in its place, and opens it; once you have that copy, the button says
"Edit yours".

The window is drawn at the refresh rate of the monitor it is on, and only
when something it shows has changed, so an idle window costs next to
nothing. "Frame limit" lowers that rate, and "Frame limit while
unfocused" lowers it only while another window is in use, to 60 as HIDI
comes. Besides the choices, any number from 0 to 1000 can be typed in the
field beside "custom" and taken with Enter; 0 sets no limit.

### Changing a profile

"Edit profile" on an instrument, or "Edit" beside a profile in the settings,
opens the profile. A factory profile is shown and cannot be changed;
"Customise Default" on its page makes the copy of your own that can. The
page shows the numbers an instrument starts with, the layouts, and what
every control does, with what the device is doing at this moment laid over
it.

Opened from an instrument's card, the page is for that device, and says so
beside the name of the profile: "for" and the name of the device. It shows
what that device has and what the profile's rule makes of it, also where
several controllers play with the same profile. A factory profile that
gives most controls their parts by its rule says "(generated)" behind its
name, here and on the card of an instrument that plays with it; a profile
of your own does not.

On the cards the profile's name is coloured by whose it is: grey for a
profile as HIDI comes, yellow for one of your own for every device of a
type, green for one of your own made for the device's model. The foot of
the page says so.

A keyboard's profile is drawn as a keyboard, coloured by what the keys do,
and the keys that are down are marked. Keys the drawing has no place for,
media keys for one, show up in a row "Other keys" once they have been
pressed, and are changed like the rest.

Key combinations have a row of their own, "Combinations": those the
profile has. Each is changed like a key, and only counts when its keys are
held together: Ctrl+Z can run a command while Z alone plays a note.
"+ Combination" is the one way to make one: click its keys on the
drawing, or press them on the device, in any order, and "Add"; picking a
key again takes it out. The last key picked that is not Ctrl, Shift, Alt
or Win is the one pressed while the others are held. A new combination is
the profile's at once, written as doing nothing until it is told what to
do, and stays in the row, also once it does nothing again, until it is
taken out: Ctrl + right click on it, or "Take the combination out", which
takes it out of every layout. Pressed on the device, a combination the
profile has is chosen; one it does not have chooses the key alone. A
combination cannot be left to the system; only a key alone can.

A game controller's buttons make combinations the same way, in a row
"Combinations" below the buttons: "+ Combination", then the buttons
clicked or pressed in any order, the last one picked being the one pressed
while the others are held. A combination does not take a button's part
from the profile's rule: the button alone plays as before.

A game controller's profile has three groups:

- **Buttons** are chips, lit while pressed: the number of the button,
  "=>", and what it does ("12 => C2").
- **Axes** are lines: the number, a bar for where the axis stands, "=>",
  and what it is mapped to. A small grey triangle above the bar points at
  where the axis rests as the profile reads it: in the middle for a
  stick, at an end for a lever. The dead zone lies faintly red over the
  bar. A controller ("cc16") or the pitch bend
  ("PB") is a chip that fills by the value it sends; a note or a command
  lights up while it counts as held.
- **Hats** are lines with their two directions as two chips, each a
  button of its own.

Numbers are the ones the main page shows. With "Name the controls of game
controllers" the names profiles use stand beside them.

What lights up and fills is not an estimate: the page runs the profile as
it is shown through the same engine HIDI plays with, fed with what the
device does, so dead zones, trigger points and the hysteresis show as they
work, also while HIDI is off.

Mappings ringed in yellow send a controller, or bend the pitch, that
another control sends too. That is allowed, and the two overwrite each
other.

"Detect axes rest position", below the axes of a profile of your own
while the controller is connected, looks at where the axes stand at that
moment. Behind it, "( within 10 % of the middle, reverse if needed )" says
how it decides: an axis within that distance of its middle, which can be
changed, is taken for a stick, the others for levers, and "rests in the
middle" is set at once for every axis that sends a controller or bends the
pitch. With the box "reverse if needed" ticked, a lever that stands nearer
its upper end is also reversed, and one nearer its lower end is not, so
that every lever starts from its rest. The button is yellow while a press
would change the profile, and green while the profile says so already.
Leave the controller alone when you press it.

Click a control, or press it on the device, and make it play a note, send a
controller, run a command, or do nothing. Drag one onto another and the
two swap what they do; hold Ctrl while doing so to copy it instead. A
control that does nothing is carried like any other. The right mouse
button empties a control; with Ctrl it leaves a key to the system, and
with Alt it gives the control back to the profile's rule, as "Back to the
rule" does. The foot of the page lists what the mouse does. Whatever does
nothing says "nothing", whether a line says so, the rule gives it
nothing, or nothing names it at all. Among the commands of a key or a button, and of a combination of
them, are `hidi_global_toggle`, which makes it the one that turns HIDI off
and on for devices with this profile, and `hidi_device_toggle`, which turns
the device alone off and on. Each is one for the profile, and works in
every layout.

On a game controller's profile, what the profile's rule gives a control by
its number is drawn hollow; a control with a line of its own is filled.
"Back to the rule" takes a control's own lines out of the layout, and the
rule's part comes back. "Reset" makes the whole profile anew of what it was
made of: your copy of a factory profile of that factory profile, and a
profile for one device of your profile for its kind of device, where you
have one that is used, or else of the factory one. Undo takes a reset back,
and nothing is written until you save.

An axis can be anything a button can, and more:

- a controller or the pitch bend, with "rests in the middle" for a stick
  (a dead zone is then around the middle, the pitch bends both ways from
  there, and a controller counts 64 as its rest) and "reversed". The dead
  zone is the profile's, which is among the starting values at the top of
  the page and 0 % unless set; "own dead zone" gives the axis one of its
  own;
- a note or a command, triggered when the axis passes a point you set
  ("triggers at", half of its way unless changed). How far past the point
  it has to go, and how far back to let go, is the hysteresis in the
  settings;
- two halves bound apart. "Split into two halves" turns a controller into
  two, one for each direction from the middle, so that a stick at rest
  sends 0 on both instead of 64 on one; each half is then chosen by its
  chip and changed like a button. "Join the halves" is the way back.

With a game controller connected, the page lists everything the controller
has. Most of it has no line in the profile and plays "by its number";
changing such a control writes a line for it, and emptying it writes that
it does nothing.

![The profile of one game controller, with what each control does](docs/images/gui-controller.png)

A change to the profile for game controllers applies to all of them.
"Customise for specific device", at the top of the page, unfolds the
devices that play with the profile, the one the page was opened for tinted
green; a click on one makes a profile of your own for that product alone,
out of what the page shows, and opens it. The device plays with it from
then on; the others stay as they were.

![Changing a keyboard's profile](docs/images/gui-keyboard.png)

Nothing is written until you save, with the disk in the corner or Ctrl+S.
The disk is yellow while what is shown differs from the file: a key dragged
away and back leaves nothing to save. A running HIDI plays with the profile
as it is shown, saved or not, so a change can be tried at once; the file
counts again when you take the changes back. A change leaves the layout,
octave, channel and the rest where the player put them, and the knobs and
controllers where they stand: one goes back to rest only when the profile
no longer sends it. "Undo" and "Redo", or Ctrl+Z
and Ctrl+Y, go back and forth through the changes, and "Revert" puts the
page back to what the file says in one step. These buttons, and the way
back, stay at the top while the page scrolls. If you
leave the page with changes on it they stay there, and a yellow dot on the
way back to it says so.

The row of layouts chooses the one that is shown, in green. The layout the
device plays in at this moment has a white edge, as a chosen control has,
and it follows the device when a key of it changes the layout; the page
keeps showing the layout you chose. The box beside a layout makes it the
one an instrument starts with. A change on the page leaves the device as
it is: it stays in its layout, octave, channel and velocity. Below the
row are the buttons that move the layout earlier or later in the row the
player steps through, remove it, and add a new one.

Until a control is chosen, the room where it is changed says so. The
controls that move a knob are listed with it as they show above: a white
edge on the one chosen, lit while it is held down.

The keys for all this reach the window only while the keyboard is not
HIDI's alone: turn HIDI off, or use the buttons.

A chosen control also has a row of the profile's virtual knobs: a click
on one binds the control to it, and "New virtual knob" makes one on the
first controller the profile does not send yet. A control bound to a
virtual knob says its control type: with the pointer ("while held" or
"toggle"), stepping it one way, turning it one way, or setting it to a
value typed beside. "Virtual Knobs", below the controls, lists every
virtual knob: a single value or XY, and for each value what it sends and
where it starts, absolute or endless (the pointer resting on a choice
says what it does), whether it stays or returns on release and how long
it glides; for an XY knob its pointer input type, "relative" or
"absolute" (a touchpad places it, with a warning while none is
connected); then a bar for where it stands now on the device that plays
with the profile, and the controls it is controlled by, layout by
layout, lit while held. What does not apply as things are is greyed out where it stands. A knob that changes takes its controls along, and "Remove"
takes a knob out with the lines that bind controls to it. Keys of a knob
are drawn orange. What a chosen control can do takes as much room
whatever it does, and while nothing is chosen, so that nothing below moves
as it changes.

Saving changes the lines that changed and nothing else: notes you wrote into
the file by hand stay. Program changes and the options of a note are shown
where they apply and changed in the file. So is making a new profile.

The window needs 64-bit Linux or Windows with OpenGL 3.3.

## In a terminal

```bash
hidi --headless
```

runs the instruments only, without the icon and the window, until Ctrl+C.
`hidi run` is another way to write it. The last lines of the terminal show
what HIDI is doing: whether it is on, and for every instrument its channel,
octave, the notes that sound, and how many events came in from the device
and how many MIDI messages went out in the last second. The log runs above
them.

![The log of hidi --headless, with the state of HIDI and its instruments below it](docs/images/headless.png)

HIDI starts turned off here too, and says so in its log. Tap Caps Lock, or
run `hidi on` from elsewhere, to turn it on; `hidi --headless --on` starts
it turned on, which is what a machine without a screen wants, and
`start_on = true` in the settings does the same for good.

Remember that the keyboard you type on stops typing while HIDI is on: turn
it off with the toggle before pressing Ctrl+C, or start with `--no-grab`.

Options are written with two dashes, `--no-grab` or
`--toggle=KEY_CAPSLOCK`; those of one letter take one, `-v`. They are the
same for `hidi` and `hidi --headless`, and each overrides its setting in
`settings.toml` for this start.

| Option | Effect |
|---|---|
| `--headless` | Run the instruments only, without the icon and the window. |
| `--window` | Open the window at once. |
| `--toggle KEYS` | One toggle for every device, in place of the profiles' own: `--toggle KEY_SCROLLLOCK`, or `--toggle KEY_LEFTCTRL+KEY_RIGHTCTRL` for keys pressed together. |
| `--toggle-tap` | A toggle of one key works by a tap and is passed through to the system when held, as it is unless the settings say otherwise. |
| `--no-grab` | Leave keyboards usable by the system; they type while you play. |
| `--grab-gamepads` | Also take game controllers away from other programs. |
| `--on` | Start turned on, whatever the settings say. |
| `--off` | Start turned off, which HIDI does unless the settings say otherwise. |
| `--connect PORT` | Also send to an existing MIDI port; see below. |
| `--raw-midi` | Give every instrument a Virtual Raw MIDI port of its own too, for Bitwig Studio; see below. |
| `--openrgb ADDRESS` | Light the keys through OpenRGB; see below. |
| `--config DIR` | Use another directory for HIDI's settings and profiles. |
| `--profiles DIR` | Read profiles from another directory, beside the built-in ones. |
| `--socket PATH` | Use another control socket, the one `hidi status`, the window and the icon reach HIDI by; they take the same option. |
| `-v`, `--verbose` | Also log details, such as every ignored device. |
| `--log-midi` | Also log every MIDI message sent. It is for finding faults: an instrument sends hundreds a second. |
| `--no-status` | Write the log only, without the lines about HIDI's state. |
| `--no-color` | Write the log without colours. |
| `--no-pony` | When HIDI stops, no pony says goodbye. |

The log is coloured when it goes to a terminal, and plain when it goes to a
file or a pipe; then the lines about the state are left out too. Setting the
`NO_COLOR` environment variable turns the colours off; `FORCE_COLOR` keeps
them when the output is piped.

### Looking at a running HIDI

From another terminal, or from a script:

| Command | What it does |
|---|---|
| `hidi status` | Show the instruments and their state. |
| `hidi monitor` | The same, kept up to date, with the end of the log; `--verbose` shows its details too. |
| `hidi off`, `hidi on`, `hidi toggle` | Turn HIDI off or on, like the toggle. |
| `hidi gui` | Open the window. |
| `hidi tray` | Show an icon for a HIDI that runs without one. |
| `hidi devices` | List the input devices and the profile each would use. |
| `hidi ports` | List the MIDI ports HIDI can also send to. |
| `hidi config` | Show where the settings and profiles are. |
| `hidi profiles` | List the profiles and what is wrong with those that cannot be used. |
| `hidi doctor` | Check that this system can do what HIDI needs. |

`hidi off` is useful as a desktop shortcut. `hidi <command> --help` lists
the options of a command.

`hidi gui` and `hidi tray` only look at the running HIDI: closing them stops
nothing, and they wait for a HIDI that is not running yet. The icon of
`hidi tray` turns HIDI on and off with a click, and removing it leaves HIDI
running. It is for a HIDI started with `--headless`, by a service for
instance.

## Settings and profiles

On its first start HIDI creates its directory, `~/.config/HIDI` on Linux and
`%AppData%\HIDI` on Windows:

- `settings.toml` holds HIDI's own settings: what is grabbed, where else to
  send, the lights, the window.
- `profiles` holds one file for each kind of device, which says what its
  keys, buttons and axes do: in `profiles/factory` those HIDI comes with,
  which it keeps as they are, and in `profiles/user` your own, which come
  first.

Nothing else is kept there. What HIDI notes for itself, which files it
wrote and how the window was left, is in a directory of its own that stays
on the machine: `%LocalAppData%\HIDI` on Windows, `~/.local/state/HIDI` on
Linux.

`hidi config` shows where they are, and the settings in the window have a
button that opens the directory. To change what a device plays, make a copy
of its factory profile your own, with "Customise" in the window or by
copying the file into `profiles/user`, and change that, by hand or in the
window; HIDI picks up changes while it runs. Both formats
are described in the [configuration reference](docs/configuration.md).

## Sending to a hardware MIDI interface

Every instrument is a MIDI device of its own that other programs connect to.
HIDI can also send straight to a MIDI port that already exists, such as a
USB MIDI interface with a synthesizer behind it, which is what a
single-board computer without a screen needs:

```bash
hidi ports
```

```bash
hidi --headless --connect "USB MIDI"
```

`--connect` takes a part of the port's name, or its ID from the first column
of `hidi ports`, and may be given several times; `connect` under `[output]`
in the settings does the same for every start. The port does not have to
exist yet: HIDI connects when it appears, and again after it was unplugged.
This works on Linux only so far.

### Bitwig Studio, and other programs that read raw MIDI devices only

HIDI's MIDI devices are ports of the ALSA sequencer, as those of most
programs on Linux are. Bitwig Studio does not list such ports, whatever its
audio system: it reads raw MIDI devices only, the kind a USB MIDI interface
is. The kernel can make such devices that lead to a sequencer port, with the
module `snd-virmidi`, and HIDI can give each instrument one of them:

```bash
sudo modprobe snd-virmidi enable=1,1 midi_devs=4,4
```

```bash
hidi --raw-midi
```

That makes eight, one for each instrument: the module makes at most four
on a card, and `enable=1,1` asks for two cards (`1,1,1` for three, with
`midi_devs=4,4,4`). Turn on "Every
instrument is a raw MIDI device too" in the settings (`raw_midi = true`
under `[output]`) to have it at every start. Each instrument then also sends
to a Virtual Raw MIDI port of its own, and its card in the window, and
`hidi status`, say which: "Virtual Raw MIDI 2-0" is device 0 of card 2.
HIDI remembers which port each instrument had (by its port's place among
them, which stays when the cards get other numbers) and gives it the same
one at every start, also when another device is unplugged meanwhile or
not among the devices that play: a port someone remembers stays free for
that one, and a new instrument takes one nobody remembers.

In Bitwig, add a controller under Settings → Controllers (a generic
keyboard, for one) and choose the instrument's port as its input. Bitwig
names the ports its own way, and three things about its list are not
HIDI's to change:

- **The names.** The kernel gives every Virtual Raw MIDI port the same
  name, so Bitwig numbers them: the ports of the first card are "Virtual
  Raw MIDI", "Virtual Raw MIDI 2" and so on, in the order of their device
  numbers, and those of the second card the same again with " #2" behind.
  HIDI's "Virtual Raw MIDI 3-1" is device 1 of card 3: the second port of
  the first card. To be sure which is which, play one instrument and see
  which input Bitwig shows activity on.
- **Sixteen of each.** Bitwig lists each port sixteen times, "/0" to
  "/15". Those are not MIDI channels: a raw MIDI device of the kernel has
  sixteen subdevices, so that sixteen programs can open it at once, and
  Bitwig lists every one. What HIDI sends reaches every subdevice that is
  open, so any of the sixteen will do.
- **No names of the devices.** The kernel's module names its ports
  itself, and no program can rename them. HIDI's cards and
  `hidi status` say which port is which instrument's.

To load the module at every start of the machine:

```bash
echo "options snd-virmidi enable=1,1 midi_devs=4,4" | sudo tee /etc/modprobe.d/snd-virmidi.conf
```

```bash
echo snd-virmidi | sudo tee /etc/modules-load.d/snd-virmidi.conf
```

## Lighting the keys

HIDI can show an instrument on the lights of its keyboard, through
[OpenRGB](https://openrgb.org), a program of its own that has to be running
with its SDK server turned on:

```bash
hidi --openrgb 127.0.0.1:6742
```

or `openrgb = true` under `[lights]` in the settings. HIDI does not come
with OpenRGB and works without it; the lights follow when the server runs,
also when it starts later.

- Keys that play are lit by what they play: every C in one colour, the other
  white keys of a piano in a second, the black ones in a third. Keys that do
  nothing are dim red.
- A key whose note sounds turns white.
- The command keys show state: the octave and transpose keys grow brighter
  the further they have been used, the layout keys dim at the first and last
  layout, the channel keys take the colour of the channel, panic is red.
  The key of learning mode is yellow, dim until the mode is on, and then
  blinks together with HIDI's icon; the chord key is bright while a chord
  is remembered; the two velocity keys are cyan, as bright as the velocity
  is high.
- The keys of a knob light its X in red and its Y in green, dim with the
  knob at the bottom and bright at the top; a key that toggles a grip is
  at a third of that while its grip is off. A key that latches a controller is lit while the
  controller is on.
- Keys that are left to the system have a colour of their own.
- While HIDI is off the keyboard is lit evenly, and types; a key that is
  held lights up.

Every one of these colours can be changed, in the window's settings or under
`[lights.colours]` in `settings.toml`.

How fast the lights follow is up to the keyboard, which takes some tens of
milliseconds to be written. HIDI sends a change at once and the next one as
soon as OpenRGB has taken the one before, so nothing queues up behind a slow
keyboard.

With the lights on, each instrument's MIDI device can also be sent to. Notes
another program sends there, a DAW playing a track for one, light the keys
that would play them: white on the instrument's own channel, in the colour
of their channel otherwise. On Windows that part is not there yet.

## Windows

**HIDI on Windows is a preview.** It rests on Windows MIDI Services, the new
MIDI system of Windows 11, which is itself new and still has faults. Expect
rough edges, and please report what you find.

### What is needed

- Windows 11 25H2 or later.
- The Windows MIDI Services API, which Microsoft is to make part of
  Windows from 2027. Until then `Windows.Devices.Midi2.dll` has to lie in
  the same folder as `HIDI.exe`, with the `.pri` file of the same name. The
  zip archive of a release has both, Microsoft's preview of the API
  ("In-box Preview 11", 0.99.92-preview.11) under its own licence, so keep
  the files of the archive together. Where Windows has the API itself, HIDI
  uses Windows' copy and not the one beside it. `hidi doctor` says whether
  the API was found, and where. If you build HIDI yourself, take the two
  files from the NuGet package `Windows.Devices.Midi2.<version>.nupkg` on
  the releases page of [microsoft/MIDI](https://github.com/microsoft/MIDI/releases);
  the package is a zip archive. Do not use the copy that Microsoft's Tools
  installer places next to its own programs.
- `raylib.dll`, which draws the window, and `libffi-8.dll`, through which
  HIDI calls it, beside `HIDI.exe`, as the archive has them. They are under
  their own licences, in `raylib-LICENSE.txt` and `libffi-LICENSE.txt`.
  HIDI built yourself without the tags `extlib` and `ffi_no_embed` carries
  them inside and writes them out at the start, under `%TEMP%` and
  `%LocalAppData%`; see [Building from source](#building-from-source).

### In a command line

`HIDI.exe` opens no console window: a double click starts the icon in the
tray and nothing else. Started from a command line it writes there, so
`hidi status`, `hidi doctor` and the others work as on Linux, with one
difference: the command line does not wait for a program of this kind. The
prompt returns at once and HIDI writes below it. `start /wait hidi doctor`
makes `cmd` wait, and sending the output somewhere, as in
`hidi doctor > report.txt`, works as usual. `--console`, with any command,
gives HIDI a console window of its own, which suits a shortcut:
`HIDI.exe --console --headless`.

### What is different from Linux

- **No keyboard types while HIDI is on.** Windows cannot keep one keyboard
  from typing and let another type. The toggle gives them all
  back.
- **A grabbed keyboard is told apart by where you last typed.** While
  keyboards are kept from typing, Windows does not say which keyboard a key
  comes from. The keys go to the instrument of the keyboard that typed last
  before HIDI was turned on. With one keyboard this does not matter. With
  two, turn HIDI off, press a key on the one you want to play, and turn it
  on again. With `--no-grab` every keyboard is its own instrument at all
  times, and types while you play. While two or more keyboards are
  connected and HIDI keeps one from typing, the status bar of the window
  says "keyboards held as one"; keyboards that do not play, turned off or
  not among the devices that play, are kept from typing too. Some mice and
  receivers are keyboards as well, for their extra buttons, and count. A
  right click on the warning hides it for good.
- **Game controllers always keep working in other programs.**
  `--grab-gamepads` has no effect.
- **Xbox controllers**, and those that imitate one, are read through XInput
  and are all named "Xbox controller"; Windows knows four of them at most.
  Every other controller is read as the HID device it is, with every button
  it has: a stick with a hundred and twenty-eight, of which a modifier
  brings up the upper ones, has them all. (Linux itself stops at eighty
  buttons for a joystick.)
- **The pointer turns knobs by what the mice report through Raw Input**,
  while a key grips a knob: their own counts, which Windows' acceleration,
  the scaling of the display and the edges of the screen do not change.
  Held still, the pointer is confined to the pixel it is on. Where the finger is on
  a touchpad, for a knob with `pointer_input = "absolute"`, Windows tells of
  precision touchpads, which most laptops of the last years have. While
  such a knob is gripped every pointer is held, not only the touchpad.
- Sending to existing MIDI ports (`--connect`, `hidi ports`) and receiving
  notes for the lights are not there yet.

### If MIDI stops working

The MIDI service of Windows has a fault, known to Microsoft
([microsoft/MIDI#1047](https://github.com/microsoft/MIDI/issues/1047),
[#1236](https://github.com/microsoft/MIDI/issues/1236)): after a program's
MIDI devices are removed, or the program ends, the service can hang. Then
HIDI takes long to end, the next start cannot create a MIDI device, and no
other program gets MIDI either. Microsoft has announced the repair for the
Windows update at the end of November 2026. Until a machine has it, this can
happen whenever HIDI stops, and HIDI cannot prevent it.

Restarting Windows clears it, but is not needed. `Restart-Service midisrv`
does not help, because the hung service does not stop. Ending its process
does; in a terminal opened as administrator:

```
taskkill /F /IM midisrv.exe
```

Windows starts the service again when a program asks for MIDI. A HIDI that
is running notices that the service was restarted and creates its MIDI
devices anew within a few seconds; a DAW may have to be told to look for
them again.

## When something does not work

```bash
hidi doctor
```

checks what HIDI needs, step by step, and says where it fails: whether the
input devices can be read, and whether a MIDI device can be created. It
creates three MIDI devices, plays a C major chord on the first, removes
them, and creates one more to see that removing left the MIDI system
working. The chord plays note by note until you press Ctrl+C, so that you
can look for the device in another program; `--seconds` sets a time
instead. On Windows it also prints the Windows build and where it found
Windows MIDI Services.

| What you see | What to try |
|---|---|
| No instruments | `hidi devices` lists what HIDI finds. On Linux, see [the access to input devices](#linux). |
| The keyboard does not type | HIDI is on and has it. Tap Caps Lock, the toggle of the keyboard profile HIDI comes with, or turn HIDI off in the window or with `hidi off`. |
| A device plays the wrong things | `hidi devices` names the profile it uses; change it, or write one for the device. |
| A profile is ignored | `hidi profiles` says what is wrong with it, line by line. |
| Nothing arrives in the DAW | Look for a MIDI input named `HIDI` and the device's name. On Linux, `aconnect -l` lists them. |
| Bitwig Studio lists no HIDI device | Bitwig reads raw MIDI devices only; see [Bitwig Studio](#bitwig-studio-and-other-programs-that-read-raw-midi-devices-only). |
| A game controller on Linux has fewer buttons, or fewer hats, than on Windows | The kernel takes 80 buttons and one hat of most controllers; see [Many buttons and hats on Linux](#many-buttons-and-hats-on-linux). |
| HIDI ended badly | The next start names a file with what happened. Please include it when you report the fault. |

`hidi --headless -v` logs every device HIDI looked at and why it left it
alone, and `--log-midi` every MIDI message it sends.

### Many buttons and hats on Linux

Some controllers, flight sticks and throttles above all, say they have more
than Linux takes. HIDI shows what the kernel reports, and no program gets
more:

- **80 buttons.** The kernel has 16 codes for a joystick's first buttons
  and 64 more for those after them, and drops any button beyond. A stick
  that says it has 128, as VKB's do, has buttons 0 to 79 in HIDI on Linux
  and all 128 on Windows.
- **One hat.** Every hat asks for the same pair of axes, ABS_HAT0X and
  ABS_HAT0Y. The first gets it and the kernel drops the others, which then
  do nothing.

The simplest way round both is in the controller's own configuration
program, such as VKBDevCfg: give the buttons that matter the first 80
numbers, keep one hat a hat, and make the other hats send buttons, one
for each direction. They then play notes as any button does, the same on
Linux and on Windows.

If the other hats are to stay hats, the kernel can be told to give each
further hat the next pair of axes (ABS_HAT1X and ABS_HAT1Y, and so on),
as it already does for some controllers such as Saitek's X52. That is a
quirk of the controller's USB vendor and product number, here those of a
VKB Gladiator EVO, set on the kernel's command line:

```
usbhid.quirks=0x231d:0x0200:0x100000
```

`lsusb` gives the two numbers of another controller. After a restart the
hats are there, in HIDI as in every other program. The quirk also moves any
other control the controller says twice onto a free code instead of
dropping it. It does not raise the number of buttons.

### Valve's Steam Controller

On Linux the kernel's `hid-steam` driver presents Valve's controllers as
game controllers, and HIDI plays them like any other: the stick bends the
pitch, the trackpads and triggers send controllers, the buttons and paddles
play notes. A profile written for them, which names each control, is among
the [examples](docs/examples/profiles).

- Steam must not be running. While it is, it takes the controller for
  itself and the kernel takes the game controller away.
- The controller of 2015 works with any current kernel. While HIDI has it
  open, its pads stop moving the mouse.
- The controller of 2026 and the Steam Deck's controls need a kernel that
  knows them; for the controller of 2026 that is a very recent one. They
  start as a mouse and keyboard, and send nothing to HIDI until you hold
  the button with the three lines (Start) for half a second, which
  switches them to being a game controller. The same again switches back.
- The motion sensors show up as a part called "Motion Sensors", which
  plays nothing unless a profile names its axes.

On Windows HIDI reads the controller of 2026 itself, by cable, by Bluetooth
and through its wireless receiver. Windows only sees a mouse and a keyboard
in it; HIDI tells the controller to stop being those and listens to what it
reports of its own. When HIDI ends, the controller is a mouse and a keyboard
again. Close Steam first: two programs telling the controller what to be do
not get along. This part was written from the Linux driver without a
controller at hand, so tell what you find.

The controller of 2015 and the Steam Deck's controls are not read on Windows
yet. With Steam running and its controller support turned on, Steam presents
them as an Xbox controller, which HIDI plays like any other.

### Beside an input remapper

A program such as [input-remapper](https://github.com/sezanzeb/input-remapper)
takes a keyboard for itself and passes its keys on through a device of its
own, named like "input-remapper ... forwarded". HIDI then gets nothing from
the keyboard itself and says so in its log; the instrument to play is the
forwarded one. What the remapper types by itself arrives through its
"input-remapper keyboard", which is an instrument too.

## Building from source

HIDI needs Go 1.27 or later and no C toolchain.

```bash
CGO_ENABLED=0 go build -o HIDI ./cmd/hidi
```

Without `CGO_ENABLED=0` the program is built without the window. The tag
`headless` leaves the window out on purpose, for the programs of the
release for machines without a desktop: `go build -tags headless` makes a
HIDI that loads no library of the system.
Cross-compiling works with the usual Go variables:

```bash
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o HIDI.exe ./cmd/hidi
```

A release for Windows is built with two things more. `go generate ./cmd/hidi`
draws the icon and packs it, with the version, into files the build links
into `HIDI.exe`; it runs a tool, [go-winres](https://github.com/tc-hib/go-winres),
on the machine that builds. And `-ldflags "-H windowsgui"` makes a program
without a console window. Without either, HIDI works the same: it has the
icon Windows gives a program without one, and a double click shows a console
window for a moment.

A release for Windows is also built with `-tags extlib,ffi_no_embed`, and
carries `raylib.dll` and `libffi-8.dll` beside `HIDI.exe`: those of the
module versions in `go.sum`, from the module cache, as `scripts/release.sh`
takes them. Without the tags the two libraries carry the files inside the
program and write them out where it starts: raylib-go into a new directory
under `%TEMP%`, which stays behind unless the process closes a window, and
the ffi library into `%LocalAppData%\github.com\jupiterrider\ffi`.

The Linux release with the window is built with `-tags extlib`
and `-ldflags "-r \$ORIGIN"`, and carries `libraylib.so.6.2.0` beside
`hidi`; the program looks for it in its own folder. Built without, raylib-go
writes the library under `$TMPDIR` at every start and removes it.

### Checking a release

A release is an archive for each system, built by `scripts/release.sh`. The
result depends only on the source and the Go toolchain named in `go.mod`, so
building the same commit again gives the same files, byte for byte:

```bash
scripts/release.sh 2.0.0 dist
```

Compare `dist/SHA256SUMS` with the one of the release. The files of a
release also carry a build provenance attestation, a signed statement that
the release workflow built them from that commit:

```bash
gh attestation verify hidi-2.0.0-linux-amd64.tar.gz --repo gethiox/HIDI
```

### Working on HIDI

[docs/architecture.md](docs/architecture.md) describes how HIDI is built and
tested, and [docs/roadmap.md](docs/roadmap.md) what is done, what remains
and how the work is organised. Before a change is pushed it passes what CI
runs:

```bash
gofmt -l .
```

```bash
go vet ./...
```

```bash
go test -race ./...
```

CI also runs staticcheck, checks `go mod tidy`, builds the program without
the window (`-tags headless`), and runs the tests as 32-bit (`GOARCH=386`)
and on Windows. The tests that need the kernel's input and MIDI interfaces run in a virtual
machine in CI, and locally with `scripts/vm-test.sh`.

## License

HIDI is released under **GPLv3**, see [LICENSE](./LICENSE).
