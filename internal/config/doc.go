// Package config reads instrument profiles from TOML files.
//
// A profile file describes one instrument: which devices it applies to, its
// initial state, and its bindings. The format is documented for users in
// docs/configuration.md; [Parse] is the authoritative implementation.
//
// # Versioning
//
// Every file states the schema version it is written for, [Schema], and
// [Parse] reads that version and no other. A change to the format that
// would alter the meaning of released files must increase [Schema], and
// is where a HIDI that reads older files would begin; until the first
// release there is nothing to read but the one format.
package config
