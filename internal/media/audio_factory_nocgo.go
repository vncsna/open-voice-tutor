//go:build !cgo || (!linux && !windows && !darwin)

package media

import (
	"fmt"
	"runtime"
)

func newNativeAudio() (Recorder, Player, string, error) {

	return nil, nil, "", fmt.Errorf("PortAudio requires a CGO-enabled build on %s", runtime.GOOS)
}
