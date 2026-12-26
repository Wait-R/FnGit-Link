// Command icon renders the small Git branch mark used by the fnOS desktop.
package main

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
)

func main() {
	root := os.Args[1]
	icons := filepath.Join(root, "app", "ui", "images")
	if err := os.MkdirAll(icons, 0755); err != nil {
		panic(err)
	}
	for _, n := range []int{64, 256} {
		out := image.NewNRGBA(image.Rect(0, 0, n, n))
		for i := range n {
			for j := range n {
				var a, b int
				for dx := range 4 {
					for dy := range 4 {
						x := (float64(4*i+dx) + .5) * 8 / float64(n)
						y := (float64(4*j+dy) + .5) * 8 / float64(n)
						if math.Hypot(math.Max(math.Abs(x-16)-8, 0), math.Max(math.Abs(y-16)-8, 0)) > 7 {
							continue
						}
						a++
						dot := func(u, v float64) bool { return math.Abs(math.Hypot(x-u, y-v)-3) < 1.35 }
						if dot(10, 8) || dot(10, 24) || dot(22, 10) || (math.Abs(x-10) < 1.35 && y >= 11 && y <= 21) || (x >= 10 && x <= 22 && math.Abs(y-(21-(x-10)*.68)) < 1.65) {
							b++
						}
					}
				}
				if a > 0 {
					out.SetNRGBA(i, j, color.NRGBA{uint8(4 + 240*b/a), uint8(118 + 137*b/a), uint8(94 + 155*b/a), uint8(a * 255 / 16)})
				}
			}
		}
		name := "ICON.PNG"
		if n == 256 {
			name = "ICON_256.PNG"
		}
		for _, dst := range []string{filepath.Join(root, name), filepath.Join(icons, fmt.Sprintf("icon_%d.png", n))} {
			f, e := os.Create(dst)
			if e != nil {
				panic(e)
			}
			if err := png.Encode(f, out); err != nil {
				panic(err)
			}
			if err := f.Close(); err != nil {
				panic(err)
			}
		}
	}
}
