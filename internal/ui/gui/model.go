package gui

import (
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gethiox/HIDI/internal/ipc"
)

// Levels are the levels a log line can have, least severe first, as HIDI
// names them.
var Levels = []string{"DEBUG", "INFO", "WARN", "ERROR"}

// levelRank orders the levels. A level with an offset, such as "DEBUG-4"
// or "INFO+2", ranks with its base.
func levelRank(level string) int {
	for i, Level := range slices.Backward(Levels) {
		if strings.HasPrefix(level, Level) {
			return i
		}
	}
	return 0
}

// maxLogLines is how much of the log the window keeps.
const maxLogLines = 2000

// Model is what the window shows. The goroutine that follows HIDI writes
// it, the one that draws reads it.
type Model struct {
	mu       sync.Mutex
	state    *ipc.Snapshot // nil while HIDI is not running
	arrived  time.Time     // when state arrived
	lines    []ipc.LogLine
	minLevel int
	// shown is what Log last made of lines, nil when it has to be made
	// anew.
	shown []ipc.LogLine
	// version counts the changes, so that the drawing side can tell
	// whether what it prepared is still current.
	version uint64
}

// SetSnapshot takes in the state of HIDI; nil for a HIDI that is not
// running.
func (m *Model) SetSnapshot(s *ipc.Snapshot) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state, m.arrived = s, time.Now()
	m.version++
}

// SnapshotAt returns the state of HIDI and when it arrived.
func (m *Model) SnapshotAt() (*ipc.Snapshot, time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state, m.arrived
}

// Snapshot returns the state of HIDI, or nil while it is not running.
func (m *Model) Snapshot() *ipc.Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

// AddLog takes in a log line. A HIDI that is found again sends the end of
// its log anew; lines the window already has are not added twice.
func (m *Model) AddLog(line ipc.LogLine) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if n := len(m.lines); n > 0 {
		last := m.lines[n-1]
		if line.Seq <= last.Seq && !line.Time.After(last.Time) {
			return
		}
	}
	m.shown = nil
	m.lines = append(m.lines, line)
	if len(m.lines) > maxLogLines {
		m.lines = append(m.lines[:0], m.lines[len(m.lines)-maxLogLines:]...)
	}
	m.version++
}

// SetMinLevel chooses the least severe level the log shows, as an index
// into [Levels].
func (m *Model) SetMinLevel(level int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.minLevel = min(max(level, 0), len(Levels)-1)
	m.shown = nil
	m.version++
}

// MinLevel returns the least severe level the log shows.
func (m *Model) MinLevel() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.minLevel
}

// Touch says that something the window shows changed that is not part of
// the model, so that the window is drawn anew.
func (m *Model) Touch() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.version++
}

// Version changes whenever anything in the model does.
func (m *Model) Version() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.version
}

// Log returns the lines the filter lets through, oldest first. The
// caller must not change what it gets: the same list is handed out until
// a line arrives or the filter changes, since the window asks with every
// frame it draws.
func (m *Model) Log() []ipc.LogLine {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.shown == nil {
		m.shown = make([]ipc.LogLine, 0, len(m.lines))
		for _, l := range m.lines {
			if levelRank(l.Level) >= m.minLevel {
				m.shown = append(m.shown, l)
			}
		}
	}
	return m.shown
}
