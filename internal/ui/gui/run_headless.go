//go:build headless

package gui

import (
	"context"
	"errors"
)

// Run reports that this build of HIDI has no window. The tag headless
// leaves it out on purpose, for machines without a desktop: the program
// with a window loads raylib and libffi when it starts, and would not start
// without them.
func Run(ctx context.Context, hidi Controller, opts Options) error {
	return errors.New("this is a headless build of HIDI without a window")
}
