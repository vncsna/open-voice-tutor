//go:build linux

package media

import (
	"context"
	"errors"
)

func captureNative(context.Context, string, string) (CaptureResult, error) {
	return CaptureResult{}, errors.New("native capture is unavailable on Linux")
}
