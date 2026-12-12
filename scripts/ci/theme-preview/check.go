// Command theme-preview-check verifies the installed CLI's screenshot artifacts.
package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image"
	"image/png"
	"io/fs"
	"os"
)

func main() {
	const repeatDirArg, usageExit = 2, 2
	if len(os.Args) != repeatDirArg+1 {
		fmt.Fprintln(os.Stderr, "usage: theme-preview-check OUTPUT_DIR REPEAT_DIR")
		os.Exit(usageExit)
	}
	if err := check(os.Args[1], os.Args[repeatDirArg]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func check(output, repeat string) error {
	variants := [...]struct {
		id       string
		terminal uint32
	}{
		{"dark", 0x141b24},
		{"light", 0xfef6ec},
		{"hc-dark", 0x05040d},
		{"hc-light", 0xfffcf4},
	}
	first, err := openPreviewOutput(output, len(variants))
	if err != nil {
		return err
	}
	defer first.Close()
	second, err := openPreviewOutput(repeat, len(variants))
	if err != nil {
		return err
	}
	defer second.Close()
	for _, variant := range variants {
		name := "preview-proof_" + variant.id + ".png"
		if checkErr := checkPreview(first, second, name, variant.terminal); checkErr != nil {
			return checkErr
		}
	}
	return nil
}

func openPreviewOutput(dir string, count int) (*os.Root, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		root.Close()
		return nil, err
	}
	if len(entries) != count {
		root.Close()
		return nil, fmt.Errorf("%s: got %d entries, want %d PNGs", dir, len(entries), count)
	}
	return root, nil
}

func checkPreview(output, repeat *os.Root, name string, terminal uint32) error {
	const (
		maxPreviewBytes   = 512 << 10
		galleryWidth      = 1280
		galleryMinHeight  = 800
		minTerminalPixels = 300
	)
	data, err := output.ReadFile(name)
	if err != nil {
		return err
	}
	again, err := repeat.ReadFile(name)
	if err != nil {
		return err
	}
	if len(data) > maxPreviewBytes || len(again) > maxPreviewBytes {
		return fmt.Errorf("%s: exceeds registry preview size", name)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	bounds := img.Bounds()
	if bounds.Dx() != galleryWidth || bounds.Dy() <= galleryMinHeight {
		return fmt.Errorf("%s: screenshot omitted part of the gallery: %v", name, bounds)
	}
	if painted := countPaint(img, terminal); painted < minTerminalPixels {
		return fmt.Errorf("%s: missing terminal canvas color #%06x (%d samples)", name, terminal, painted)
	}
	var edgePixels int
	if !bytes.Equal(data, again) {
		repeated, decodeErr := png.Decode(bytes.NewReader(again))
		if decodeErr != nil {
			return fmt.Errorf("%s repeat: %w", name, decodeErr)
		}
		edgePixels, err = comparePaint(img, repeated)
		if err != nil {
			return fmt.Errorf("%s repeat: %w", name, err)
		}
	}
	_, err = fmt.Fprintf(os.Stdout, "%x  %s (%d × %d, %d bytes; %d repeat edge differences)\n", sha256.Sum256(data), name, bounds.Dx(), bounds.Dy(), len(data), edgePixels)
	return err
}

// Chromium's software rasterizer sometimes rounds a handful of right-border pixels
// differently. Confine tolerance to those pixels; all content paint stays exact.
func comparePaint(first, repeated image.Image) (int, error) {
	const edgeWidth, maxEdgePixels = 4, 32
	bounds := first.Bounds()
	if repeated.Bounds() != bounds {
		return 0, fmt.Errorf("dimensions changed: %v → %v", bounds, repeated.Bounds())
	}
	edgePixels := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r1, g1, b1, a1 := first.At(x, y).RGBA()
			r2, g2, b2, a2 := repeated.At(x, y).RGBA()
			if r1 == r2 && g1 == g2 && b1 == b2 && a1 == a2 {
				continue
			}
			if x < bounds.Max.X-edgeWidth || a1 != a2 || !near(r1, r2) || !near(g1, g2) || !near(b1, b2) {
				return 0, fmt.Errorf("paint changed at (%d, %d)", x, y)
			}
			edgePixels++
			if edgePixels > maxEdgePixels {
				return 0, fmt.Errorf("more than %d right-border pixels changed", maxEdgePixels)
			}
		}
	}
	return edgePixels, nil
}

func near(a, b uint32) bool {
	const maxDelta = 2 * 0x101 // RGBA returns 16-bit values.
	return a <= b+maxDelta && b <= a+maxDelta
}

func countPaint(img image.Image, want uint32) int {
	bounds := img.Bounds()
	painted := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y += 4 {
		for x := bounds.Min.X; x < bounds.Max.X; x += 4 {
			r, g, b, a := img.At(x, y).RGBA()
			if a == 0xffff && (r>>8<<16|g>>8<<8|b>>8) == want {
				painted++
			}
		}
	}
	return painted
}
