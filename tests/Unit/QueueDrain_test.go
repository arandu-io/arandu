package unit_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/arandu-io/hesape/auth"
	"github.com/arandu-io/hesape/queue"
	"github.com/arandu-io/hesape/queue/jobs"

	"github.com/arandu-io/arandu/bootstrap"
)

// What a deploy costs, measured on the one thing that can measure it.
//
// A worker settles a job on the context it ran it with: it deletes the job on
// success and releases it with a backoff on failure. So the context the
// shutdown cancels decides whether a job that was in flight when the signal
// arrived is finished or abandoned -- and an abandoned one stays invisible
// under its lease until the lease expires, then comes back with an attempt
// already spent. That is every deploy, on every queue, and nothing reports it.
//
// The assertions are made on the settlement the driver was asked for, because
// that is where the difference shows: the job marks itself deleted before the
// store is told, so asking the job answers yes on the failure this exists to
// catch.

// tenantForDrain is a tenant for the jobs below. Any job carries one -- the
// worker rebuilds a Grant from it -- and these never reach a database.
const tenantForDrain = "11111111-1111-4111-8111-111111111111"

// settlement is one thing a driver was asked to do with a job, and what the
// store would have answered on the context it was asked on.
type settlement struct {
	action string
	err    error
}

// drainQueue is a queue that hands out a fixed list of jobs and records how
// each was settled.
//
// It answers a settlement on a cancelled context with that context's error,
// which is what a store does: a cancelled context is a round trip that never
// happened.
type drainQueue struct {
	mu       sync.Mutex
	pending  []jobs.Job
	settled  []settlement
	released chan struct{}
}

func newDrainQueue(names ...string) *drainQueue {
	q := &drainQueue{released: make(chan struct{}, len(names))}
	for _, name := range names {
		q.pending = append(q.pending, jobs.Job{
			UUID:     name,
			Queue:    jobs.DefaultQueue,
			Name:     name,
			TenantID: tenantForDrain,
			Attempts: 1,
		})
	}
	return q
}

// withTimeout gives every job it is holding a timeout of its own, which is what
// ends a handler that never returns on its own.
func (q *drainQueue) withTimeout(d time.Duration) *drainQueue {
	for i := range q.pending {
		q.pending[i].Attributes.Timeout = d
	}
	return q
}

func (q *drainQueue) Pop(ctx context.Context, _ string, _ int, _ time.Duration) ([]*jobs.Job, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pending) == 0 {
		return nil, nil
	}
	next := q.pending[0]
	q.pending = q.pending[1:]
	return []*jobs.Job{jobs.Popped(q, "test", next)}, nil
}

func (q *drainQueue) record(ctx context.Context, action string) error {
	err := ctx.Err()
	q.mu.Lock()
	q.settled = append(q.settled, settlement{action: action, err: err})
	q.mu.Unlock()
	select {
	case q.released <- struct{}{}:
	default:
	}
	return err
}

func (q *drainQueue) settlements() []settlement {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]settlement(nil), q.settled...)
}

func (q *drainQueue) DeleteJob(ctx context.Context, _ *jobs.Job) error {
	return q.record(ctx, "delete")
}

func (q *drainQueue) ReleaseJob(ctx context.Context, _ *jobs.Job, _ time.Duration) error {
	return q.record(ctx, "release")
}

func (q *drainQueue) FailJob(ctx context.Context, _ *jobs.Job, _ error) error {
	return q.record(ctx, "fail")
}

// The rest of the driver contract. None of it is exercised here: the worker
// pops and settles, and a queue has to answer the other eight to be one.

func (q *drainQueue) Push(context.Context, auth.Grant, jobs.Job) error           { return nil }
func (q *drainQueue) PushOn(context.Context, auth.Grant, string, jobs.Job) error { return nil }
func (q *drainQueue) Later(context.Context, auth.Grant, time.Duration, jobs.Job) error {
	return nil
}
func (q *drainQueue) Bulk(context.Context, auth.Grant, []jobs.Job) error { return nil }

func (q *drainQueue) Size(context.Context, string) (int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.pending), nil
}

func (q *drainQueue) PendingSize(ctx context.Context, name string) (int, error) {
	return q.Size(ctx, name)
}

func (q *drainQueue) CreationTimeOfOldestPendingJob(context.Context, string) (time.Time, error) {
	return time.Time{}, nil
}
func (q *drainQueue) Clear(context.Context, string) (int, error)      { return 0, nil }
func (q *drainQueue) Failed(context.Context, int) ([]jobs.Job, error) { return nil, nil }
func (q *drainQueue) Retry(context.Context, string) error             { return nil }

// drainWorker builds a worker over store with one handler, sleeping briefly
// between empty passes so a stop is noticed without the test waiting a second
// for it.
func drainWorker(store *drainQueue, name string, h queue.HandlerFunc) *queue.Worker {
	w := queue.NewWorker(store, queue.WorkerOptions{
		Queue:       jobs.DefaultQueue,
		Concurrency: 1,
		Sleep:       time.Millisecond,
	})
	w.HandleFunc(name, h)
	return w
}

// awaitSettlement waits for the driver to have been asked to settle a job.
func awaitSettlement(t *testing.T, store *drainQueue) {
	t.Helper()
	select {
	case <-store.released:
	case <-time.After(10 * time.Second):
		t.Fatal("the worker never settled the job it was running")
	}
}

// TestAStoppedWorkerFinishesTheJobItWasRunning.
//
// The signal arrives while the handler is still working. The handler then
// finishes, and the worker deletes the job -- which it can only do on a context
// the shutdown has not cancelled.
func TestAStoppedWorkerFinishesTheJobItWasRunning(t *testing.T) {
	store := newDrainQueue("drain.success")
	started, finish, stopped := make(chan struct{}), make(chan struct{}), make(chan struct{})

	w := drainWorker(store, "drain.success", func(context.Context, auth.Grant, *jobs.Job) error {
		close(started)
		<-finish
		return nil
	})

	done := make(chan error, 1)
	go func() {
		_, err := bootstrap.DrainWorker(context.Background(), w, stopped)
		done <- err
	}()

	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the handler never ran")
	}

	close(stopped)

	// The handler is deliberately still working here. A shutdown that cancels
	// the context the worker settles on has already done so by this point, and
	// that is what the settlement below tells apart from a shutdown that only
	// stops the worker reserving more.
	time.Sleep(100 * time.Millisecond)
	close(finish)

	awaitSettlement(t, store)

	settled := store.settlements()
	if len(settled) != 1 {
		t.Fatalf("the job was settled %d times, want once: %+v", len(settled), settled)
	}
	if settled[0].action != "delete" {
		t.Fatalf("the finished job was %sd, want deleted", settled[0].action)
	}
	if settled[0].err != nil {
		t.Errorf("the finished job was deleted on a context the shutdown had already cancelled (%v): "+
			"the store never hears about it, so the job stays under its lease until it expires "+
			"and comes back with an attempt already spent", settled[0].err)
	}

	select {
	case err := <-done:
		if err != nil {
			t.Errorf("the worker stopped with %v, want no error", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the worker did not stop after the signal")
	}
}

// TestAStoppedWorkerReleasesTheJobThatFailed is the other settlement.
//
// A handler that fails with attempts left has its job put back with a backoff,
// and that write is on the same context the deletion above is. A shutdown that
// cancels it turns a job that would have been retried in seconds into one that
// waits out its lease.
func TestAStoppedWorkerReleasesTheJobThatFailed(t *testing.T) {
	store := newDrainQueue("drain.failure")
	started, finish, stopped := make(chan struct{}), make(chan struct{}), make(chan struct{})

	w := drainWorker(store, "drain.failure", func(context.Context, auth.Grant, *jobs.Job) error {
		close(started)
		<-finish
		return errors.New("the handler failed")
	})

	done := make(chan error, 1)
	go func() {
		_, err := bootstrap.DrainWorker(context.Background(), w, stopped)
		done <- err
	}()

	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the handler never ran")
	}

	close(stopped)
	time.Sleep(100 * time.Millisecond)
	close(finish)

	awaitSettlement(t, store)

	settled := store.settlements()
	if len(settled) != 1 {
		t.Fatalf("the job was settled %d times, want once: %+v", len(settled), settled)
	}
	if settled[0].action != "release" {
		t.Fatalf("the failed job was %sd, want released for another attempt", settled[0].action)
	}
	if settled[0].err != nil {
		t.Errorf("the failed job was released on a context the shutdown had already cancelled (%v): "+
			"the backoff never reaches the store, so the retry waits out the lease instead", settled[0].err)
	}

	select {
	case err := <-done:
		if err != nil {
			t.Errorf("the worker stopped with %v, want no error", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the worker did not stop after the signal")
	}
}

// TestTheDrainIsBounded.
//
// The promise above is not an unbounded wait, and what bounds it is not the
// stop: a job carries the timeout that ends its handler, and one that ignores
// its context is ended by that timeout whether or not anything asked the
// process to leave. The stop means "reserve nothing more", so a second window
// measured from it would be a second way to limit the same job.
//
// Which of the two ended the handler is readable from the error it saw.
// context.DeadlineExceeded is the job's own timeout; context.Canceled would be
// a stop reaching in and cutting work the store had already handed over -- and
// the settlement the two tests above are about with it.
func TestTheDrainIsBounded(t *testing.T) {
	store := newDrainQueue("drain.hangs").withTimeout(100 * time.Millisecond)
	started, stopped := make(chan struct{}), make(chan struct{})
	ended := make(chan error, 1)

	w := drainWorker(store, "drain.hangs", func(ctx context.Context, _ auth.Grant, _ *jobs.Job) error {
		close(started)
		<-ctx.Done()
		ended <- ctx.Err()
		return ctx.Err()
	})

	done := make(chan error, 1)
	go func() {
		_, err := bootstrap.DrainWorker(context.Background(), w, stopped)
		done <- err
	}()

	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the handler never ran")
	}

	close(stopped)

	var why error
	select {
	case why = <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the handler was never ended: nothing bounds one that ignores its context, and the deploy waits on it forever")
	}

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the worker did not stop once the job it was holding was over")
	}

	if !errors.Is(why, context.DeadlineExceeded) {
		t.Errorf("the handler ended with %v, want the job's own timeout: "+
			"the stop cut work the store had already handed over", why)
	}

	settled := store.settlements()
	if len(settled) != 1 {
		t.Fatalf("the job was settled %d times, want once: %+v", len(settled), settled)
	}
	if settled[0].action != "release" {
		t.Fatalf("the job that ran out of time was %sd, want released for another attempt", settled[0].action)
	}
	if settled[0].err != nil {
		t.Errorf("it was released on a context that was already cancelled (%v): "+
			"running out of time cost the job its lease as well as the attempt", settled[0].err)
	}
}
