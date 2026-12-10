package worker

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"helpdesk-ai/internal/models"
	"helpdesk-ai/internal/triage"
)

// memStore is an in-memory Store keyed by ticket id -> triage status.
type memStore struct {
	mu       sync.Mutex
	status   map[int64]string
	errors   map[int64]string
	drafts   map[int64]triage.Result
	claims   int
	claimErr error
	saveErr  error
}

func newMem(pending ...int64) *memStore {
	m := &memStore{status: map[int64]string{}, errors: map[int64]string{}, drafts: map[int64]triage.Result{}}
	for _, id := range pending {
		m.status[id] = models.TriagePending
	}
	return m
}

func (m *memStore) get(id int64) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status[id]
}

func (m *memStore) ClaimTriage(_ context.Context, id int64) (triage.Input, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.claimErr != nil {
		return triage.Input{}, false, m.claimErr
	}
	if m.status[id] != models.TriagePending {
		return triage.Input{}, false, nil
	}
	m.claims++
	m.status[id] = models.TriageRunning
	return triage.Input{TicketID: id, Subject: "s", Body: "b"}, true, nil
}

func (m *memStore) SaveTriage(_ context.Context, id int64, r triage.Result) (models.AIDraft, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.saveErr != nil {
		return models.AIDraft{}, m.saveErr
	}
	m.status[id] = models.TriageDone
	m.drafts[id] = r
	return models.AIDraft{ID: id * 10, TicketID: id}, nil
}

func (m *memStore) FailTriage(_ context.Context, id int64, reason string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.status[id] = models.TriageFailed
	m.errors[id] = reason
	return nil
}

func (m *memStore) ReleaseTriage(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.status[id] == models.TriageRunning {
		m.status[id] = models.TriagePending
	}
	return nil
}

func (m *memStore) ResetRunningTriage(context.Context) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for id, s := range m.status {
		if s == models.TriageRunning {
			m.status[id] = models.TriagePending
			n++
		}
	}
	return n, nil
}

func (m *memStore) PendingTriage(_ context.Context, limit int) ([]int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var ids []int64
	for id, s := range m.status {
		if s == models.TriagePending && len(ids) < limit {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// funcTriager adapts a function to Triager.
type funcTriager func(ctx context.Context, in triage.Input) (triage.Result, error)

func (f funcTriager) Triage(ctx context.Context, in triage.Input) (triage.Result, error) {
	return f(ctx, in)
}

var okTriager = funcTriager(func(_ context.Context, in triage.Input) (triage.Result, error) {
	return triage.Result{Category: "billing", Priority: "high", Summary: "s", ReplyDraft: "d"}, nil
})

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestPoolProcessesEnqueuedTickets(t *testing.T) {
	st := newMem(1, 2, 3)
	p := New(st, okTriager, Options{Workers: 2, QueueSize: 10}, nil)
	p.Start()
	p.Start()                                // idempotent
	for _, id := range []int64{1, 2, 3, 3} { // duplicate enqueue is harmless
		if !p.Enqueue(id) {
			t.Fatalf("enqueue %d failed", id)
		}
	}
	waitFor(t, "all done", func() bool {
		return st.get(1) == models.TriageDone && st.get(2) == models.TriageDone && st.get(3) == models.TriageDone
	})
	if err := p.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st.claims != 3 {
		t.Fatalf("claims = %d, want 3", st.claims)
	}
	if p.Enqueue(4) {
		t.Fatal("enqueue after stop should fail")
	}
}

func TestPoolMarksFailures(t *testing.T) {
	st := newMem(1, 2)
	tr := funcTriager(func(ctx context.Context, in triage.Input) (triage.Result, error) {
		if in.TicketID == 1 {
			return triage.Result{}, errors.New("agent: too many steps")
		}
		<-ctx.Done() // ticket 2 exceeds the job timeout
		return triage.Result{}, ctx.Err()
	})
	p := New(st, tr, Options{Workers: 2, JobTimeout: 50 * time.Millisecond}, nil)
	p.Process(context.Background(), 1)
	p.Process(context.Background(), 2)
	if st.get(1) != models.TriageFailed || st.errors[1] != "agent: too many steps" {
		t.Fatalf("ticket 1: %s %q", st.get(1), st.errors[1])
	}
	if st.get(2) != models.TriageFailed || st.errors[2] != "triage timed out after 50ms" {
		t.Fatalf("ticket 2: %s %q", st.get(2), st.errors[2])
	}
}

func TestPoolSaveErrorMarksFailed(t *testing.T) {
	st := newMem(1)
	st.saveErr = errors.New("db gone")
	New(st, okTriager, Options{}, nil).Process(context.Background(), 1)
	if st.get(1) != models.TriageFailed {
		t.Fatalf("status = %s", st.get(1))
	}
}

func TestPoolClaimErrorAndSkip(t *testing.T) {
	st := newMem(1)
	st.claimErr = errors.New("db gone")
	p := New(st, okTriager, Options{}, nil)
	p.Process(context.Background(), 1)
	if st.get(1) != models.TriagePending {
		t.Fatal("ticket should stay pending on claim error")
	}
	st.claimErr = nil
	p.Process(context.Background(), 99) // unknown/not pending: skipped
	if st.claims != 0 {
		t.Fatal("should not claim")
	}
}

func TestStopReleasesRunningJobs(t *testing.T) {
	st := newMem(1)
	started := make(chan struct{})
	tr := funcTriager(func(ctx context.Context, in triage.Input) (triage.Result, error) {
		close(started)
		<-ctx.Done()
		return triage.Result{}, ctx.Err()
	})
	p := New(st, tr, Options{Workers: 1}, nil)
	p.Start()
	p.Enqueue(1)
	<-started
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := p.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if st.get(1) != models.TriagePending {
		t.Fatalf("status = %s, want pending so a restart resumes it", st.get(1))
	}
}

func TestStopTimeout(t *testing.T) {
	st := newMem(1)
	release := make(chan struct{})
	tr := funcTriager(func(ctx context.Context, in triage.Input) (triage.Result, error) {
		<-release // ignores cancellation
		return triage.Result{}, errors.New("x")
	})
	p := New(st, tr, Options{Workers: 1}, nil)
	p.Start()
	p.Enqueue(1)
	waitFor(t, "running", func() bool { return st.get(1) == models.TriageRunning })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := p.Stop(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	close(release)
}

func TestResumeAfterCrash(t *testing.T) {
	st := newMem(1, 2)
	st.status[3] = models.TriageRunning // interrupted by a crash
	st.status[4] = models.TriageDone
	p := New(st, okTriager, Options{Workers: 2}, nil)
	p.Start()
	n, err := p.Resume(context.Background())
	if err != nil || n != 3 {
		t.Fatalf("Resume = %d, %v", n, err)
	}
	waitFor(t, "resumed", func() bool {
		return st.get(1) == models.TriageDone && st.get(2) == models.TriageDone && st.get(3) == models.TriageDone
	})
	_ = p.Stop(context.Background())
}

func TestQueueFullThenSweep(t *testing.T) {
	st := newMem(1, 2, 3)
	p := New(st, okTriager, Options{Workers: 1, QueueSize: 1, SweepEvery: 10 * time.Millisecond}, nil)
	// Not started yet, so the queue fills.
	if !p.Enqueue(1) || p.Enqueue(2) {
		t.Fatal("expected second enqueue to fail on a full queue")
	}
	p.Start()
	waitFor(t, "sweeper picks up the rest", func() bool {
		return st.get(1) == models.TriageDone && st.get(2) == models.TriageDone && st.get(3) == models.TriageDone
	})
	_ = p.Stop(context.Background())
}
