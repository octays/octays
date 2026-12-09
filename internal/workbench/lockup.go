package workbench

import (
	"bytes"
	"image"
	"image/draw"
	"image/png"
	"sync"

	"github.com/vivaui/viva/gfx"
	"octays/assets"
)

const (
	lockupWidth  = 138
	lockupHeight = 36
)

// embeddedBitmap decodes one embedded picture to the premultiplied BGRA the
// canvas draws. The pictures are fixed and embedded, so a bad one is a build
// error.
func embeddedBitmap(data []byte, id uint64) func() gfx.Bitmap {
	return sync.OnceValue(func() gfx.Bitmap {
		picture, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			panic("workbench: the embedded logo is not a PNG: " + err.Error())
		}
		// The canvas scales these assets at draw time. Convert whole rows to
		// premultiplied color without allocating a color per pixel.
		rgba, ok := picture.(*image.RGBA)
		if !ok {
			rgba = image.NewRGBA(picture.Bounds())
			draw.Draw(rgba, rgba.Bounds(), picture, picture.Bounds().Min, draw.Src)
		}
		for i := 0; i < len(rgba.Pix); i += 4 {
			rgba.Pix[i], rgba.Pix[i+2] = rgba.Pix[i+2], rgba.Pix[i]
		}
		return gfx.Bitmap{Pix: rgba.Pix, Width: rgba.Rect.Dx(), Height: rgba.Rect.Dy(), Stride: rgba.Stride, ID: id}
	})
}

var (
	lockupDark  = embeddedBitmap(assets.LockupDark, 1<<60|1)
	lockupLight = embeddedBitmap(assets.LockupLight, 1<<60|2)
)

// paintLockup draws the logo with the name beside it into the slot the sidebar
// header kept for it. Every build paints the same picture: a development build
// says which copy it is on the Dock icon (see buildinfo.DockBadge), not by
// renaming the product inside its own interface.
func (state *State) paintLockup(canvas *gfx.Canvas, bounds gfx.Rect) {
	art := state.iconColor.artwork()
	bitmap := art.light
	if state.pal.dark {
		bitmap = art.dark
	}
	canvas.DrawBitmap(bitmap, bounds)
}
