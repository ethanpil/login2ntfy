// Standalone helper to generate resources/icon.png.
// go-winres can convert this into an ICO at build time.
// Run via: go run ./winres/genicon
package main

import (
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"log"
	"os"
)

func main() {
	const size = 256
	rgba := image.NewRGBA(image.Rect(0, 0, size, size))
	bg := color.RGBA{0x00, 0x5A, 0x9E, 0xFF}
	draw.Draw(rgba, rgba.Bounds(), &image.Uniform{bg}, image.Point{}, draw.Src)

	white := color.RGBA{0xFF, 0xFF, 0xFF, 0xFF}
	// A blocky "bell" silhouette.
	// body
	drawRect(rgba, 80, 60, 176, 170, white)
	// dome top
	drawRect(rgba, 100, 40, 156, 60, white)
	drawRect(rgba, 116, 24, 140, 40, white)
	// flare bottom
	drawRect(rgba, 64, 170, 192, 186, white)
	// clapper
	drawRect(rgba, 116, 186, 140, 210, white)

	f, err := os.Create("resources/icon.png")
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, rgba); err != nil {
		log.Fatal(err)
	}
	log.Printf("wrote resources/icon.png")
}

func drawRect(img *image.RGBA, x0, y0, x1, y1 int, c color.RGBA) {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			img.Set(x, y, c)
		}
	}
}
