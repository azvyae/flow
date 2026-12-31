// Command icons makes the desktop icon files from build/appicon.png.
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/png"
	"os"

	"golang.org/x/image/draw"
)

func main() {
	if err := generate(); err != nil {
		fmt.Fprintln(os.Stderr, "icons:", err)
		os.Exit(1)
	}
}

func generate() error {
	file, err := os.Open("build/appicon.png")
	if err != nil {
		return err
	}
	src, err := png.Decode(file)
	file.Close()
	if err != nil {
		return err
	}
	if src.Bounds().Size() != (image.Point{X: 1024, Y: 1024}) {
		return fmt.Errorf("appicon.png must be 1024×1024")
	}

	images := make(map[int][]byte)
	for _, size := range []int{16, 32, 48, 64, 128, 256, 512, 1024} {
		dst := image.NewNRGBA(image.Rect(0, 0, size, size))
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
		var buf bytes.Buffer
		if err := png.Encode(&buf, dst); err != nil {
			return err
		}
		images[size] = buf.Bytes()
		if size < 1024 {
			path := fmt.Sprintf("build/linux/icons/%dx%d.png", size, size)
			if err := os.WriteFile(path, buf.Bytes(), 0644); err != nil {
				return err
			}
		}
	}

	if err := os.WriteFile("build/windows/icon.ico", ico(images), 0644); err != nil {
		return err
	}
	return os.WriteFile("build/darwin/icons.icns", icns(images), 0644)
}

func ico(images map[int][]byte) []byte {
	sizes := []int{16, 32, 48, 64, 128, 256}
	// ICONDIR is six bytes followed by one 16-byte directory entry per image.
	header := []byte{0, 0, 1, 0}
	header = binary.LittleEndian.AppendUint16(header, uint16(len(sizes)))
	offset := uint32(6 + 16*len(sizes))
	for _, size := range sizes {
		// A zero width or height in the directory stands for 256 pixels.
		header = append(header, byte(size), byte(size), 0, 0)
		header = binary.LittleEndian.AppendUint16(header, 1)
		header = binary.LittleEndian.AppendUint16(header, 32)
		length := uint32(len(images[size]))
		header = binary.LittleEndian.AppendUint32(header, length)
		header = binary.LittleEndian.AppendUint32(header, offset)
		offset += length
	}
	for _, size := range sizes {
		header = append(header, images[size]...)
	}
	return header
}

func icns(images map[int][]byte) []byte {
	out := []byte{'i', 'c', 'n', 's', 0, 0, 0, 0}
	for _, entry := range []struct {
		kind string
		size int
	}{
		{"icp4", 16},
		{"icp5", 32},
		{"icp6", 64},
		{"ic07", 128},
		{"ic08", 256},
		{"ic09", 512},
		{"ic10", 1024},
	} {
		data := images[entry.size]
		out = append(out, entry.kind...)
		out = binary.BigEndian.AppendUint32(out, uint32(8+len(data)))
		out = append(out, data...)
	}
	binary.BigEndian.PutUint32(out[4:8], uint32(len(out)))
	return out
}
