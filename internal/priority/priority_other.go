//go:build !linux && !windows

package priority

import "context"

func raise(context.Context) string { return "" }
