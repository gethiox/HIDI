//go:build !linux && !windows

package tray

import "errors"

// NewHost reports that this system has no notification area HIDI knows.
func NewHost() (Host, error) {
	return nil, errors.New("tray icons are not supported on this system")
}
