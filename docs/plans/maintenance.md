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
