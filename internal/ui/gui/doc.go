// Package gui is HIDI's window: the instruments and their state, a
// keyboard that shows what is played, the log, the settings, and a page
// for each profile on which it is changed.
//
// The window is a client of the running HIDI over the control socket, like
// the terminal views, so closing it stops nothing. It is drawn with raylib,
// which is loaded as a shared library without cgo; that works on 64-bit
// Linux and Windows only, so on other systems, in a build with cgo turned
// on, and in one with the tag headless, [Run] reports that there is no
// window.
//
// The files whose names do not end in _raylib hold what does not draw:
// the state the window shows, the log with its filter, the editing of a
// profile file and of a line of text, the geometry of the keyboards and
// the colours. Apart from those that open files and folders on the
// desktop and those that stand in for [Run] where there is no window,
// they have no build constraint, and their tests run everywhere.
package gui
