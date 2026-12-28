//go:build (!linux && !windows && !darwin) || (darwin && !cgo) || (windows && !winbridge)

package media

import (
	"context"
	"fmt"
	"runtime"
)

func captureNative(context.Context, string, string) (CaptureResult, error) {
	return CaptureResult{}, fmt.Errorf("native screen capture is unavailable in this %s build", runtime.GOOS)
}
