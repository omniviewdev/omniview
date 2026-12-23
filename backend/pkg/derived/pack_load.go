package derived

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"

	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

// ParsePacks reads a plugin's declared packs from bundle. Each file they name is read once, however many packs and
// assets name it, all of them together hold at most limit bytes, and the assets that name one file share its bytes.
// A pack that does not load goes to failed.
func ParsePacks(pluginID string, bundle fs.FS, files []string, limit int, failed func(file string, err error)) []visuals.Pack {
	held := &heldFS{source: bundle, files: make(map[string]*heldData), left: limit, over: false}
	var packs []visuals.Pack
	for _, file := range files {
		held.over = false
		pack, err := visuals.ParsePack(pluginID, held, file)
		if err != nil {
			if held.over {
				err = fmt.Errorf("%w: the plugin's packs name more than %d bytes of files", err, limit)
			}
			failed(file, err)
			continue
		}
		// The decoder copies what it reads: give every asset the one copy that is kept.
		for i := range pack.Assets {
			pack.Assets[i].Data = held.files[pack.Assets[i].File].data
		}
		packs = append(packs, pack)
	}
	return packs
}

// heldFS reads source and keeps what it read: a second open of a file reads the kept bytes.
type heldFS struct {
	source fs.FS
	files  map[string]*heldData
	left   int
	over   bool // a file did not fit in left
}

type heldData struct {
	info fs.FileInfo
	data []byte
}

var errPackBytes = errors.New("the byte limit of a plugin's packs is reached")

// Stat implements fs.StatFS.
func (h *heldFS) Stat(name string) (fs.FileInfo, error) {
	if kept := h.files[name]; kept != nil {
		return kept.info, nil
	}
	return fs.Stat(h.source, name)
}

// Open implements fs.FS. A file is read on its first Read, so one the decoder refuses by its size is never read.
func (h *heldFS) Open(name string) (fs.File, error) {
	if kept := h.files[name]; kept != nil {
		return &heldFile{info: kept.info, reader: bytes.NewReader(kept.data), fsys: h, name: name, source: nil}, nil
	}
	source, err := h.source.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := source.Stat()
	if err != nil {
		source.Close()
		return nil, err
	}
	return &heldFile{info: info, reader: nil, fsys: h, name: name, source: source}, nil
}

type heldFile struct {
	info   fs.FileInfo
	reader *bytes.Reader // nil until the file is read
	fsys   *heldFS
	name   string
	source fs.File // nil for a kept file
}

func (f *heldFile) Stat() (fs.FileInfo, error) { return f.info, nil }

func (f *heldFile) Read(p []byte) (int, error) {
	if f.reader == nil {
		data, err := io.ReadAll(io.LimitReader(f.source, int64(f.fsys.left)+1))
		if err != nil {
			return 0, err
		}
		if len(data) > f.fsys.left {
			f.fsys.over = true
			return 0, errPackBytes
		}
		f.fsys.left -= len(data)
		f.fsys.files[f.name] = &heldData{info: f.info, data: data}
		f.reader = bytes.NewReader(data)
	}
	return f.reader.Read(p)
}

func (f *heldFile) Close() error {
	if f.source == nil {
		return nil
	}
	return f.source.Close()
}
