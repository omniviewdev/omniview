package visualassets

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// An image has smaller copies of itself, for what is drawn small: "<id>-32.png" and "<id>-64.png" beside the stored one. They are made from
// the stored image, those of a picture when it is stored and those of any other when they are first asked for, and go with it. A copy
// that is damaged is made again: the image itself is the one that its name vouches for.

//nolint:gochecknoglobals // A constant table.
var smallerSides = [...]int{32, 64}

func (d *Disk) sizedPath(id string, side int) string {
	return filepath.Join(d.dir, id+"-"+strconv.Itoa(side)+".png")
}

// sizedName reads the file name of a smaller copy.
func sizedName(name string) (string, int, bool) {
	for _, side := range smallerSides {
		if id, ok := strings.CutSuffix(name, "-"+strconv.Itoa(side)+".png"); ok && ValidID(id) {
			return id, side, true
		}
	}
	return "", 0, false
}

// readSized is a stored image with sides of at most side. An image that is no larger is answered itself.
func (d *Disk) readSized(id string, side int) ([]byte, bool) {
	path := d.sizedPath(id, side)
	if data, err := os.ReadFile(path); err == nil {
		// The checksums of a PNG say whether it is whole.
		if copied, wrong := png.Decode(bytes.NewReader(data)); wrong == nil && max(copied.Bounds().Dx(), copied.Bounds().Dy()) == side {
			return data, true
		}
	}
	data, whole := d.read(id)
	if !whole {
		return nil, false
	}
	picture, err := png.Decode(bytes.NewReader(data))
	if err != nil || max(picture.Bounds().Dx(), picture.Bounds().Dy()) <= side {
		return data, err == nil
	}
	small, err := encode(shrunk(picture, side))
	if err != nil {
		return data, true // a drawing so thin that nothing is left of it
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, stored := d.used[id]; stored && !d.closed {
		_ = d.write(path, small) // made again when it is asked for
	}
	return small, true
}

// Small is a stored image with sides of 64 pixels at most, for a page that cannot ask for its address.
func (d *Disk) Small(id string) ([]byte, bool) {
	if _, stored := d.Lookup(id); !stored {
		return nil, false
	}
	return d.readSized(id, smallerSides[len(smallerSides)-1])
}
