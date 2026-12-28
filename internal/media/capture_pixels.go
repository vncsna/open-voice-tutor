//go:build (darwin && cgo) || (windows && winbridge)

package media

import (
	"fmt"
	"image"
	"image/png"
	"os"
)

func saveRGBA(path string, pixels []byte, w, h int) error {
	if w <= 0 || h <= 0 || w > 16384 || h > 16384 || len(pixels) != w*h*4 {
		return fmt.Errorf("invalid capture dimensions")
	}
	img := &image.RGBA{Pix: pixels, Stride: w * 4, Rect: image.Rect(0, 0, w, h)}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}
