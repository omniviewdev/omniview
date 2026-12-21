package bundle

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
)

// Image limits of a report screenshot, as the host accepts it after the window finished editing.
const (
	MaxImages       = 3
	MaxImageBytes   = 6 << 20
	MaxImagePixels  = 16_000_000
	MaxImageEdge    = 2560
	MediaTypePNG    = "image/png"
	MediaTypeJPEG   = "image/jpeg"
	pngSignature    = "\x89PNG\r\n\x1a\n"
	jpegSOI         = "\xff\xd8"
	jpegEOI         = "\xff\xd9"
	pngChunkHeader  = 8
	pngChunkTrailer = 4
)

// pngAllowed are the chunks a report image may hold. Text, EXIF, ICC and animation chunks are refused.
var pngAllowed = map[string]bool{"IHDR": true, "PLTE": true, "IDAT": true, "IEND": true, "tRNS": true, "sRGB": true, "gAMA": true, "cHRM": true, "pHYs": true}

// CheckImage verifies a final PNG or JPEG: its type matches the bytes, it holds no metadata segment,
// its size and dimensions are inside the limits, and it decodes. It returns the dimensions.
func CheckImage(mediaType string, data []byte) (width, height int, err error) {
	if len(data) == 0 || len(data) > MaxImageBytes {
		return 0, 0, fmt.Errorf("an image must hold 1 to %d bytes", MaxImageBytes)
	}
	var cfg image.Config
	switch mediaType {
	case MediaTypePNG:
		if err = checkPNGChunks(data); err != nil {
			return 0, 0, err
		}
		cfg, err = png.DecodeConfig(bytes.NewReader(data))
	case MediaTypeJPEG:
		if err = checkJPEGSegments(data); err != nil {
			return 0, 0, err
		}
		cfg, err = jpeg.DecodeConfig(bytes.NewReader(data))
	default:
		return 0, 0, fmt.Errorf("image type %q is not PNG or JPEG", mediaType)
	}
	if err != nil {
		return 0, 0, fmt.Errorf("the image cannot be read: %w", err)
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > MaxImageEdge || cfg.Height > MaxImageEdge || cfg.Width*cfg.Height > MaxImagePixels {
		return 0, 0, fmt.Errorf("the image is %dx%d: the long edge is at most %d pixels", cfg.Width, cfg.Height, MaxImageEdge)
	}
	if _, _, err = image.Decode(bytes.NewReader(data)); err != nil {
		return 0, 0, fmt.Errorf("the image cannot be decoded: %w", err)
	}
	return cfg.Width, cfg.Height, nil
}

func checkPNGChunks(data []byte) error {
	if len(data) < len(pngSignature) || string(data[:len(pngSignature)]) != pngSignature {
		return errors.New("the image is not a PNG")
	}
	pos, first, ended := len(pngSignature), true, false
	for pos < len(data) {
		if ended {
			return errors.New("the PNG has data after its end")
		}
		if len(data)-pos < pngChunkHeader+pngChunkTrailer {
			return errors.New("the PNG is cut short")
		}
		n := int(binary.BigEndian.Uint32(data[pos:]))
		name := string(data[pos+4 : pos+8])
		if n < 0 || n > len(data)-pos-pngChunkHeader-pngChunkTrailer {
			return errors.New("the PNG is cut short")
		}
		if first != (name == "IHDR") {
			return errors.New("the PNG does not start with its header")
		}
		first = false
		if !pngAllowed[name] {
			return fmt.Errorf("the PNG holds a %q chunk: images carry pixels only", name)
		}
		ended = name == "IEND"
		pos += pngChunkHeader + n + pngChunkTrailer
	}
	if !ended {
		return errors.New("the PNG has no end")
	}
	return nil
}

func checkJPEGSegments(data []byte) error {
	if len(data) < 4 || string(data[:2]) != jpegSOI || string(data[len(data)-2:]) != jpegEOI {
		return errors.New("the image is not a complete JPEG")
	}
	pos := 2
	for {
		if pos+4 > len(data) || data[pos] != 0xff {
			return errors.New("the JPEG is malformed")
		}
		m := data[pos+1]
		n := int(binary.BigEndian.Uint16(data[pos+2:]))
		if n < 2 || pos+2+n > len(data) {
			return errors.New("the JPEG is malformed")
		}
		switch {
		case m == 0xda: // start of scan: pixels only from here
			return nil
		case m == 0xe0: // JFIF header
			if n < 7 || string(data[pos+4:pos+8]) != "JFIF" {
				return errors.New("the JPEG holds an application segment: images carry pixels only")
			}
		case m == 0xdb, m == 0xc0, m == 0xc1, m == 0xc2, m == 0xc4, m == 0xdd:
		default:
			return fmt.Errorf("the JPEG holds segment 0x%02x: images carry pixels only", m)
		}
		pos += 2 + n
	}
}
