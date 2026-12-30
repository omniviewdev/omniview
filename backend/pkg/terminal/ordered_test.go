//go:build !windows

package terminal

import (
	"errors"
	"fmt"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recordedDevice stands for a pty: it records what it is asked to do, in the order it is asked.
// A device with a gate does not answer until the gate opens, as a shell that does not read does not.
type recordedDevice struct {
	mu      sync.Mutex
	log     []string
	gate    chan struct{}
	started chan struct{} // receives once for each operation that begins, when set
	failOn  string
	failErr error
}

func (d *recordedDevice) begin(entry string) error {
	if d.started != nil {
		d.started <- struct{}{}
	}
	if d.gate != nil {
		<-d.gate
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.log = append(d.log, entry)
	if entry == d.failOn {
		return d.failErr
	}
	return nil
}

func (d *recordedDevice) Write(p []byte) (int, error) { return len(p), d.begin("w:" + string(p)) }
func (d *recordedDevice) Resize(rows, cols uint16) error {
	return d.begin(fmt.Sprintf("r:%dx%d", rows, cols))
}

func (d *recordedDevice) entries() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.log...)
}

func testLimits() queueLimits {
	return queueLimits{ops: 256, bytes: 1 << 20}
}

func within(t *testing.T, answer <-chan error, what string) error {
	t.Helper()
	select {
	case err := <-answer:
		return err
	case <-time.After(10 * time.Second):
		require.FailNow(t, "no answer", what)
		return nil
	}
}

// put takes an operation in, waiting for room, and returns what it was answered.
func (q *inputQueue) put(o *op) error {
	for {
		room, err := q.admitOrWait(o)
		if err == nil {
			return <-o.done
		}
		if room == nil {
			return err
		}
		<-room
	}
}

func text(s string) *op { return writeOp([]byte(s)) }

// Operations are applied in the order the queue took them in, however long the device takes: the first stands in the device while the
// others pile up behind it.
func TestQueueAppliesOperationsInTheOrderItTookThemIn(t *testing.T) {
	const total = 200
	dev := &recordedDevice{gate: make(chan struct{}), started: make(chan struct{}, total)}
	q := newInputQueue(dev, testLimits())
	defer q.close(errors.New("done"))
	ops := make([]*op, 0, total)
	want := make([]string, 0, total)
	for i := 1; i <= total; i++ {
		o, entry := text(strconv.Itoa(i)), "w:"+strconv.Itoa(i)
		if i%2 == 1 {
			o, entry = resizeOp(uint16(i), uint16(i)), fmt.Sprintf("r:%dx%d", i, i)
		}
		_, err := q.admitOrWait(o)
		require.NoError(t, err)
		ops, want = append(ops, o), append(want, entry)
	}
	close(dev.gate)
	for i, o := range ops {
		require.NoError(t, within(t, o.done, fmt.Sprintf("operation %d", i+1)))
	}
	assert.Equal(t, want, dev.entries())
}

// A queue that holds as many operations as it may takes no more, a resize included, says when that may have changed, and applies every one
// it took.
func TestQueueSaysThatItIsFullAndWhenThereMayBeRoom(t *testing.T) {
	dev := &recordedDevice{gate: make(chan struct{}), started: make(chan struct{}, 8)}
	q := newInputQueue(dev, queueLimits{ops: 2, bytes: 1 << 20})
	defer q.close(errors.New("done"))
	first, second, third := text("one"), text("two"), resizeOp(10, 20)
	for _, o := range []*op{first, second} {
		_, err := q.admitOrWait(o)
		require.NoError(t, err)
	}
	room, err := q.admitOrWait(third)
	require.ErrorIs(t, err, errNoRoom)
	require.NotNil(t, room, "the caller is given what to wait for")
	select {
	case <-room:
		require.FailNow(t, "there is no room while the device holds the first write")
	default:
	}
	close(dev.gate)
	select {
	case <-room:
	case <-time.After(10 * time.Second):
		require.FailNow(t, "the queue never said that there may be room")
	}
	require.NoError(t, q.put(third))
	assert.Equal(t, []string{"w:one", "w:two", "r:10x20"}, dev.entries())
}

// The bytes that wait never pass the bound: an input that does not fit the room that is left waits, a resize does not, and a queue that
// holds no bytes takes an input of any size.
func TestQueueHoldsNoMoreBytesThanItMay(t *testing.T) {
	dev := &recordedDevice{gate: make(chan struct{}), started: make(chan struct{}, 8)}
	q := newInputQueue(dev, queueLimits{ops: 8, bytes: 4})
	defer q.close(errors.New("done"))
	large := text("larger than the bound")
	_, err := q.admitOrWait(large)
	require.NoError(t, err, "nothing waits: any input is taken in")
	_, err = q.admitOrWait(text("x"))
	require.ErrorIs(t, err, errNoRoom)
	resize := resizeOp(10, 20)
	_, err = q.admitOrWait(resize)
	require.NoError(t, err, "a resize carries no bytes")
	close(dev.gate)
	require.NoError(t, within(t, large.done, "the large write"))
	require.NoError(t, within(t, resize.done, "the resize"))
	require.NoError(t, q.put(text("abc")))
}

// What a device that does not read costs is one queue: another session's queue goes on.
func TestQueueSlowDeviceDoesNotBlockAnotherQueue(t *testing.T) {
	slow := &recordedDevice{gate: make(chan struct{}), started: make(chan struct{}, 4)}
	quick := &recordedDevice{}
	slowQueue := newInputQueue(slow, testLimits())
	defer slowQueue.close(errors.New("done"))
	quickQueue := newInputQueue(quick, testLimits())
	defer quickQueue.close(errors.New("done"))
	stuck := text("stuck")
	_, err := slowQueue.admitOrWait(stuck)
	require.NoError(t, err)
	<-slow.started
	for i := range 100 {
		require.NoError(t, quickQueue.put(text(strconv.Itoa(i))))
	}
	assert.Len(t, quick.entries(), 100)
	select {
	case early := <-stuck.done:
		require.FailNow(t, "the slow device's write was answered before the device did", "%v", early)
	default:
	}
	close(slow.gate)
	require.NoError(t, within(t, stuck.done, "the slow write"))
}

func TestQueueAnswersEveryOperationWhenItClosesAndStopsAfterTheDeviceReturns(t *testing.T) {
	dev := &recordedDevice{gate: make(chan struct{}), started: make(chan struct{}, 8)}
	q := newInputQueue(dev, queueLimits{ops: 2, bytes: 1 << 20})
	running, queued := text("running"), text("queued")
	for _, o := range []*op{running, queued} {
		_, err := q.admitOrWait(o)
		require.NoError(t, err)
	}
	<-dev.started
	room, err := q.admitOrWait(text("waiting"))
	require.ErrorIs(t, err, errNoRoom)

	cause := errors.New("the session ended")
	q.close(cause)
	for name, o := range map[string]*op{"running": running, "queued": queued} {
		require.ErrorIs(t, within(t, o.done, name+", answered while the device is still blocked"), cause)
	}
	<-room // whoever waits for room is let go
	require.ErrorIs(t, q.put(text("later")), cause, "an operation after the close is refused with the cause")
	select {
	case <-q.stopped:
		require.FailNow(t, "the executor cannot have stopped inside a write that did not return")
	default:
	}
	close(dev.gate)
	select {
	case <-q.stopped:
	case <-time.After(10 * time.Second):
		require.FailNow(t, "the executor did not stop after its write returned")
	}
	assert.NotContains(t, dev.entries(), "w:queued", "an operation answered by the close is not applied after it")
}

func TestQueueReturnsADeviceErrorToItsOperationOnly(t *testing.T) {
	boom := errors.New("input/output error")
	dev := &recordedDevice{failOn: "w:two", failErr: boom}
	q := newInputQueue(dev, testLimits())
	defer q.close(errors.New("done"))
	require.NoError(t, q.put(text("one")))
	require.ErrorIs(t, q.put(text("two")), boom)
	require.NoError(t, q.put(text("three")))
	assert.Equal(t, []string{"w:one", "w:two", "w:three"}, dev.entries())
}

func TestQueueAppliesAnEmptyWriteWithoutTouchingTheDevice(t *testing.T) {
	dev := &recordedDevice{}
	q := newInputQueue(dev, testLimits())
	defer q.close(errors.New("done"))
	require.NoError(t, q.put(text("")))
	require.NoError(t, q.put(text("two")))
	assert.Equal(t, []string{"w:two"}, dev.entries())
}

// lateDevice reads the bytes it is given only after its gate opens, as a pty takes them from the slice when the
// shell reads.
type lateDevice struct {
	gate    chan struct{}
	started chan struct{}
	got     chan string
}

func (d *lateDevice) Write(p []byte) (int, error) {
	d.started <- struct{}{}
	<-d.gate
	d.got <- string(p)
	return len(p), nil
}

func (d *lateDevice) Resize(uint16, uint16) error { return nil }

// The caller's slice is the caller's again once the operation is answered, though the device may still be inside it: the queue holds its
// own copy of the bytes.
func TestTheQueueKeepsItsOwnCopyOfAWrittenSlice(t *testing.T) {
	dev := &lateDevice{gate: make(chan struct{}), started: make(chan struct{}, 1), got: make(chan string, 1)}
	q := newInputQueue(dev, testLimits())
	buf := []byte("original")
	o := writeOp(buf)
	_, err := q.admitOrWait(o)
	require.NoError(t, err)
	<-dev.started
	q.close(errors.New("closed"))
	require.Error(t, within(t, o.done, "the write the close answered"))
	copy(buf, "REUSED!!")
	close(dev.gate)
	select {
	case got := <-dev.got:
		assert.Equal(t, "original", got, "the device reads what was written, not what the caller put in its slice afterwards")
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the device never got the bytes")
	}
}
