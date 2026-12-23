// Package ipc is the local control interface of a running HIDI: how
// "hidi status", "hidi off" and the interfaces talk to "hidi run".
//
// The running HIDI listens on a Unix domain socket in a directory only the
// user can enter. Windows has such sockets too, so the same code serves
// both systems.
//
// The protocol is one JSON object per line in each direction. A client
// sends one request per connection:
//
//	{"op":"status"}            answered with one snapshot
//	{"op":"on"}                turn HIDI on; answered with a snapshot
//	{"op":"off"}               turn HIDI off; answered with a snapshot
//	{"op":"toggle"}            the other state; answered with a snapshot
//	{"op":"learn"}             learning mode the other way; a snapshot
//	{"op":"device_toggle","id":"..."}
//	                           one device the other way; a snapshot
//	{"op":"device_command","id":"...","command":"octave_up"}
//	                           a command as a key of the device would
//	                           run it; id is the midi_name of one
//	                           instrument, or the id of all that share
//	                           it; a snapshot
//	{"op":"device_lights","id":"...","mode":"off"}
//	                           what is done with a keyboard's lights:
//	                           "on", "off" or "simulated"; a snapshot
//	{"op":"device_raw_midi","id":"...","port":2}
//	                           the Virtual Raw MIDI port of a device: a
//	                           number from 1, 0 to leave it to HIDI, or
//	                           -1 for none; a snapshot
//	{"op":"reload"}            look at the profile files now; a snapshot
//	{"op":"preview","file":"...","text":"..."}
//	                           use the text in place of a profile file
//	                           until the file changes; a snapshot
//	{"op":"settings","text":"..."}
//	                           go by these settings without saving them;
//	                           a snapshot
//	{"op":"current_settings"}  answered with the settings HIDI goes by
//	{"op":"watch","logs":20,"every_ms":16}
//	                           a snapshot now and after every change, at
//	                           most one per "every_ms", and with "logs"
//	                           the last so many log lines followed by
//	                           every new one, until the client closes
//	                           the connection
//
// A request line is at most 4096 bytes long, except for "preview" and
// "settings", which carry a file's text: the server tells them by their
// first bytes, so their "op" comes first and is written without spaces.
//
// Every answer is an object with one of "snapshot", "settings", "log" or
// "error" set. Fields may be added to the objects; a reader ignores what
// it does not know.
package ipc
