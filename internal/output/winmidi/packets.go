package winmidi

// wholePackets returns the MIDI packets at the start of words that fit into
// most words. A packet of MIDI 2.0 messages, of type 4, is two words, and any
// other that HIDI sends is one.
func wholePackets(words []uint32, most int) []uint32 {
	end := 0
	for end < len(words) {
		next := end + 1
		if words[end]>>28 == 4 {
			next++
		}
		if next > most || next > len(words) {
			break
		}
		end = next
	}
	return words[:end]
}
