// Command icon renders the gateway mark used by the fnOS desktop.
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
				var a, b, c int
				for dx := range 4 {
					for dy := range 4 {
						x := (float64(4*i+dx) + .5) * 8 / float64(n)
						y := (float64(4*j+dy) + .5) * 8 / float64(n)
						if math.Hypot(math.Max(math.Abs(x-16)-8, 0), math.Max(math.Abs(y-16)-8, 0)) > 7 {
							continue
						}
						a++
						line := func(x1, y1, x2, y2 float64) bool {
							u, v := x2-x1, y2-y1
							t := math.Min(1, math.Max(0, ((x-x1)*u+(y-y1)*v)/(u*u+v*v)))
							return math.Hypot(x-x1-u*t, y-y1-v*t) < 1.52
						}
						if math.Hypot(x-22.7, y-9.4) < 3.3 {
							c++
						} else if line(8, 22.5, 8, 12) || line(8, 12, 16, 7.4) || line(8, 18, 15, 14) || line(16, 24.6, 24, 20) || line(24, 20, 24, 15.4) || line(15.7, 20.7, 22.7, 16.7) {
							b++
						}
					}
				}
				if a > 0 {
					t := float64(i+j) / float64(n*2)
					mix := func(base, accent float64) uint8 {
						return uint8((base*float64(a-b-c) + 255*float64(b) + accent*float64(c)) / float64(a))
					}
					out.SetNRGBA(i, j, color.NRGBA{mix(8+72*t, 82), mix(148-88*t, 244), mix(254-12*t, 214), uint8(a * 255 / 16)})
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
