//go:build !linux && !windows

package away

import (
	"context"
	"errors"
)

func watch(ctx context.Context, t *tracker) error {
	return errors.New("not supported on this system")
}
