package instrument

import "time"

// Answer returns once the manager and every instrument that keeps its
// device from the rest of the system have given a sign of life. It does not
// return while one of them is stuck.
//
// The other instruments are not asked: one may take its time to create its
// MIDI device, which waits for the MIDI service of the system, and does no
// harm meanwhile. One that keeps its device never waits that long.
func (m *Manager) Answer() {
	m.Status() // takes the lock of the manager and those of all instruments
	asked := map[*runner]uint64{}
	m.mu.Lock()
	for r := range m.running {
		if r.kept.Load() {
			asked[r] = r.asked.Add(1)
			r.poke()
		}
	}
	m.mu.Unlock()
	for {
		for r, n := range asked {
			if r.answered.Load() >= n || !r.kept.Load() || r.device.Err() != nil {
				delete(asked, r)
			}
		}
		if len(asked) == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}
