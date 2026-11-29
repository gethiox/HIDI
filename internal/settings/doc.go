// Package settings holds HIDI's own settings and knows where HIDI keeps
// its files.
//
// Everything the user can change lives in one directory, named HIDI, in
// the place the system has for configuration: ~/.config/HIDI on Linux,
// %AppData%\HIDI on Windows.
//
//	settings.toml      HIDI's own settings: this package
//	profiles/factory/  the profiles HIDI comes with: package config
//	profiles/user/     the user's own profiles
//
// The settings are kept apart from the profiles: a profile says how one
// kind of device plays, the settings say how HIDI itself behaves. What
// HIDI notes for itself, such as which files it wrote and how the window
// was left, is kept in a state directory of its own, which nobody edits.
//
// On its first start HIDI fills the directory: it writes the settings
// with their defaults and the profiles it comes with. From then on the
// settings and the user's profiles are the user's, changed by hand or
// from the window; a settings file that is removed stays removed. The
// factory profiles are kept as this HIDI has them, at every start: they
// are there to be read and copied, not changed. A usual directory HIDI
// does not recognise, one it did not make, is moved aside to HIDI-old and
// made anew; one named by hand is left untouched.
package settings
