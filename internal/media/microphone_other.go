//go:build !darwin || !cgo

package media

import "context"

func ensureMicrophonePermission(ctx context.Context) error { return ctx.Err() }
