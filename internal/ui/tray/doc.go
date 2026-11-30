// Package tray shows HIDI in the notification area of the desktop: an icon
// that tells whether HIDI is on, and blinks while HIDI is on and learning,
// and a menu to turn HIDI and its learning mode on and off. The icon that
// is part of HIDI also opens HIDI's window, with a click or from the menu.
// A click with the middle button always turns HIDI on or off.
//
// The icon is a client of the running HIDI, like the terminal views. It
// can be started before HIDI and outlives it; it then shows that HIDI is
// not running and waits for it.
//
// The part that talks to the desktop is a [Host], one per system:
//
//   - Linux: the StatusNotifierItem protocol over D-Bus, with the menu as a
//     com.canonical.dbusmenu object, which is what KDE, GNOME with its
//     AppIndicator extension, Xfce and the bars of Wayland compositors
//     understand.
//   - Windows: Shell_NotifyIcon.
//
// The icon is drawn by the program, so no image files are installed.
package tray
