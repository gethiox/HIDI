package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/gethiox/HIDI/internal/instrument"
	"github.com/gethiox/HIDI/internal/output"
	"github.com/gethiox/HIDI/internal/settings"
)

// savedDevice is one device in the file of what was chosen for single
// devices, named as the manager names it.
type savedDevice struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Location string `json:"location,omitempty"`
	instrument.Prefs
}

// loadPrefs reads what was chosen for single devices. A file that is not
// there is no choice yet; one that cannot be read is said, and nothing of
// it is used.
func loadPrefs(path string, log *slog.Logger) map[string]instrument.Prefs {
	out := map[string]instrument.Prefs{}
	if path == "" {
		return out
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return out
	}
	var saved []savedDevice
	if err == nil {
		err = json.Unmarshal(data, &saved)
	}
	if err != nil {
		log.Warn("what was chosen for single devices cannot be read; they start as HIDI comes", "file", path, "error", err)
		return out
	}
	for _, d := range saved {
		out[instrument.DeviceKey(d.Name, d.Type, d.Location)] = d.Prefs
	}
	return out
}

// prefsWriter keeps what is chosen for single devices in a file, away
// from the manager's lock: the newest wins, written by one goroutine.
type prefsWriter struct {
	path string
	log  *slog.Logger

	mu      sync.Mutex
	pending map[string]instrument.Prefs
	busy    bool
	done    sync.WaitGroup
}

// save hands over what is to be kept. It returns at once.
func (w *prefsWriter) save(prefs map[string]instrument.Prefs) {
	if w == nil || w.path == "" {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pending = prefs
	if w.busy {
		return // the goroutine that writes takes the newest
	}
	w.busy = true
	w.done.Add(1)
	go w.write()
}

func (w *prefsWriter) write() {
	defer w.done.Done()
	for {
		w.mu.Lock()
		prefs := w.pending
		w.pending = nil
		if prefs == nil {
			w.busy = false
			w.mu.Unlock()
			return
		}
		w.mu.Unlock()
		if err := settings.WriteNote(w.path, encodePrefs(prefs)); err != nil {
			w.log.Warn("what was chosen for a device cannot be kept for the next start", "file", w.path, "error", err)
		}
	}
}

// wait returns once what was handed over is written.
func (w *prefsWriter) wait() {
	if w != nil {
		w.done.Wait()
	}
}

// encodePrefs writes the choices in a steady order, so that the same
// choices make the same file.
func encodePrefs(prefs map[string]instrument.Prefs) []byte {
	saved := []savedDevice{}
	for key, p := range prefs {
		parts := strings.SplitN(key, "\x00", 3)
		if len(parts) != 3 {
			continue
		}
		saved = append(saved, savedDevice{Name: parts[0], Type: parts[1], Location: parts[2], Prefs: p})
	}
	slices.SortFunc(saved, func(a, b savedDevice) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Type, b.Type), cmp.Compare(a.Location, b.Location))
	})
	data, _ := json.MarshalIndent(saved, "", "  ")
	return append(data, '\n')
}

// loadRawPorts reads which Virtual Raw MIDI port each device had; none
// where nothing is kept, or the file cannot be read, which is said.
func loadRawPorts(path string, log *slog.Logger) []output.RawMemory {
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	var ports []output.RawMemory
	if err == nil {
		if err = json.Unmarshal(data, &ports); err != nil {
			// HIDI 2.1.0 wrote an object: the name of each MIDI device,
			// without its prefix, and the number of its port, from 0.
			var places map[string]int
			if json.Unmarshal(data, &places) == nil {
				ports, err = nil, nil
				for _, name := range slices.Sorted(maps.Keys(places)) {
					ports = append(ports, output.RawMemory{RawDevice: output.RawDevice{Name: name}, Port: places[name] + 1})
				}
			}
		}
	}
	if err != nil {
		log.Warn("which raw MIDI port each instrument had is forgotten", "file", path, "error", err)
		return nil
	}
	return ports
}

// saveRawPorts keeps which Virtual Raw MIDI port each device had, for the
// next start.
func saveRawPorts(path string, ports []output.RawMemory, log *slog.Logger) {
	if path == "" {
		return
	}
	ports = slices.Clone(ports)
	slices.SortFunc(ports, func(a, b output.RawMemory) int {
		return cmp.Or(cmp.Compare(a.Port, b.Port), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Type, b.Type), cmp.Compare(a.Location, b.Location))
	})
	data, err := json.MarshalIndent(ports, "", "  ")
	if err == nil {
		err = settings.WriteNote(path, append(data, '\n'))
	}
	if err != nil {
		log.Warn("which raw MIDI port each instrument has cannot be kept for the next start", "file", path, "error", err)
	}
}
