package checks

import (
	"context"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
)

// start asks for a worker from a goroutine, and returns once that goroutine waits for it, so that the order in which
// the goroutines wait is the order of the calls. The goroutine records its name when it gets one, and gives it back.
func startWaiter(t *testing.T, s *scheduler, cl class, connection, name string, mu *sync.Mutex, order *[]string) {
	t.Helper()
	go func() {
		w, err := s.acquire(t.Context(), cl, connection)
		if err != nil {
			return
		}
		mu.Lock()
		*order = append(*order, name)
		mu.Unlock()
		s.release(w)
	}()
	synctest.Wait()
}

// Waiting work gets workers by class, and within a class round robin across connections: every connection that waits has a
// turn before any has two.
func TestSchedulerSharesWorkersFairly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newScheduler(1, nil, nil)
		held, err := s.acquire(t.Context(), classEvent, "held")
		if err != nil {
			t.Fatal(err)
		}
		var mu sync.Mutex
		var order []string
		startWaiter(t, s, classEvent, "A", "A1", &mu, &order)
		startWaiter(t, s, classEvent, "A", "A2", &mu, &order)
		startWaiter(t, s, classBackground, "C", "C1", &mu, &order)
		startWaiter(t, s, classEvent, "B", "B1", &mu, &order)
		startWaiter(t, s, classEvent, "A", "A3", &mu, &order)
		startWaiter(t, s, classEvent, "D", "D1", &mu, &order)
		s.release(held)
		synctest.Wait()
		want := []string{"A1", "B1", "D1", "A2", "A3", "C1"}
		if !slices.Equal(order, want) {
			t.Fatalf("order of service = %v, want %v", order, want)
		}
		if len(s.free) != 1 {
			t.Fatalf("free workers = %d, want the one that was handed on", len(s.free))
		}
	})
}

// A wait that ends because its context did gives nothing up, and a worker that was handed over at that moment is not lost.
func TestSchedulerKeepsEveryWorkerWhenAWaitIsCancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newScheduler(1, nil, nil)
		held, err := s.acquire(t.Context(), classEvent, "held")
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		failed := make(chan error, 1)
		go func() {
			_, acquireErr := s.acquire(ctx, classEvent, "A")
			failed <- acquireErr
		}()
		synctest.Wait()
		cancel()
		if acquireErr := <-failed; acquireErr == nil {
			t.Fatal("a cancelled wait got a worker")
		}
		s.release(held)
		w, err := s.acquire(t.Context(), classEvent, "B")
		if err != nil {
			t.Fatal(err)
		}
		s.release(w)
		if len(s.free) != 1 || len(s.queues[classEvent].order) != 0 {
			t.Fatalf("free = %d, queued connections = %v, want one worker and no waiter", len(s.free), s.queues[classEvent].order)
		}
	})
}
