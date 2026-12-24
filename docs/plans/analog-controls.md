# Emulated analog controls (knobs, glides, XY pad)

Plan for gethiox/HIDI#59: controllers and pitch bend that move smoothly
from keys and the pointer, for players without hardware knobs (a laptop on
the go). Agreed with the maintainer on 2026-12-09.

**Done, and released in 2.1.0.** This is the record of how it came to be,
kept for the reasons behind it; it is not kept up to date. The plan comes
first as it was agreed, then "Status" with what was changed on the way, the
names in the files among it: read the last sections for how things ended up.
What HIDI does now is in the [guide](../guide.md#virtual-knobs) and the
[configuration reference](../configuration.md#virtual-knobs).

Among the later changes (see "The maintainer's third look"): swelling keys
and Shift's fine pointer movement were removed, and the old `turn`, a step
on a tap and on while held, became two roles: `step` and `turn`.

## What exists

- A key bound to `cc` sends 127 while held and 0 when released; a key
  bound to `pitch_bend` bends fully while held. There is no latch, no fixed
  value and no glide.
- An axis already has everything a knob needs on the way out: centred or
  one-sided values, rest positions, the rate limiter (`axis_rate`),
  learning mode, the controller bars on the card ("output"), and values
  kept at full resolution in the engine.
- Mice play no part: on Linux they are devices HIDI leaves alone and
  `Node.Read` drops relative axes; on Windows Raw Input is registered for
  keyboards only.

## The core: a knob is an axis whose position HIDI keeps

A knob is a virtual axis. Its position lives in the engine, is moved by
keys or the pointer, and goes out through the same path as a real axis,
so everything an axis has, a knob has. Its value stays when the layout
changes (knobs belong to the profile, not to a layout) and when HIDI is
turned off and on, unless `output.reset_controllers` says otherwise.

Time-based movement (a held turn key, a glide back to rest, a swell) is
driven by a timer of the session, as the axis limiter already is; the time
comes in with the events, so the engine stays deterministic and testable.

### Profile format

```toml
[knobs.cutoff]
cc = 74                  # or pitch_bend = true
start = 64               # where it starts; the middle for a centred knob
centered = false         # true: rests in the middle (pitch bend always does)
release = "stay"         # "stay" (default) or "rest": back to rest when let go
glide = "150ms"          # how long a move to a new value or back to rest takes
output = "absolute"      # or "relative": see Endless encoder below
encoding = "offset"      # for relative: "offset", "twos", "signed"

[knobs.pad]              # an XY knob: two values moved together
x = { cc = 74 }
y = { cc = 71 }
release = "stay"

[[layout]]
name = "Piano"
[layout.bindings]
KEY_F1 = { knob = "cutoff" }                  # hold and move the pointer
KEY_F2 = { knob = "cutoff", turn = "up" }     # moves up while held, faster the longer
KEY_F3 = { knob = "cutoff", turn = "down" }
KEY_1  = { knob = "cutoff", set = 0 }         # jumps (glides) to a value on press
KEY_F5 = { knob = "pad" }                     # hold: the pointer, or the touchpad, moves X and Y
KEY_F6 = { knob = "swell", swell = true }     # rises while held, falls when let go
```

`release`, `glide` and the output options belong to the knob; a binding
may override `release` and `glide` for itself (a key that springs a knob
back, another that leaves it). Knob names are letters, digits and `_`.

### Small additions to existing bindings (no knob needed)

- `cc = 64, latch = true`: a tap switches between 0 and 127 (or `value`),
  the next tap back; the key lights while latched. (Today a `cc` key is
  only momentary.)
- `cc = 1, value = 90`: the value sent while held (or latched) instead of
  127.
- `pitch_bend = true, glide = "120ms"`: a key's bend ramps over the time
  instead of jumping, and back on release.

## Inputs

### Keys alone (phase 1)

- `turn = "up" | "down"`: one step on a tap (`knobs.step`, default 1/16 of
  the travel), and while held a movement that speeds up (`knobs.speed`:
  full travel in about 2 s at the start, 0.5 s after a second of holding).
- `set = N`: on press the knob goes to N, gliding if the knob has a glide.
- `swell = true`: while held the knob rises over `knobs.swell` (default
  1 s) to its end, and falls back over the same time when let go;
  the "expression from a plain key" idea, also for channel pressure later.

### The pointer (phase 2)

While a knob key is held, the pointer turns it; several held knob keys
turn together with one movement.

- Single knobs follow vertical movement only (up increases); XY knobs
  follow both. No wheel and no two-finger scrolling.
- Settings (`[knobs]`, beside `step`, `turn_time` and `swell_time` of
  phase 1): `travel`, the pointer movement for the full travel in device
  counts (default about 600, so a laptop touchpad's height turns a knob
  most of the way); `fine`, the share used while Shift is held (default
  0.1); `hold_pointer` (default true): the pointer stays still while a
  knob turns.
- The mouse is not an instrument. The manager collects movement from every
  pointer and hands it to the instruments that have a knob key held: a
  device stays its own MIDI device, and a knob on keyboard A can be turned
  with the touchpad.
- Linux: `Node.Read` keeps `REL_X`/`REL_Y` for pointer nodes (dropped for
  instruments as now). Mice and touchpads are opened as pointers, not
  instruments. A touchpad reports absolute positions (`ABS_X`/`ABS_Y`,
  `ABS_MT_*`, `BTN_TOUCH`); relative movement is the difference between
  reports while a finger is down. Holding the pointer still is
  `EVIOCGRAB` on the pointer nodes while a knob key is held, let go on
  release.
- Windows: Raw Input registered for mice too (`RIM_TYPEMOUSE`, input
  sink) for the movement. Holding the pointer still is a low-level mouse
  hook that swallows movement while a knob key is held, as the keyboard
  hook swallows keys. To verify: whether Raw Input still reports what the
  hook swallowed; if not, the hook's own positions against the held
  cursor give the movement.

### The touchpad as an XY pad (phase 3)

While an XY knob's key is held, the finger's absolute position on the
touchpad sets X and Y directly (Kaoss-pad style): left edge 0, right edge
127, bottom 0, top 127. Lifting the finger leaves the values, or returns
them to rest with `release = "rest"`. Where no absolute reading is to be
had, the relative pointer movement moves X and Y instead.

- Linux: absolute positions are in the touchpad's evdev node, with their
  ranges (`EVIOCGABS`); the node is grabbed while the key is held, so the
  pointer does not move.
- Windows: a precision touchpad is a HID digitizer (usage page 0x0D,
  usage 0x05). To research: whether Raw Input delivers its contact reports
  to a program in the background, and how that sits with the mouse hook.
  Relative movement is the fallback.

## Output

- **Glide and smoothing.** A knob's value goes out at the limiter's rate,
  moving toward its target over `glide`; with no glide, at once. Pitch
  bend glides are the main use, controllers may glide too.
- **Endless encoder (relative output).** With `output = "relative"` a knob
  sends changes instead of positions, as a DAW's "relative" controller
  mode expects, so a DAW parameter changed elsewhere never jumps: `offset`
  (64 plus the change, the common "binary offset"), `twos` (two's
  complement: 1 to 63 up, 127 down to 65 down) or `signed` (bit 6 the
  direction). One message per step of the limiter, the change clipped to
  63. `release` and `set` mean nothing for such a knob.
- **14-bit controllers** (not planned now; see the note below).

## Showing it

- **Card.** An emulated controller is marked in the "output" list: its bar
  in yellow with a knob mark in front of its name, a level line always
  drawn (so 0 and the middle are seen too), and pitch bend from the middle.
  An XY knob is two bars, X and Y. The "input" side shows a held knob key
  lit, and the pointer's movement while it turns.
- **Profile page.** Knobs as a new kind of action: choose a knob, or make
  one (controller or pitch bend, start, centred, release, glide, output);
  the key's role (turn, set, swell, pointer). A list of the profile's knobs
  with their bindings.
- **Lights.** A knob key's brightness follows its knob, as the velocity
  keys do; a latched `cc` key is lit while latched.
- **Tray icon.** While a knob moves, the middle key of the icon (the "D")
  shows its value in the yellow of learning mode, and for 2 s after the
  last move; then the icon is as before. A controller fills the key from
  the bottom; pitch bend from the middle up or down; an XY knob splits the
  key, X on the left half and Y on the right. A level line is always drawn,
  so a value at 0 or in the middle is seen. The icon is already drawn by
  HIDI at any size (`icon.Render`), on Linux sent as a pixmap and on
  Windows made with `CreateIcon`, so nothing is drawn beforehand: the value
  is rounded to the rows of the key at the size drawn (about 8 to 12 rows
  at tray sizes), an image is drawn once per row and size and kept, and
  the icon changes only when the row changes, at most 10 times a second.
  The running HIDI tells the tray the last moved knob in its snapshot
  (instrument, kind, value or values, when).

## Phases

1. Engine: knobs, `[knobs]` in the profile format and the configuration
   reference, keys alone (`turn`, `set`, `swell`), glide, release, latch
   and `value` on `cc` keys, glide on key pitch bend, relative output.
   Tests in `engine` and `config`.
2. The pointer on Linux and Windows, the settings, holding the pointer
   still. Tests with a uinput mouse in the VM; Windows tried by the
   maintainer.
3. The touchpad as an XY pad (absolute), with the relative fallback.
4. The window (card, profile page), the lights and the tray icon.
5. Review, README, roadmap.

## Decided against, for now

- The wheel and two-finger scrolling as knob input.
- LFOs.
- Changing the factory profiles: knobs are for profiles of one's own.

## Note: 14-bit controllers in MIDI 1.0

MIDI 1.0 controllers are 7-bit, but the specification pairs them: a
controller 0 to 31 is the coarse half (MSB) and the one 32 higher (32 to
63) the fine half (LSB) of one 14-bit value (16384 steps). The MSB is sent
first; a receiver that knows the pair combines them, one that does not
reads the MSB alone and still works. Pitch bend is 14-bit by itself, and
RPN/NRPN carry 14-bit values to parameters by number. Support is uneven:
many hardware synths and some DAWs (REAPER has 14-bit controller lanes
and learning; others read only the MSB). MIDI 2.0 has 32-bit controllers.
A pointer is fine enough for it, so it can come later as an output option
of a knob (`resolution = 14`, only for controllers below 32), not now.

## Status

### Phase 1 (done)

- Engine (`internal/engine/knob.go`, `engine.go`): `Profile.Knobs`,
  `KnobAction` with the roles grip, turn, set and swell; `release` and
  `glide` per knob and per key; endless knobs with the three encodings.
  Glide is a property of what is sent (a target), so it serves knobs, key
  pitch bend, `cc` keys and axes alike: a move starts an even ramp from
  where the value is to the new one over the glide, and a new move
  restarts it from where it is, so continuous movement is smoothed and
  arrives exactly one glide after it stops. `cc` keys have `latch` and
  `value`. Time comes in with events and `Engine.Tick(now)`; the session
  calls it at the profile's `axis_rate` while `Engine.Moving()`.
- Behaviour decided on the way:
  - A turning key steps on press; held, it moves on after 300 ms at
    `4 × turn_time` for the travel, speeding up to `turn_time` over a
    second.
  - A swell falls back when its last key is let go and no other key
    holds the knob; any press stops the fall.
  - Changing channel: a pitch-bend knob rests the old channel's bend, and
    every knob that was moved sends its place on the new channel. Layout
    changes leave knobs alone.
  - Turning HIDI off: knobs follow `reset_pitch_bend` and
    `reset_controllers`; what is kept stays where it was last sent, and
    glides stop there.
  - A latched controller is switched off by a change of channel or layout
    (it would be stuck otherwise), and kept, or rested, on turning off as
    other controllers are.
  - `latch` and `value` are for keys only; endless knobs refuse `set`,
    `swell`, `release = "rest"` and glides.
- Profile format (`internal/config/knob.go`): `[knobs.NAME]`, read before
  the bindings so that `set` is written in controller (0-127) or bend
  (-8192 to 8191) units.
- Settings: `[knobs]` `step` (8), `turn_time` (500 ms), `swell_time`
  (1000 ms), also on the settings sheet.
- Window: knob values are listed with the controllers on the card (not yet
  marked); the profile page keeps `latch`, `value` and `glide` when it
  rewrites a line, and shows a knob's key as "knob NAME", changed in the
  file only.
- The grip role holds a knob; the pointer turns it since phase 2.

### Phase 2 (done)

- Engine: `Engine.Gripped()` and `Engine.Turn(now, dx, dy)`, in parts of
  the travel, right and up positive; a knob of one value follows dy, an XY
  knob both; Shift (either) scales by `Pace.Fine`.
- Input: evdev reports `REL_X`/`REL_Y` as relative events (wheels still
  dropped); a touchpad by itself (finger, touch, left button, ABS X/Y)
  counts as a mouse. `input.Follower` is a device that reports its
  movement only while asked.
- Manager (`internal/instrument/pointer.go`): a pointer hub. Instruments
  tell it whether they grip a knob (after every event, tick, apply);
  mouse-type devices are told when that changes. While something grips, a
  parked mouse reads its input as it comes (otherwise it is still drained
  every 500 ms), and hands movement to the hub; the hub gathers it per
  gripping instrument, which turns its knobs on its own goroutine. Mouse
  counts are divided by `travel`; a touchpad's move (difference of
  normalised ABS X/Y while known, reset on `BTN_TOUCH` and on a new grip)
  counts as 600 across the pad. Relative events of non-pointing devices
  (a keyboard's pointing stick) are dropped.
- Holding the pointer: `regrab` grabs a following pointing device unless
  `hold_pointer = false`. On Linux that is `EVIOCGRAB`, deferred by the
  node while a button or finger is down.
- Windows (`internal/input/rawinput/pointer_windows.go`): one "Pointer"
  device for the system's pointer. `Follow(true)` installs a low-level
  mouse hook on its own thread; the hook reports `pt − last` and, while
  grabbed, swallows the move so the cursor stays at `last`. Raw Input was
  not used: what the hook swallows Raw Input never sees. Not verified on
  real hardware yet; at the screen's edge the held movement is clipped.
- Settings: `[knobs]` `travel` (600), `fine` (10 %), `hold_pointer`
  (true), also on the settings sheet.

### Phase 3 (done)

- Engine: `Engine.Touch(now, Touch)`: the finger's place (`At`, per axis
  as far as `Known`) places gripped XY knobs that are not endless;
  `Lifted` returns them to rest where the gripping key, or else the knob,
  says `release = "rest"`. The finger's movement (`Move`) turns the other
  gripped knobs (one value, or endless) as `Turn` does, Shift included;
  the place ignores Shift.
- Manager: the hub gathers a touch per gripping instrument beside the
  mouse's movement (`pointerHub.touch`); the session takes both and calls
  `Turn` and `Touch`. A touchpad's ABS X/Y place (a 5 % strip along each
  edge counts as the edge; Y counts from the bottom) and move;
  `BTN_TOUCH` 0 lifts. Relative movement of a device within 100 ms of
  its last absolute report is dropped: on Windows the pointer reports
  both for one finger.
- Linux: nothing new below the session; the touchpad node already
  reports ABS X/Y and `BTN_TOUCH` and is grabbed while following.
- Windows: the Pointer has a message-only window and, while it follows,
  registers Raw Input for precision touchpads (page 0x0D, usage 0x05,
  `RIDEV_INPUTSINK`), removed again when it stops. Reports are read with
  hid.dll (`HidP_GetUsageValue`, `HidP_GetUsages`) by the finger
  collections the touchpad declares (X/Y ranges from the value caps); the
  contact count, for touchpads that send a frame in several reports. One
  finger is followed, the first put down; another takes over once it is
  lifted, or after 250 ms unreported (`touch.go`, tested on every
  system). Not verified on real hardware: whether Raw Input delivers the
  reports in the background as documented (the program in front must not
  have asked for them itself), and the report parsing on real touchpads.
  A touchpad that is not a precision touchpad moves XY knobs relatively.

### Phase 4 (done)

- Card (`gui/shapes.go`, `run_raylib.go`): a controller a knob sends is
  lettered in yellow (`colKnob`), with a small dial before its name, a
  white line at its level and a hint; the two values of an XY knob are
  marked X and Y (`SendLabel`, `KnobHint`, `KnobAt`). The snapshot's
  `Sent` list already names the knob (`Knob`, `Y`).
- Lights: `Engine.Level(action)` gives a key's level: a knob's position
  (the key's own axis for an XY turning key, else the middle of the two;
  0.5 for an endless knob), and 1 or 0 for a latching `cc` key.
  `Scene.Levels` carries it beside the keys; `Colours.Knob` (`knob`,
  orange) lights a knob's keys dim to bright, and a latched key is lit as
  playing. The session paints again when a tick or the pointer sent
  something.
- Tray icon (`assets/icon/meter.go`, `ui/tray`): the middle key of the
  icon shows a knob's value in yellow while it moves and for two seconds
  after (`meterHold`), redrawn at most every 100 ms: a controller fills
  from the bottom, a pitch bend from the middle, an XY knob splits the
  key. The tray finds the moving knob by comparing the knob controllers
  of one snapshot with the last (`knobWatch`), so the snapshot needed no
  field of its own. Drawings are cached (`ViewIcon`, 1024 at most) and
  an icon is drawn anew only when it looks different at 64 px.
- Profile page (`gui/knobs.go`, `profile_knobs_raylib.go`, config
  `knobedit.go`): `RoleKnob` with a `KnobKey` (knob, role, direction,
  set as the profile writes it); a key's own `release` and `glide` are
  kept in `More`. The chosen control has a row of knobs and "New knob"
  (the first controller the profile does not send), and for a knob's
  control the ways it moves it, with the value of `set`. "Knobs" below
  lists each knob: one value or XY, absolute or endless (with its
  encoding), what each value sends and where it starts, release, glide,
  the controls that move it (a click chooses one), and "Remove", which
  takes the knob's bindings with it. `config.PutKnob` writes a knob's
  table in one checked edit (a controller that becomes the pitch bend
  loses its start in the same change), keeping lines and notes in place;
  a new table goes behind the last knob or before the first layout.
  `config.RemoveKnob` takes a table out. Renaming a knob, and a key's own
  release and glide, stay in the file.

### Phase 5 (done)

- Review of the whole branch, and its fixes: a knob changed on the
  profile page takes the controls bound to it along in one change (a set
  value keeps its place on the travel, a direction or swell the knob no
  longer has becomes one it has, an endless knob's keys lose their own
  release and glide), instead of being refused; a swell let go while
  another key holds the knob falls back once that key is let go; the
  knobs' clock never goes back for an event stamped before the last tick;
  the card shows where a knob starts before it sent anything (the
  snapshot's `Value` of a knob is where it stands); knobs moved by a
  control of another part are left to the file; Windows touchpad ranges
  below zero are read with their sign.
- README: knobs under "Playing", the card, the settings, the profile page,
  the lights, the icon, and Windows. Roadmap: "Since 2.0", the limits, and
  what is not checked on real hardware.
- Left for the maintainer's tests on Linux and Windows; then any changes,
  then a pull request when asked.

### After the first tests on Windows (done)

- The pointer did not turn knobs while it was held, and a grip again
  often made the value jump down. The low-level mouse hook tells places in
  physical pixels, while `GetCursorPos` tells a program unaware of the
  display's scaling scaled ones; the first place came from the one, the
  next from the other. With scaling above 100 % the first movement after
  a grip was off by a share of where the pointer stood, and while held,
  every movement, which pinned the knob at an end. The pointer now starts
  from the first place the hook tells (`cursor`, tested on any system).
- The tray shows a knob while a key holds it (`Held` in the snapshot) and
  is as before as soon as none does; a key tapped between two snapshots
  shows for half a second (`Presses`). A knob gliding back after its key
  was let go is not shown.
- The knob's bar vanished from the card when a control sent the knob's
  controller: of two entries for one controller the first was kept, the
  control's. A knob is now always listed as itself. It happened easily: a
  new knob took controller 1 where free, and so did the first click that
  made a control a controller; that click now takes one no knob sends.
- Profile page: the line of buttons at the top stays while the page
  scrolls; each knob has a "now" bar from the device that plays with the
  profile (the unsaved profile, as previews go to HIDI), or where it
  starts without one; the chosen control's rows keep the room of their
  largest form, and so does a knob (an endless knob's "let go", a single
  knob's second value), so that nothing moves below as things change.
- Combinations are made only with "+ Combination": a press with Ctrl,
  Shift, Alt or Win held chooses one the profile has, or else the key
  alone. A new one is written as "nothing" at once and stays listed until
  Ctrl + right click or "Take the combination out" removes it from every
  layout; "make it do nothing" keeps its line.
- Windows tests: `TestPointerFollowsAndHolds` moves the pointer with
  `SendInput` and checks what is reported free, held and followed again;
  it skips where no movement reaches the hook. It runs in CI's Windows
  job, which can now be started by hand for any branch
  (`workflow_dispatch`). Wine does not start in the development sandbox,
  and there is no KVM there for a Windows VM.

### After the second tests on Windows (done)

- A quick move and a quick grip could leave a constant offset in every
  later movement: the hook's first event while held was taken as where
  the pointer stood, but the cursor stays where it was held. The pointer
  on Windows is now read from Raw Input (`RAWMOUSE` counts, absolute
  devices differenced per device), and held with `ClipCursor` to one
  pixel, put back as it was on let go; no cursor position is differenced
  any more (`mouseMotion`, tested on any system). Its units are those of
  Linux: counts of the mouse. `TestPointerFollowsAndHolds` checks exact
  counts for a quick move followed by slow ones the other way. On Linux
  evdev `REL_*` counts were already read with no bookkeeping.
- `knobs.anchor_pointer` (off by default): while a key grips a knob,
  movement past an end is kept and has to be taken back before the knob
  turns again (`turnBy`, `past`), for as long as the grip lasts.
- The tray shows the knobs that keys hold as bars over its keys: up to
  three of one value on the white keys, in yellow, in the order they were
  taken hold of, a bar as wide as the middle key's top; the first XY knob
  on the black keys, X red and Y green. Others are not shown. The icon is
  as before as soon as no key holds a knob, whatever the knob does then:
  a knob let go of where it stays sent nothing, so the snapshot never
  said it was let go; the engine now counts holds (`KnobHolds`) and the
  session lists the controllers again when the count changes. `Presses`
  and the tap linger are gone.
- Profile page: a change no longer moves the device to the default
  layout: an engine for a changed profile of the same file takes over the
  layout by name, the octave, transposition, channel, velocity and chord
  (`Engine.Carry`). The device's layout has a white edge; the page keeps
  the layout chosen on it, in green. The knobs' "moved by" chips show as
  controls do (white edge chosen, lit while held) rather than green. The
  room for the chosen control is marked out while nothing is chosen.

### After the maintainer's look at the knobs and the editor (done)

- Each value of a knob moves and lets go as it says: `release`, `glide`,
  `output` and `encoding` belong to `KnobAxis`, so an XY knob can bend the
  pitch and spring back on X while Y is an endless controller. Written for
  an XY knob as a whole they are those of both values, unless a value says
  otherwise, which is how files written before read; the page writes them
  with the knob where both values are alike and with each value where not.
  The touchpad places the values that are not endless and turns those that
  are. A knob with an endless value is neither set nor swelled by a key; a
  key's `release` and `glide` go to the values that have a place.
- Naming: the page calls them virtual knobs, "Virtual Knobs" is the
  section, a new one is `vknob1`, `vknob2` and so on, and the keyboard
  profile's two are `vknob1` (the pitch bend) and `vknob2` (the modulation
  wheel). The file keeps `[knobs]`, so that nothing written is to be
  changed. Backslash is left to the system in Piano and Chromatic.
- Profile page: "single value" and "XY"; each value takes two rows, the
  first what it sends (pitch bend or controller, one or the other, the
  controller's number, centred, where it starts), the second absolute or
  endless with the three encodings, how it lets go ("stays", "resets") and
  its glide. Nothing disappears: what does not apply is greyed out where it
  stands and takes no click (`kit.grey`), a centred start shows 64, and a
  knob of one value keeps the empty room of a second. The control's row:
  the knobs in the orange of their key caps, "set" last, and the values to
  set to always there, greyed out while the control does something else.
  The "moved by" chips always say their layout.
- The card draws what a knob sends as any controller or pitch bend.
- The lights: a key of a knob is red for X and green for Y, each from dim
  at its start to full at its end, never dark; a knob of one value lights
  both by its value.

### The maintainer's second look (done)

- One frame of a wrong card on a change of channel: the snapshot could be
  taken between the instrument's new state and its new list of what it
  sends, so a knob's controllers were labelled as of another channel, the
  labels widened and the bars moved for a frame. A step of the
  instrument's goroutine (an event played, a tick, a turn, what the
  manager asked for) now gathers state, keys and controllers and writes
  them in one go (`runner.stage`, `begin`, `flush`). The same held for a
  new layout and its keys. The lights of a keyboard drawn in the window
  can still be a step ahead of the rest for a moment: they are read from
  the light itself; a colour a frame early moves nothing.
- Glides are a critically damped spring, the same as two one-pole
  smoothers in a row, rather than a straight line begun anew at every
  move of the control: with the pointer pushing a knob on past its end
  the line began anew at every report, and so crept towards the end and
  never got there while the pointer moved. Now the same end again keeps
  the glide's time, so the end is reached a glide's time after the knob
  got there, as rest is a glide's time after letting go; a moving control
  is followed a quarter of a glide's time behind, with no lurch where a
  new move begins (the speed carries over) and without going past where
  the control is (a speed towards the new place beyond the spring's own
  is cut). Half of a move is done in a fifth of the time, and the last
  third of a percent is put there at the glide's time. A Kalman filter
  would be for a measurement with noise; what a control says is what the
  user wants, and the spring is what smooths it with the least lag.
- Tray: Y of an XY knob is blue, apart from the green of HIDI on. The
  icon in the window's header shows the same bars (`tray.KnobWatch`).
- Profile page: "controlled by"; a value that bends the pitch shows no
  controller number ("—"); the pointer resting on absolute, endless and
  the three encodings says what each does.

### The maintainer's third look (done)

Compatibility is with 2.0.1, which had no knobs: nothing of development
builds is read in any special way.

- Knob keys do one thing each: `step = "up"` moves the knob a step a
  press, `turn = "up"` moves it while held at one even speed (`turn_time`
  for the travel, 1000 ms as HIDI comes). Turning keys held together count
  each way once, and up and down cancel out. Swelling keys
  (`swell = true`, `knobs.swell_time`) and Shift's fine pointer movement
  (`knobs.fine`) are gone.
- The "controlled by" tags are only shown, lit while their key is held.
- A knob says how a touchpad moves it: `touchpad = "movement"` (as HIDI
  comes) or `"position"`, for an XY knob whose values are not endless.
  With position only a touchpad that tells where the finger is places
  it; a mouse never does, and without such a touchpad nothing moves it.
  The editor names it the "pointer input type", "relative" or
  "absolute", and says "no supported devices detected" while no such
  touchpad is connected (the snapshot says whether one is).
- A grip is held or toggled: `grip = "toggle"` takes the pointer at a
  press and gives it back at the next; its key lights at a third while
  the grip is off. In the editor the control type "with the pointer" is
  "while held" or "toggle".
- "On release", `release = "stay"` or `"return"`, applies when a key is
  let go, a toggle is turned off, the right button gives the pointer
  back, and with position when the finger is lifted.
- `knobs.right_button_releases` (on as HIDI comes): while a knob holds the
  pointer, a right click ends every grip and does not reach the system.
  On Linux the mouse stays grabbed until the button is up; on Windows a
  low-level mouse hook drops the press and the release while the pointer
  is held.
- Which pointers are taken: on Linux, while only knobs with position are
  gripped, only touchpads; otherwise every pointer. On Windows every
  pointer is held either way.
- On Linux a device is grabbed only once none of its keys is down, so
  that the system sees every key it saw go down come up again. A
  touchpad holds BTN_TOUCH down while a finger is on it: a grip that
  begins while the finger is already moving the system's pointer takes
  the touchpad only when the finger is lifted, and until then the
  system's pointer moves too (the knob turns all the same). Grabbing at
  once would leave the system with a finger that never lifted. There is
  no way around this with the kernel's interfaces alone, so it stays.
- The editor: choices that are a detail of another (while held/toggle,
  relative/absolute, the three encodings, stays/returns) are lit in a
  quieter green than the main ones. The white line on a knob's bar marks
  where the page has it start, also once the knob has sent something;
  the bar and the number stay what it last sent.

### The file says what the window says (done)

The settings of a knob in a profile are named as the profile page names
them, so that what is read in one is found in the other; what came
before is written above as it was decided, and no file of a development
build is read any longer (v2.0.1 has no knobs):

| Before | Now | In the window |
|---|---|---|
| `touchpad = "movement"` / `"position"` | `pointer_input = "relative"` / `"absolute"` | pointer input type: relative / absolute |
| `output = "relative"` | `output = "endless"` | absolute / endless |
| `release = "stay"` / `"return"` | `on_release = "stays"` / `"returns"` | on release: stays / returns |
| `start = 64` | `starts_at = 64` | starts at |
| `grip = "hold"` | `grip = "while_held"` | while held / toggle |

`cc`, `pitch_bend`, `channel_offset` and `centered` are those of v2.0.1
and stay; `glide` and `encoding` (`"offset"`, `"twos"`, `"signed"`) were
already the window's words. In the code `engine.TouchMode` is
`engine.PointerInput`, with `PointerRelative` and `PointerAbsolute`.

Then the knobs themselves took the window's name for them, virtual knob,
"vknob" on the row that binds a key to one, and the window wrote
"centered" as the file does:

| Before | Now |
|---|---|
| `[knobs.NAME]` in a profile | `[vknobs.NAME]` |
| `{ knob = "NAME", … }` in a binding | `{ vknob = "NAME", … }` |
| `[knobs]` in settings.toml | `[vknobs]` |
| `step`, `travel`, `hold_pointer` there | `step_size`, `pointer_travel`, `lock_pointer` ("Step size", "Pointer travel per turn", "Lock pointer while turning") |
| colour `knob` under `[lights.colours]` | `vknob` |

`turn_time`, `anchor_pointer` and `right_button_releases` already said
what the window says. The snapshot the window reads from the service
still calls a key's role "knob": it is no file, and both ends are built
together.

### After 2.1.0

- Knobs have a `name` of the user's beside the key of their table, shown as
  `vknob1: "Filter"` and on the card of the instrument, and stand in the
  order of the file; "Rename" and ▲ ▼ on the profile page change both
  without touching a binding.
- A value of a knob, like a note, a controller, a pitch bend or a program
  change, can play on a fixed `channel`.
- A knob takes the room on the page that its mode needs, single value or XY.
  "endless" cannot be chosen while the pointer input type is "absolute".
- The pointer of a keyboard and a mouse in one device (Linux) turns knobs,
  and is passed on to the system otherwise.
