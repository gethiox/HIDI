<p align="center">
  <img src="docs/hidi-logo.png" alt="HIDI logo" width="320">
</p>

# HIDI

HIDI turns computer keyboards and game controllers into MIDI instruments.
Every connected device becomes its own MIDI device that a DAW or a
synthesizer can use.

[![Latest release](https://img.shields.io/github/v/release/gethiox/HIDI)](https://github.com/gethiox/HIDI/releases/latest)
![Platforms](https://img.shields.io/badge/platform-Linux%20%7C%20Windows%2011-blue)
![Go version](https://img.shields.io/github/go-mod/go-version/gethiox/HIDI)
[![License](https://img.shields.io/github/license/gethiox/HIDI)](LICENSE)

**[Download](https://github.com/gethiox/HIDI/releases/latest)** ·
[Guide](docs/guide.md) ·
[Configuration reference](docs/configuration.md)

![The window with a keyboard lit through OpenRGB and a flight stick](docs/images/gui.png)

## Features

- **Any keyboard or game controller** (pad, flight stick, throttle, wheel)
  becomes a MIDI device named `HIDI <device name>`. Devices can be plugged
  in and out at any time.
- **Ready to play.** Keyboards play notes in a piano layout; game
  controllers play notes on buttons and send controllers from axes, with
  the stick on pitch bend. No setup needed.
- **Virtual knobs.** Keys turn, set and swell controllers or the pitch bend;
  while a key is held, the mouse turns a knob or the touchpad acts as an XY
  pad.
- **Profile editor.** Change what every key, button and axis does in the
  window, live, while you play.
- **Keyboards stop typing** while HIDI is on. A tap of Caps Lock turns HIDI
  off and on; every device can also be turned off by itself.
- **Key lighting** through [OpenRGB](https://openrgb.org): keys show what
  they play, notes that sound and the state of commands.
- **Tray icon and window**, or a headless mode for machines without a
  screen, such as a Raspberry Pi with a USB MIDI interface.
- **Linux and Windows 11.** On Windows HIDI uses Windows MIDI Services,
  which is still a preview from Microsoft.

## Installing

Download the archive for your system from the
[releases page](https://github.com/gethiox/HIDI/releases/latest), unpack
it and keep its files together.

**Linux:** HIDI needs read access to input devices. Install the udev rule
that comes with it:

```bash
sudo cp 70-hidi.rules /etc/udev/rules.d/
```

```bash
sudo udevadm control --reload
```

```bash
sudo udevadm trigger --subsystem-match=input --subsystem-match=misc
```

Use the `-headless` archive on machines without a desktop.

**Windows:** Windows 11 25H2 or later. `HIDI.exe` is not signed:
SmartScreen may warn on the first start ("More info", "Run anyway").

More in the [guide](docs/guide.md#installing).

## Using it

Start HIDI. The window opens and an icon appears in the tray.

1. Turn HIDI on: tap **Caps Lock**, use the switch at the top of the
   window, or middle-click the tray icon.
2. In your DAW, choose the MIDI input `HIDI <your device>`.
3. Play. Tap Caps Lock again to get your keyboard back for typing.

Default keyboard keys:

| Keys | Action |
|---|---|
| Letter and number rows | Notes, piano layout |
| F1, F2 | Octave down, up |
| F3, F4 | Transpose down, up |
| F5, F6 | MIDI channel down, up |
| F7, F8 | Velocity down, up |
| F9 | Remember the held chord |
| F10 | Learning mode |
| F11, F12 | Previous, next layout |
| Esc | Silence everything |
| `` ` `` (held) | Pitch bend, moved by the mouse |
| 1 (held) | Modulation wheel, moved by the mouse |

In the Piano and Chromatic layouts, modifiers, Tab, Enter, Backspace,
Space, arrows, the navigation keys and media keys keep working as usual.

To change a mapping, click "Edit profile" on the device's card.

## Common problems

| Problem | Fix |
|---|---|
| The keyboard does not type | HIDI is on and has it. Tap Caps Lock, or run `hidi off`. |
| No instruments (Linux) | Install the udev rule above. `hidi devices` lists what HIDI sees. |
| Nothing arrives in the DAW | Look for the MIDI input `HIDI <device name>`. |
| Bitwig lists no HIDI device (Linux) | Bitwig reads raw MIDI devices only. See [Bitwig](docs/guide.md#bitwig-studio). |
| Windows: no MIDI device is created, HIDI is slow to quit | The Windows MIDI service hung. Run `taskkill /F /IM midisrv.exe` as administrator. See [details](docs/guide.md#if-midi-stops-working-on-windows). |
| Windows: two keyboards act as one | Windows cannot tell grabbed keyboards apart. Turn HIDI off, type on the keyboard you want to play, turn it on. |
| Linux: a controller has fewer buttons or hats than on Windows | Linux supports 80 buttons and one hat. See [workarounds](docs/guide.md#many-buttons-and-hats-on-linux). |
| Anything else | `hidi doctor` checks the system step by step. |

Commands: `hidi --help`. Options: `hidi --headless --help`.

## Coming from HIDI 1.x

HIDI 2 is a rewrite: no root needed, Windows support, a window, and its own
settings directory. HIDI 1.x configuration files are not read. HIDI 1.x
stays on the [releases page](https://github.com/gethiox/HIDI/releases).

## Building

```bash
CGO_ENABLED=0 go build -o HIDI ./cmd/hidi
```

Go 1.27 or later, no C toolchain. See the
[guide](docs/guide.md#building-from-source) for release builds.

## License

GPLv3, see [LICENSE](./LICENSE).
