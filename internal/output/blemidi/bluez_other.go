//go:build !linux

package blemidi

import (
	"context"
	"errors"
)

func (s *Session) serve(ctx context.Context) error {
	return errors.New("available on Linux only")
}
