//go:build darwin && cgo

package media

/*
#cgo CFLAGS: -fblocks -mmacosx-version-min=14.0
#cgo LDFLAGS: -framework ScreenCaptureKit -framework CoreGraphics -framework Foundation -framework AppKit -framework AVFoundation -mmacosx-version-min=14.0
#include <stdlib.h>
int vt_microphone_permission(void);
int vt_capture_mac(int active, unsigned char **pixels, int *width, int *height, char *err, int errlen);
*/
import "C"

import (
	"context"
	"fmt"
	"unsafe"
)

func captureNative(ctx context.Context, target, path string) (CaptureResult, error) {
	if err := ctx.Err(); err != nil {
		return CaptureResult{}, err
	}
	done := make(chan error, 1)
	go func() { done <- captureMac(target, path, ctx) }()
	select {
	case err := <-done:
		return CaptureResult{}, err
	case <-ctx.Done():
		return CaptureResult{}, ctx.Err()
	}
}

func captureMac(target, path string, ctx context.Context) error {
	var pixels *C.uchar
	var width, height C.int
	var message [1024]C.char
	active := C.int(0)
	if target == TargetActive {
		active = 1
	}
	if C.vt_capture_mac(active, &pixels, &width, &height, &message[0], C.int(len(message))) != 0 {
		return fmt.Errorf("ScreenCaptureKit: %s", C.GoString(&message[0]))
	}
	defer C.free(unsafe.Pointer(pixels))
	if err := ctx.Err(); err != nil {
		return err
	}
	return saveRGBA(path, unsafe.Slice((*byte)(unsafe.Pointer(pixels)), int(width)*int(height)*4), int(width), int(height))
}

func ensureMicrophonePermission(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	done := make(chan int, 1)
	go func() { done <- int(C.vt_microphone_permission()) }()
	select {
	case status := <-done:
		if status != 0 {
			return fmt.Errorf("microphone access denied or timed out; enable Voice Tutor in System Settings > Privacy & Security > Microphone")
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
