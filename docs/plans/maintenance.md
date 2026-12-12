# Maintenance: general improvements

Branch `claude/beep-boop-maintenance`, stacked on
`claude/issue-59-analog-controls`: it is rebased onto that branch when the
knobs change, so that its own pull request holds only what is here. The
knobs are merged first (with a merge commit); this one then goes to `main`.

## Away from the session (done)

HIDI turns itself off for the time being while the user is away from the
session, and comes back as it was:

- Away is: the session's screen is locked, another session has the screen
  (or the session lost its connection to it), or the system goes to sleep.
  Several reasons can hold at once; HIDI is back when none does
  (`internal/away`, `tracker`).
- While away, HIDI is off as if turned off, though `Active` stays what the
  user chose (`Manager.SetAway`): notes end, devices go back to the system,
  game controllers are silent, the lights show HIDI off (`idle`). The
  toggles are not taken, since what is typed on a lock screen is still
  watched for them.
- Back, HIDI is on again if it was on; `input.stay_off_after_lock` keeps it
  off (settings page: "HIDI stays off after the screen was locked").
- Before sleep, HIDI waits until every instrument did what it was asked
  (`Manager.Settle`: asked and answered counts per runner) and the light
  hub went through one whole round after that (`Hub.Settle`), at most
  1.5 seconds.

Only what the system offers for this is used; where it offers nothing, HIDI
is as before:

- Windows: a window of the top level that is never shown, registered with
  `WTSRegisterSessionNotification` (lock and unlock, console and remote
  connect and disconnect), and `WM_POWERBROADCAST` (`PBT_APMSUSPEND`,
  answered once HIDI is quiet; the resume events). Modern Standby may tell
  the suspend late, but locks with the screen.
- Linux: systemd-logind or elogind on the system bus. The session is the
  process's own (`GetSessionByPID`) or else the user's `Display` session.
  `LockedHint` and `Active` by `PropertiesChanged`; `PrepareForSleep` with a
  `delay` inhibitor taken again after each wake. X11 and Wayland have no way
  for an ordinary client to see a lock, and lockers that do not set
  `LockedHint` are not noticed; the desktop-specific D-Bus screensaver
  interfaces are not used.

Tests: the tracker (`TestTracker`); logind on a private dbus-daemon with a
fake `login1` (`TestWatchLogind`, skipped without dbus-daemon); the Windows
window driven with `SendMessage` (`TestWatchWindow`, in CI's Windows job);
the manager (`TestAway`); the light hub (`TestHubSettle`).

To try by hand: lock the screen and unlock it, switch users, and put the
machine to sleep, with HIDI on and a keyboard with lights; the log
(`session`) says when HIDI goes off and when the user is back.

## Keys left lit after the lock screen (done)

Pressing Win+L with L left to the system: the press reached HIDI, the
release went to the lock screen, and L stayed lit until pressed again.
The same holds for any key let go of on another desktop (Ctrl+Alt+Del,
a prompt of the User Account Control), and for keys that change while the
system sleeps.

- `input.Resyncer`: a device sets right what it reported as held.
  - Linux (`evdev.Node.Resync`): `EVIOCGKEY` and the absolute axes are
    read back and what differs is reported, exactly as after
    `SYN_DROPPED`. Reading the state back makes the kernel drop the
    events it still holds, so the reader does it between two reads,
    never with a read half applied; a read in progress is woken with a
    read deadline (the node is non-blocking and polled).
  - Windows (`rawinput.Device.Resync`): Windows cannot tell what is down
    on one keyboard, so every key reported down is released. The hook
    forgets which presses it let through or swallowed (`gate.forget`):
    a stale entry would let the next press of a key through a grab as a
    repeat. `claims` forgets which keyboard got the presses. Media keys
    and game controllers are read from the devices themselves, whatever
    desktop has the input, and need nothing.
- `away.Handler.Missed`, called whenever a reason begins or ends (after
  Away, before Back), is `Manager.Resync`, which resyncs every device.
- Windows: a new reason, `Secure`, for a secure desktop having the input:
  `SetWinEventHook(EVENT_SYSTEM_DESKTOPSWITCH)` on the away window's
  thread, and `OpenInputDesktop`, which fails for the secure desktop,
  else whose name is compared with the thread's own desktop. Every
  switch calls Missed, even one that is over when HIDI looks. Where the
  input desktop cannot be told when HIDI starts (a service), switches are
  not followed, lest HIDI be away for good. `Back` gets every reason that
  held; `stay_off_after_lock` does not apply after a secure desktop
  alone.
- While away, presses of keys are dropped by the session before anything
  looks at them: no lights (a password typed on a Linux lock screen
  showed on the keyboard), no toggles, no raw input view. Releases go on.

Not covered: a program that grabs a Linux keyboard while HIDI is not away
keeps its releases from HIDI until the next away change; resyncing on a
timer instead would lose quick presses, since reading the state back drops
queued events. On Windows, keys typed into a program run as administrator
while HIDI is not may not reach HIDI's hook and Raw Input (UIPI); that is
as before.

Tests: `TestNodeResyncReportsMissedRelease` (a release hidden by another
program's grab; needs uinput, so CI only), `TestGateForgets`,
`TestClaimsRelease`, `TestTracker` and `TestSetOrMissed` (Missed and
`Back`'s reasons), `TestAwayTypingAndMissedReleases` (presses while away
are not shown; Resync brings the missed release).

To try by hand on Windows: hold nothing, press Win+L with L left to the
system, unlock: L is dark. Ctrl+Alt+Del and Esc, and a prompt of the User
Account Control, with a key held as the screen comes: dark afterwards, and
HIDI on again.

## The cards' steppers, the editor's colours, the window's place (done)

Each card has a framed group for octave, transpose, channel and velocity
with a − and a + that repeat while held; velocity steps by the configured
increment, as its keys do. They act while the device plays, and are faint
and deaf otherwise. The rest of the line (notes, rates, layout, chord) is
set closer together, and "show input output" has a frame of its own.

The buttons go to HIDI as the new control request `device_command`
(`Client.DeviceCommand`, `Host.DeviceCommand`), which
`Manager.Command` queues for the device's instruments; the instrument's
goroutine carries the commands out in order with `Engine.Do`, as a key
pressed and let go of at once, except that nothing is held: a key holding
the opposite command does not make a click a reset. An instrument that
does not play drops them, as it would a key's. The window sends them one
after another from a queue of its own, so that quick clicks are not lost
the way a second toggle is while one is on its way.

The editor: "Default state:" before the defaults; command chips in the
colour of command keys (purple); "Leave it to the system" in the grey of
system keys and "Make it do nothing" in a very dark red, filled like key
caps (`capButton`).

The window opens hidden, goes where it was last (`position` in
`window.json` in the state directory, not the settings) if that is still
on a monitor (`OnScreen`: both ends of the first 120×24 of the title bar
on some monitor), and is then shown. It notes where it is at most once a
second while it runs and when it closes; a minimised window, and (0, 0),
which is what Wayland reports, are not noted. The size is not kept: with
high-DPI scaling the sizes the library reports and takes differ by
platform, and a kept size could drift from start to start.

Tests: `TestDo`, `TestDeviceCommand` (instrument and control interface),
`TestWindowPosition`.

## Hints beside their object, whole descriptions, sliders, unsaved warnings (done)

A hint no longer follows the pointer. It is placed once for the object it
is about (`Around`): below it if it fits, else above, else right, else
left, kept inside the window, and it never covers the object. It stays
where it is while the pointer moves over the object, and goes when the
pointer leaves it.

Text cut short with "…" (`fitText`) registers its whole text: after
300 ms of rest on it, the whole text is laid over the cut one, in the same
place, font, size and colour, on the bar's colour, wrapped to the window
if it is wider. The settings use it for every row's name and description,
the switches, the message line, the ports' error, the captions of the
profile lists and the profiles' names.

The devices section's numbers each have a slider (`slider`, `slideSpec`)
after the field and its unit, all starting in one column. A slider covers
what usually makes sense, and a time on a log scale (rounded to 5 ms below
100, 10 below 1000, 50 above); a number beyond it, as far as the setting
may go, is typed, and the slider then stands at its end:

| setting | slider | typed |
|---|---|---|
| learning threshold | 1–75 % | 1–75 |
| hysteresis | 0–50 % | 0–100 |
| velocity increment | 1–64 | 1–127 |
| knob step | 1–32 | 1–64 |
| knob turn time | 100–3000 ms, log | its limits |
| knob swell time | 100–5000 ms, log | its limits |
| knob travel | 100–3000, log | its limits |
| fine | 1–100 % | 1–100 |

The status bar has warnings that cannot be dismissed beside the one about
keyboards held as one on Windows (which a right click hides): "unsaved
settings" while the settings in use differ from the file, and "unsaved
profile" or "N unsaved profiles" while profiles are changed in the window
and not saved. A click opens the settings, or the first such profile.

Tests: `TestAround`, `TestSlideSpec`.

## Profile colours on the cards; every middle click counts (done)

The card writes the profile's name in the colour of whose it is: grey
(`colProfileFactory`) for a factory profile, generated or not, yellow
(`colProfileOwn`) for one of the user's for every device of a type, green
(`colProfileDevice`) for one of the user's for a model or one device. The
last is told by the snapshot's new `profile_for_device`: a user profile
whose match names a vendor, product or serial (`Match.Specific`). The key
to the colours follows the last card (see below). The main page no longer gives up its foot
to the log: the log, pulled up, lies over the page, which keeps its place
and takes no pointer under it.

The tray's middle button: an attempt to count every quick press on
Windows (presses and double clicks instead of releases, a longer queue)
did not help and was taken out again; see below.

## Settings named as other programs name them (done)

The settings page uses short names, with a faint line below only where
the name cannot say it all: "Global toggle key", "Toggle on tap only",
"Turn on at startup", "Stay off after screen lock", "Block keyboard
typing", "Exclusive game controller access", "Active devices" (chips
"all except ticked" and "only ticked"), "Learning mode threshold",
"Axis button hysteresis", "Velocity step", "Extra MIDI outputs",
"Virtual raw MIDI ports", "Key lighting (OpenRGB)", "OpenRGB address",
"Key colours", "Open window at startup", "Check for updates", "Show
control names", "Interface scale", "Frame rate limit", "Background frame
rate limit", "Your profiles", "Factory profiles", "Configuration
folder". "State control" is "On / Off", and the knob settings have a
section of their own, "Virtual knobs": "Step size", "Turn time",
"Pointer travel per turn", "Lock pointer while turning", "Anchor pointer
at knob ends" (the section's swell time and Shift's fine share went later;
see below).

The colours of the lights have labels of their own in the window
(`Colours.Named` gives `Label` beside `Name`); the names in
`settings.toml`, and every other key and value there, are as they were.

## The window keeps its size (done)

`window.json` also keeps the window's size (`size`, as the window reports
it, while neither maximized nor minimized) and whether it was maximized.
The window is given its size while still hidden, then its place, and is
maximized once shown if it was. With the display scaled, the size a
window is asked for and the size it reports can be apart by the scale,
differently on each system and library version; so the hidden window is
asked once, what it reports read back, and asked once more by that
ratio (`Reask`) where the two differ. The size kept is always the one
reported, so it cannot drift from start to start. The size is kept
within the monitor and above the window's smallest.

Tests: `TestWindowSize`.

## Simpler knobs, quieter choosing, a calmer status bar (done)

Knob keys do one thing each. `step = "up"` moves the knob a step on every
press and nothing more while held; `turn = "up"` moves it while held,
at one even speed (`turn_time` for the travel, 1000 ms as HIDI comes),
and a tap barely moves it. Turning keys held together count each way
once: up and down at once leave the value where it is. The old `turn` did
both, a step at once and on after 300 ms. The editor offers "step ▲▼◀▶"
and "turn ↑↓←→"; key caps show the triangle or the arrow. Swelling keys
(`swell = true`, `knobs.swell_time`) are gone, and so is the fine share
of the pointer's movement while Shift is held (`knobs.fine`): Shift is a
key like any other. Nothing of development builds is read in any special
way: compatibility is with the last release, 2.0.1, which had no knobs, so
`swell`, `knobs.swell_time` and `knobs.fine` are unknown settings like any
other.

`window.remember_place`, on as HIDI comes ("Remember window position and
size"): off, the window opens at its usual size in the middle and notes
nothing of its place. The start reads it from the settings file; while
running the window follows the settings in use.

On the profile page, pressing a control on the device chooses nothing
while any field is typed in, and a key held when the typing ends does not
choose either: only a new press does. Every field says so through the
kit (`field` marks the frame; `typingAny` reads it), so a field added
later needs nothing of its own. "Select on press", left of "Reset" in the
header (left of Undo where there is no Reset), turns choosing by pressing
off; it is kept in `window.json` (`no_press_choice`). Building a
combination takes presses either way.

The key to the profile colours is no longer kept at the foot of the
page: it follows the last card, at the foot where the cards leave room,
and otherwise only seen by scrolling to the end of the list.

The status bar's right end is what is known of new releases; the
warnings stand left of it in the order they came up, so a new one joins
on the left and none moves.

Tests: `TestKnobTurnHeld`, `TestKnobStepHeld`, `TestKnobMovesWithTime`,
`TestKnobs`, `TestKnobMistakes`.

## A fixed foot, a header that says, linear turning (done)

- The key to the profiles' colours (`drawFoot`) stays at the bottom edge
  of the page of cards and never moves: the cards pass over it, and the
  list scrolls far enough for the last card to leave all of it in sight.
  Whatever the foot gets later goes in `drawFoot`, within `footH`.
- The profile page's message line, with "Customise Default", "Edit yours"
  and "Customise for specific device", is the header's second line and
  stays in sight while the page scrolls. "Select on press" is now "Auto
  select on activity", at the right of that line, below the save button.
- The "controlled by" tags of a virtual knob are only to be seen: lit
  while their key is held, never chosen by a click or a press.
- Hover notes have the same room above the capitals of the first line as
  below the last line's baseline, taken from the font (`inkLines`).
- Settings: the first section is "General"; "Toggle on tap only" says
  "holding the key passes it to the system".
- A turning key moves its knob at one speed, `turn_time` for the travel
  (1000 ms as HIDI comes): it no longer starts slow and speeds up. Keys
  held together count each way once, and up and down cancel out.
- Tray: the middle button is back to the release of a click, the queue to
  4; the menu shows only the line with the state and how many
  instruments there are, not one line per instrument.
- The main page always shows "other keys" under a keyboard's drawing,
  before the first such key has come.

Tests: `TestKnobTurnHeld`, `TestKnobTurnWaysTogether`, `TestViewOf`.

## Touchpad position or movement, toggled grips, the right button

Agreed with the user; compatibility is with 2.0.1, which has no knobs.
Implemented as planned below; the setting is `knobs.right_button_releases`.

- **A knob says how a touchpad moves it**: `touchpad = "movement"` (as HIDI
  comes) or `"position"`, for an XY knob whose values are not endless.
  Movement: every mouse and touchpad moves it by how far they move, the
  finger's place counts for nothing. Position: only a touchpad that tells
  where the finger is moves it, to that place; a mouse never does, and with
  no such touchpad the knob is not moved by the pointer at all. The editor
  shows the choice on XY knobs ("moves like a mouse", "sets position"),
  greyed out while a value is endless, and warns when no touchpad that
  reports position is connected (the snapshot lists them).
- **A grip is held or toggled**: `{ knob = "pad" }` grips while the key is
  held, `{ knob = "pad", grip = "toggle" }` takes the pointer at a press
  and gives it back at the next. The editor: "with the pointer", then
  "while held" or "on/off".
- **On release** (was "let go"): "stays" or "returns", in the file
  `release = "stay"` or `"return"`. It applies when a grip ends: the key is
  let go, a toggle is turned off, the right button gives the pointer back;
  with `position` also when the finger is lifted. With movement, lifting a
  finger is nothing.
- **Right mouse button releases the pointer** (`knobs.right_button_releases`,
  on as HIDI comes): while a knob holds the pointer, a right click ends
  every grip: a toggle is off, a held key grips again only at its next
  press. The press and its release do not reach the system: on Linux the
  mouse stays grabbed until the button is up, on Windows a low-level mouse
  hook drops both while the pointer is held. Only the right button: on
  Windows a tap on a touchpad is a left click. Turning HIDI off also ends
  every grip; nothing else needs to.
- **Which pointers are taken**: on Linux, while only knobs with `position`
  are gripped, only touchpads are taken and other mice stay the system's;
  otherwise every pointer. On Windows every pointer is held either way.
- **Lights**: a toggling key lights X in red and Y in green as now while
  the grip is on, at a third of that while it is off.
