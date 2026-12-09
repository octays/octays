//go:build ignore

package main

import (
	"bytes"
	"image"
	"image/png"
	"log"
	"os"

	"github.com/vivaui/viva/app/iconpng"
)

func main() {
	data, err := os.ReadFile("icon.png")
	if err != nil {
		log.Fatal(err)
	}
	icon, err := iconpng.DecodeFit(data, 512)
	if err != nil {
		log.Fatal(err)
	}
	picture := &image.NRGBA{Pix: icon.RGBA, Stride: icon.Size * 4, Rect: image.Rect(0, 0, icon.Size, icon.Size)}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, picture); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile("icon-window.png", encoded.Bytes(), 0o644); err != nil {
		log.Fatal(err)
	}
}
