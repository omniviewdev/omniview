package credentialstore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/gofrs/flock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	churnWriters = 3
	churnRounds  = 8
)

// churn is what the writers and readers of the concurrency test share. Writer w puts the records
// "w<w>-0" and "w<w>-1" for the owner "plugin-<w>", in turn, and the secret of each put holds the
// round that metadata of the same put also holds: a record that mixes two puts shows.
type churn struct {
	t     *testing.T
	store *Store
	path  string
	// beforeLast is closed when the raw reader has read a whole file while the writers were at work, or has
	// stopped: a writer waits for it before its last put, so that writers that finish first cannot leave the
	// raw reader without a read.
	beforeLast <-chan struct{}
	// during counts the whole files the raw reader read after the writers started.
	during atomic.Int64
}

func (c *churn) id(writer, part int) string { return fmt.Sprintf("w%d-%d", writer, part) }

func (c *churn) owner(writer int) string { return fmt.Sprintf("plugin-%d", writer) }

func (c *churn) secret(id string, round int) string { return fmt.Sprintf("%s@v%d", id, round) }

func (c *churn) write(writer int) {
	ctx := context.Background()
	for round := 1; round <= churnRounds; round++ {
		if round == churnRounds {
			<-c.beforeLast
		}
		id := c.id(writer, round%2)
		rec := withMeta(record(id, c.owner(writer), KindCredential, c.secret(id, round)), "round", strconv.Itoa(round))
		if err := c.store.Put(ctx, rec); err != nil {
			c.t.Errorf("put: %v", err)
			return
		}
	}
	if writer%2 == 0 {
		if err := c.store.Delete(ctx, c.id(writer, 0)); err != nil {
			c.t.Errorf("delete: %v", err)
		}
	}
}

// consistent checks a record that Get returned: its secret and its metadata are of one put.
func (c *churn) consistent(id string, got Record) bool {
	round, err := strconv.Atoi(got.Meta["round"])
	return err == nil && string(got.Secret()) == c.secret(id, round)
}

// getBoth gets the two records of a writer, and reports whether what came back is as it must be.
func (c *churn) getBoth(writer int) bool {
	for part := range 2 {
		id := c.id(writer, part)
		got, err := c.store.Get(context.Background(), id)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil || !c.consistent(id, got) {
			c.t.Errorf("get of %s: a failure, or a record that mixes two versions", id)
			return false
		}
	}
	return true
}

// listOwner lists the records of a writer's owner, and reports whether what came back is as it must be.
func (c *churn) listOwner(writer int) bool {
	summaries, err := c.store.List(context.Background(), c.owner(writer), "")
	if err != nil {
		c.t.Errorf("list: %v", err)
		return false
	}
	for _, summary := range summaries {
		if summary.Owner != c.owner(writer) {
			c.t.Errorf("a list for one owner returned another's record")
			return false
		}
	}
	return true
}

// read gets and lists until done is closed, and fails on a record that mixes two puts.
func (c *churn) read(done <-chan struct{}) {
	for {
		select {
		case <-done:
			return
		default:
		}
		for writer := range churnWriters {
			if !c.getBoth(writer) || !c.listOwner(writer) {
				return
			}
		}
		runtime.Gosched()
	}
}

// readFile reads the store file, as a reader that takes the directory's lock does, until done is
// closed. Under the lock no replacement is half done and no old file is being wiped, so what it finds
// is always a whole file. A reader that does not take the lock, a backup tool for one, can find the
// replaced file wiped under it: that is documented, and not what this checks. A lock or a read that
// fails is reported, and ends the reader. A whole file read after started is closed is counted, and
// is announced by calling signal.
func (c *churn) readFile(done, started <-chan struct{}, signal func()) {
	for {
		select {
		case <-done:
			return
		default:
		}
		read, failed := c.readUnderLock()
		if failed {
			return
		}
		if read {
			select {
			case <-started:
				c.during.Add(1)
				signal()
			default:
			}
		}
		runtime.Gosched()
	}
}

// readUnderLock takes the directory's lock, reads the store file and checks that it is whole. It says
// whether it read a whole file, and whether something failed, which it has reported. A store file that is
// not there yet is not a failure and is not a read.
func (c *churn) readUnderLock() (bool, bool) {
	lock := flock.New(c.path + ".lock")
	if err := lock.RLock(); err != nil {
		c.t.Errorf("the reader could not take the directory's lock")
		return false, true
	}
	defer func() { _ = lock.Unlock() }()
	data, err := os.ReadFile(c.path)
	if errors.Is(err, os.ErrNotExist) {
		return false, false
	}
	if err != nil {
		c.t.Errorf("the reader could not read the store file")
		return false, true
	}
	if state, _, evalErr := c.store.evaluate(context.Background(), data); evalErr != nil || state != Ready {
		c.t.Errorf("a reader of the file found %q: a file that is not whole", state)
		return false, true
	}
	return true, false
}

// final is what the store holds when every writer is done: the last put of each id, but for the deletes.
func (c *churn) final() map[string]string {
	want := map[string]string{}
	for writer := range churnWriters {
		odd := c.id(writer, 1)
		want[odd] = held(c.owner(writer), KindCredential, c.secret(odd, churnRounds-1))
		if writer%2 != 0 {
			even := c.id(writer, 0)
			want[even] = held(c.owner(writer), KindCredential, c.secret(even, churnRounds))
		}
	}
	return want
}

func TestParallelPutGetListAndDeleteAreSafeAndAReaderNeverSeesAHalfWrittenStore(t *testing.T) {
	f := newFixture(t)
	validated := make(chan struct{})
	c := &churn{t: t, store: f.store, path: f.storePath(), beforeLast: validated, during: atomic.Int64{}}
	// A record to start from, one that writer 0 puts again, so that the store file exists from the start.
	seed := c.id(0, 1)
	f.put(withMeta(record(seed, c.owner(0), KindCredential, c.secret(seed, 0)), "round", "0"))
	var writing, reading sync.WaitGroup
	done := make(chan struct{})
	started := make(chan struct{})
	var announced sync.Once
	signal := func() { announced.Do(func() { close(validated) }) }
	reading.Add(1)
	go func() {
		defer reading.Done()
		defer signal() // A reader that stopped does not keep the writers waiting.
		c.readFile(done, started, signal)
	}()
	close(started)
	for writer := range churnWriters {
		writing.Add(1)
		go func() {
			defer writing.Done()
			c.write(writer)
		}()
	}
	for range 3 {
		reading.Add(1)
		go func() {
			defer reading.Done()
			c.read(done)
		}()
	}

	writing.Wait()
	close(done)
	reading.Wait()

	assert.Positive(t, c.during.Load(), "the raw reader read a whole file under the directory's lock while the writers were at work")
	assert.Equal(t, c.final(), contents(t, f.store), "every writer's last put is there, and the deleted ones are not")
	assert.Equal(t, c.final(), contents(t, f.reopen()), "and so it is on disk")
	assert.Empty(t, strayNames(t, f.dir))
	require.Equal(t, Ready, f.store.State())
}
