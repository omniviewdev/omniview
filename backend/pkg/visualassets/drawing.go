package visualassets

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"runtime/metrics"
	"slices"
	"strconv"
	"time"
)

// An SVG of a stranger is drawn in a process of its own. The library that reads it cannot be stopped, and a file of a few
// kilobytes can keep it busy for minutes or make it take gigabytes. A bitmap of many pixels is decoded there too. That process is this same program, started with one
// argument. It gets the file and gives back a PNG; it is ended when it takes too long or too much.

const (
	drawingArgument = "--omniview-draw-svg" // the side of the PNG follows
	drawingTime     = 3 * time.Second
	// What a bitmap costs is bounded by its pixels, so a busy computer may take longer over it.
	drawingTimeOfBitmap = 15 * time.Second
	drawingMemory       = 256 << 20
	drawingWatch        = 2 * time.Millisecond
	// Two at once at most, whoever asks.
	drawingPlaces = 2
	// A picture of PictureSide by PictureSide pixels is smaller, also one of noise.
	drawingOutput = 96 << 10

	exitDrawn   = 0
	exitRefused = 1
	exitLimit   = 3
)

//nolint:gochecknoglobals // The first guards the processors and the memory of the computer; a test adds to the second.
var (
	drawings = make(chan struct{}, drawingPlaces)
	// The process needs nothing of this one.
	drawingEnvironment = []string{}
)

// DrawChild draws the image on in when the program was started for that, and answers with which code it ends. The program
// asks it before it starts anything else.
func DrawChild(args []string, in io.Reader, out io.Writer) (bool, int) {
	if len(args) == 0 || args[0] != drawingArgument {
		return false, 0
	}
	side := PictureSide
	if !slices.Equal(args[1:], []string{strconv.Itoa(PictureSide)}) {
		if !slices.Equal(args[1:], []string{strconv.Itoa(Side)}) {
			return true, exitRefused
		}
		side = Side
	}
	const processors = 2 // one draws, one watches
	runtime.GOMAXPROCS(processors)
	data, err := io.ReadAll(io.LimitReader(in, maxBitmapBytes))
	if err != nil {
		return true, exitRefused
	}
	go watchDrawing(time.Now().Add(drawingTimeOf(data)))
	drawn, err := drawHere(data, side)
	if err != nil {
		return true, exitRefused
	}
	if _, err = out.Write(drawn); err != nil {
		return true, exitRefused
	}
	return true, exitDrawn
}

func drawingTimeOf(data []byte) time.Duration {
	if slices.ContainsFunc(bitmaps[:], func(kind bitmap) bool { return kind.begins(data) }) {
		return drawingTimeOfBitmap
	}
	return drawingTime
}

func drawHere(data []byte, side int) ([]byte, error) {
	for _, kind := range bitmaps {
		if kind.begins(data) {
			return normalizeBitmap(kind, data, maxApartSide, side)
		}
	}
	return rasterizeSVG(data, side)
}

// watchDrawing ends the process at its limits, also when the one that started it is gone.
func watchDrawing(until time.Time) {
	used := []metrics.Sample{{Name: "/memory/classes/total:bytes"}} //nolint:exhaustruct // Read fills the value.
	for time.Now().Before(until) {
		if metrics.Read(used); used[0].Value.Uint64() > drawingMemory {
			break
		}
		time.Sleep(drawingWatch)
	}
	os.Exit(exitLimit)
}

// drawApart is drawHere in a process of its own.
func drawApart(ctx context.Context, data []byte, side int) ([]byte, error) {
	select {
	case drawings <- struct{}{}:
		defer func() { <-drawings }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	program, err := os.Executable()
	if err != nil {
		return nil, err
	}
	ctx, stop := context.WithTimeout(ctx, drawingTimeOf(data))
	defer stop()
	child := exec.CommandContext(ctx, program, drawingArgument, strconv.Itoa(side))
	child.Env = drawingEnvironment
	child.WaitDelay = time.Second
	child.Stdin = bytes.NewReader(data)
	var out limitedBuffer
	child.Stdout = &out
	if err = child.Run(); err != nil {
		return nil, fmt.Errorf("%w: image could not be drawn: %w", ErrInvalidImage, err)
	}
	return normalizeBitmap(bitmaps[0], out.Bytes(), side, side)
}

type limitedBuffer struct{ bytes.Buffer }

func (b *limitedBuffer) Write(data []byte) (int, error) {
	if b.Len()+len(data) > drawingOutput {
		return 0, ErrTooLarge
	}
	return b.Buffer.Write(data)
}
