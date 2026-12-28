//go:build windows && winbridge

package media

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

// The release build compiles this bridge with the Windows SDK and embeds it
// in the executable. The generated DLL is not checked into the repository.
//
//go:embed winbridge/capture.dll
var windowsBridge []byte

func captureNative(ctx context.Context, target, path string) (CaptureResult, error) {
	if err := ctx.Err(); err != nil {
		return CaptureResult{}, err
	}
	type result struct{ err error }
	done := make(chan result, 1)
	go func() {
		done <- result{captureWindows(target, path, ctx)}
	}()
	select {
	case r := <-done:
		return CaptureResult{}, r.err
	case <-ctx.Done():
		return CaptureResult{}, ctx.Err()
	}
}

func captureWindows(target, path string, ctx context.Context) error {
	dir, err := os.MkdirTemp("", "voice-tutor-bridge-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	dllPath := filepath.Join(dir, "capture.dll")
	if err = os.WriteFile(dllPath, windowsBridge, 0600); err != nil {
		return err
	}
	dll, err := syscall.LoadDLL(dllPath)
	if err != nil {
		return fmt.Errorf("load Windows capture bridge: %w", err)
	}
	defer dll.Release()
	capture, err := dll.FindProc("vt_capture")
	if err != nil {
		return err
	}
	free, err := dll.FindProc("vt_free")
	if err != nil {
		return err
	}
	var pixels unsafe.Pointer
	var w, h int32
	var message [1024]byte
	var active uintptr
	if target == TargetActive {
		active = 1
	}
	status, _, _ := capture.Call(active, uintptr(unsafe.Pointer(&pixels)),
		uintptr(unsafe.Pointer(&w)), uintptr(unsafe.Pointer(&h)),
		uintptr(unsafe.Pointer(&message[0])), uintptr(len(message)))
	if status != 0 {
		n := 0
		for n < len(message) && message[n] != 0 {
			n++
		}
		return fmt.Errorf("Windows Graphics Capture: %s", message[:n])
	}
	defer free.Call(uintptr(pixels))
	if err := ctx.Err(); err != nil {
		return err
	}
	if pixels == nil || w <= 0 || h <= 0 || w > 16384 || h > 16384 {
		return fmt.Errorf("invalid capture dimensions")
	}
	return saveRGBA(path, unsafe.Slice((*byte)(pixels), int(w)*int(h)*4), int(w), int(h))
}
