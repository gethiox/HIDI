package serialmidi

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gethiox/HIDI/internal/midi"
)

// driver runs the firmware's receiver on what it reads, and prints every
// message, as it came and as MIDI 1.0.
const driver = `
#include <stdio.h>
#include "receiver.h"

int main(void) {
  static sent_t sent;
  receiver_t receiver = {0};
  uint32_t words[2] = {0};
  for (int c; (c = getchar()) != EOF;) {
    unsigned n = receive(&receiver, (uint8_t)c, words);
    if (n == 0 || !is_message(words)) {
      continue;
    }
    uint8_t b[3];
    printf(n == 2 ? "%08x%08x" : "%08x", words[0], words[1]);
    if (midi1(&sent, words, b)) {
      printf(" %02x%02x%02x", b[0], b[1], b[2]);
    }
    printf("\n");
  }
}
`

// The firmware for the other end understands what HIDI sends.
func TestFirmware(t *testing.T) {
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("no C compiler")
	}
	source, err := filepath.Abs("../../../firmware/pico")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "driver.c"), []byte(driver), 0o600); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(dir, "driver")
	if out, err := exec.Command(cc, "-Wall", "-Wextra", "-Werror", "-I", source, "-o", program, filepath.Join(dir, "driver.c")).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	e := encoder{midi2: true}
	at := midi.From7(20)
	var line []byte
	line = append(line, 0x90, 3, 0) // the end of a frame it did not hear from the start
	for _, m := range []midi.Message{
		midi.NoteOn(1, 60, midi.From7(100)), midi.NoteOff(1, 60, 0),
		midi.ControlChange(0, 7, at), midi.ControlChange(0, 7, at+1), midi.ControlChange(0, 7, at+1), midi.ControlChange(0, 7, 0),
		midi.PitchBend(15, midi.ValueCenter), midi.PitchBend(15, midi.ValueCenter+1<<18), midi.ProgramChange(2, 9), midi.ControlChange(0, 0, midi.From7(3)),
	} {
		line = e.message(line, m)
	}
	line = e.sensing(line)
	broken := e.message(nil, midi.NoteOn(0, 1, midi.From7(1)))
	broken[2] ^= 0x10
	line = append(append(line, broken...), bytes.Repeat([]byte{5}, 40)...) // and one that never ends
	line = e.message(append(line, 0), midi.ChannelPressure(3, midi.From7(9)))

	run := exec.Command(program)
	run.Stdin = bytes.NewReader(line)
	out, err := run.Output()
	if err != nil {
		t.Fatal(err)
	}
	word := func(v uint32) string { return fmt.Sprintf("%08x", v) }
	want := []string{
		"40913c00" + word(midi.From7(100)&^0xFFFF) + " 913c64", "40813c0000000000 813c00",
		"40b00700" + word(at) + " b00714", "40b00700" + word(at+1), "40b00700" + word(at+1) + " b00714", "40b0070000000000 b00700",
		"40ef000080000000 ef0040", "40ef000080040000 ef0140", "20c20900 c20900", "20b00003 b00003",
		"40d30000" + word(midi.From7(9)) + " d30900",
	}
	if got := strings.Split(strings.TrimSpace(string(out)), "\n"); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
