<p align="center">
  <img src="docs/hidi-logo.png" alt="HIDI logo" width="320">
</p>

# HIDI

HIDI turns computer keyboards and game controllers into MIDI instruments.
Every connected device becomes its own MIDI device that a DAW or a
synthesizer can use. Ultimate successor of [keyboard2000](https://github.com/gethiox/keyboard2000) and [keyboard3000](https://github.com/gethiox/keyboard3000) projects, overhauled in the ***future is now*** agentic era. 

**[Download](https://github.com/gethiox/HIDI/releases/latest)** ·
[Guide](docs/guide.md) ·
[Configuration reference](docs/configuration.md)

[![Latest release](https://img.shields.io/github/v/release/gethiox/HIDI)](https://github.com/gethiox/HIDI/releases/latest)
![Platforms](https://img.shields.io/badge/platform-Linux%20%7C%20Windows%2011-blue)
![Go version](https://img.shields.io/github/go-mod/go-version/gethiox/HIDI)
[![License](https://img.shields.io/github/license/gethiox/HIDI)](LICENSE)

![The window with a keyboard lit through OpenRGB and a flight stick](docs/images/gui.png)

## Features

- **Precise input handling logic** that will let you safely and reliably modify
  octave/transposition/channel while actively playing, no stranded pressed notes
  or wrong channel note emission should ever happen.
- **Any keyboard or game controller** (pad, flight stick, throttle, wheel,
  pedals) becomes a named MIDI device that can be plugged in and out at any
  time.
- **Virtual knobs.** Keys step, turn and set controllers or the pitch bend;
  you can control them with mouse movement as well, while a keyboard key is
  held or toggled on.
- **Ready to play.** Keyboards play notes in a piano layout; game
  controllers play notes on buttons and send controllers from axes, with
  the stick on pitch bend. No setup needed.
- **Heavily customizable.** Adjust global or device-specific mappings
  to your personal needs.
- **Profile editor.** Change what every key, button and axis does in the
  window, live, while you play.
- **Keyboards stop typing** while HIDI is on. A tap of Caps Lock turns HIDI
  off and on by default.
- **Key lighting** through [OpenRGB](https://openrgb.org): keys show what
  they play, notes that sound and the state of commands.
- **MIDI 2.0**, if you turn it on: axes and virtual knobs in full resolution.
- **Wireless.** HIDI can send to other computers and tablets over the network
  (RTP-MIDI), and on Linux to phones too as a Bluetooth MIDI device, from a
  Raspberry Pi without a screen for instance.
- **Serial port** on Linux: straight to a synthesizer, or through a
  microcontroller to USB.
- **Linux and Windows 11.** On Windows HIDI uses Windows MIDI Services (preview).

## Installing

Download the archive for your system from the
[releases page](https://github.com/gethiox/HIDI/releases/latest), unpack
it and keep its files together.

**Linux:** HIDI needs read access to input devices. Install the udev rule
that comes with it:

```bash
sudo cp 70-HIDI.rules /etc/udev/rules.d/
```

```bash
sudo udevadm control --reload
```

```bash
sudo udevadm trigger --subsystem-match=input --subsystem-match=misc
```

**Windows:** Windows 11 25H2 or later. `HIDI.exe` is not signed:
SmartScreen may warn on the first start ("More info", "Run anyway").

More in the [guide](docs/guide.md#installing).

## Using it

Start HIDI. The window opens and an icon appears in the tray.

1. Turn HIDI on: tap **Caps Lock**, use the switch at the top of the
   window, or middle-click the tray icon.
2. In your DAW, choose the MIDI input `HIDI <your device>`.
3. Play. Tap Caps Lock again to use your keyboard as a normal input device.

Default keyboard control keys:

| Keys | Action |
|---|---|
| F1, F2 | Octave |
| F3, F4 | Transpose |
| F5, F6 | MIDI channel |
| F7, F8 | Velocity |
| F9 | Remember the held chord |
| F10 | Learning mode (easier analog axis mapping in DAWs) |
| F11, F12 | Layout |
| Esc | Silence everything (panic) |
| `` ` `` (held) | Pitch bend, mouse-controlled |
| 1 (held) | Modulation wheel, mouse-controlled |

Press both pairs at once to reset to the default value configured in the profile.  
In the Piano and Chromatic layouts, many keys keep working for the system.

Octave, transposition, channel, velocity and layout can also be changed with
the − and + buttons in the window.

## Common problems

| Problem | Fix |
|---|---|
| Windows: no MIDI device is created, HIDI is slow to quit | The Windows MIDI service hung. Run `taskkill /F /IM midisrv.exe` as administrator. See [details](docs/guide.md#if-midi-stops-working-on-windows). |
| Windows: two keyboards act as one | Windows cannot tell grabbed keyboards apart. Turn HIDI off, type on the keyboard you want to play, turn it on. |
| Some keys do not sound when several are held | The keyboard's key rollover: many keyboards report only certain combinations at once. See [key rollover](docs/guide.md#key-rollover). |
| Linux: no input devices detected | Install the udev rule above. `hidi devices` lists what HIDI sees. |
| Linux: DAW lists no HIDI device | Many DAWs read "real" MIDI devices only. See [DAWs under Linux](docs/guide.md#daws-under-linux). |
| Linux: a controller has fewer buttons or hats than on Windows | Linux supports 80 buttons and one hat. See [workarounds](docs/guide.md#many-buttons-and-hats-on-linux). |
| Anything else | `hidi doctor` checks the system step by step. |

Commands: `hidi --help`. Options: `hidi --headless --help`.

## Building

```bash
CGO_ENABLED=0 go build -o HIDI ./cmd/hidi
```

Go 1.27 or later, no C toolchain. See the
[guide](docs/guide.md#building-from-source) for release builds.

## License

GPLv3, see [LICENSE](./LICENSE).

The data of real input devices that the tests use comes from
[SDL](https://www.libsdl.org) ([zlib licence](./internal/input/evdev/testdata/sdl.txt))
and [libinput](https://gitlab.freedesktop.org/libinput/libinput)
([MIT licence](./internal/input/evdev/testdata/libinput.txt)).
