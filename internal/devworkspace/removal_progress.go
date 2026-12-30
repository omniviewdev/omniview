package devworkspace

import (
	"fmt"
	"io"
	"time"
)

// One reporter owns stderr for the whole removal, including slow filesystem
// operations that do not provide callbacks. Closing it joins the final write.
type removalProgress struct {
	stages chan string
	done   chan struct{}
}

func startRemovalProgress(out io.Writer) *removalProgress {
	if out == nil || out == io.Discard {
		return nil
	}
	p := &removalProgress{stages: make(chan string), done: make(chan struct{})}
	go p.report(out)
	return p
}

func (p *removalProgress) stage(name string) {
	if p != nil {
		p.stages <- name
	}
}

func (p *removalProgress) close() {
	if p != nil {
		close(p.stages)
		<-p.done
	}
}

func (p *removalProgress) report(out io.Writer) {
	defer close(p.done)
	const interval = 5 * time.Second
	started := time.Now()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var stage string
	var since time.Time
	for {
		select {
		case next, ok := <-p.stages:
			if !ok {
				return
			}
			stage, since = next, time.Now()
			ticker.Reset(interval)
			fmt.Fprintf(out, "Removing workspace [%s]: %s\n", since.Sub(started).Round(time.Millisecond), stage)
		case now := <-ticker.C:
			if stage != "" {
				fmt.Fprintf(out, "Still removing workspace: %s (%s in this stage)\n", stage, now.Sub(since).Round(time.Second))
			}
		}
	}
}
