//go:build !linux && !windows

package ipc

import (
	"errors"
	"os"
)

// There is no window on other systems.
func tryLockWindow(*os.File) (bool, error) { return false, errors.ErrUnsupported }

func allowForeground(int) {}
