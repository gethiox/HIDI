// Package rtpmidi sends MIDI over a network as RTP-MIDI, which macOS, iOS and
// iPadOS have built in ("network session") and other systems get from
// programs such as rtpmidid.
//
// Every instrument sends to one session, and every program and device that
// takes part in it receives all of them. A session is made up of three
// things:
//
//   - Invitations, Apple's part of the protocol: one side invites the other,
//     on two UDP ports that follow each other, the first for the session
//     itself and the second for MIDI. HIDI accepts whoever invites it, and
//     invites the addresses in the settings, again and again until somebody
//     is there.
//   - MIDI as RTP packets (RFC 6295), each with a journal that makes up for
//     packets that got lost; see journal.go.
//   - An announcement on the local network, for which see package mdns.
//
// HIDI only sends. MIDI from the other side is not looked at.
package rtpmidi
