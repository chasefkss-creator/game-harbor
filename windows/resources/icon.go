//go:build ignore

// Draw a pixel-art sailboat at each Windows shell icon size.
package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"
)

func main() {
	rows := []string{
		"..############..",
		".##############.",
		"########M#######",
		"#######WM#######",
		"######WWMM######",
		"#####WWWMMM#####",
		"####WWWWMMMM####",
		"###WWWWWMMMMM###",
		"########M#######",
		"##WWWWWWWWWWWW##",
		"###WWWWWWWWWW###",
		"################",
		"##MM##MMMM##MM##",
		"####MM####MM####",
		".##############.",
		"..############..",
	}
	palette := map[byte]color.RGBA{'#': {24, 34, 57, 255}, 'M': {112, 239, 193, 255}, 'W': {255, 255, 255, 255}}
	var header, data bytes.Buffer
	sizes := []int{16, 32, 48, 64, 128, 256}
	put := func(x any) {
		if err := binary.Write(&header, binary.LittleEndian, x); err != nil {
			panic(err)
		}
	}
	put([]uint16{0, 1, uint16(len(sizes))})
	for _, n := range sizes {
		img := image.NewRGBA(image.Rect(0, 0, n, n))
		for y := 0; y < n; y++ {
			for x := 0; x < n; x++ {
				img.SetRGBA(x, y, palette[rows[y*16/n][x*16/n]])
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			panic(err)
		}
		put([]byte{byte(n), byte(n), 0, 0})
		put([]uint16{1, 32})
		put([]uint32{uint32(buf.Len()), uint32(6 + 16*len(sizes) + data.Len())})
		data.Write(buf.Bytes())
	}
	if err := os.WriteFile("resources/harbor.ico", append(header.Bytes(), data.Bytes()...), 0644); err != nil {
		panic(err)
	}
}
