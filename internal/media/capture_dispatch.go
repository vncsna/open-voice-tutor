package media

import (
	"context"
	"fmt"
	"runtime"
)

func (c *ScreenshotCapturer) Capture(ctx context.Context, path string) (CaptureResult, error) {
	if runtime.GOOS == "linux" {
		return c.captureLinux(ctx, path)
	}
	tool, err := NormalizeScreenshotTool(c.Tool)
	if err != nil {
		return CaptureResult{}, err
	}
	if tool != ToolAuto {
		return CaptureResult{}, fmt.Errorf("screenshot tool %q is only available on Linux", tool)
	}
	target, err := NormalizeScreenshotTarget(c.Target)
	if err != nil {
		return CaptureResult{}, err
	}
	return captureNative(ctx, target, path)
}

func CaptureBackend() string {
	switch runtime.GOOS {
	case "windows":
		return "Windows Graphics Capture"
	case "darwin":
		return "ScreenCaptureKit"
	case "linux":
		return "Linux screenshot tools / desktop portal"
	default:
		return "unavailable"
	}
}

func CapturePermissionNotice() string {
	switch runtime.GOOS {
	case "darwin":
		return "Screen capture may request macOS Screen Recording permission."
	case "windows":
		return "Screen capture will use Windows Graphics Capture."
	default:
		return ""
	}
}
