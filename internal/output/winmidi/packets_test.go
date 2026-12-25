package winmidi

import "testing"

func TestWholePackets(t *testing.T) {
	one, two := []uint32{0x20903C64}, []uint32{0x40903C00, 0x40000000}
	var words []uint32
	for _, packet := range [][]uint32{two, one, two, two} {
		words = append(words, packet...)
	}
	for most, want := range map[int]int{1: 0, 2: 2, 3: 3, 4: 3, 5: 5, 6: 5, 7: 7, 256: 7} {
		if got := len(wholePackets(words, most)); got != want {
			t.Errorf("%d words of at most %d, want %d", got, most, want)
		}
	}
}
