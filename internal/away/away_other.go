//go:build !linux && !windows

package away

import (
	"context"
	"errors"
)

func watch(ctx context.Context, t *tracker) error {
	return errors.New("this system has no way to tell that the user is away")
}
