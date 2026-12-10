// Package worker runs AI triage in the background so POST /tickets can
// return immediately.
//
// Durability comes from the database, not the in-memory queue: every ticket
// starts with triage_status=pending. The queue only holds ticket ids as a
// fast path. If the queue is full, or the process dies, nothing is lost:
// Resume (at start-up) and the periodic sweep re-enqueue pending tickets,
// and ClaimTriage's conditional UPDATE makes duplicate enqueues harmless.
package worker

import (
	"context"
	"errors"
	"sync"
	"time"

	"go.uber.org/zap"

	"helpdesk-ai/internal/models"
	"helpdesk-ai/internal/triage"
)

// Store is the persistence the pool needs (implemented by *store.Store).
type Store interface {
	ClaimTriage(ctx context.Context, ticketID int64) (triage.Input, bool, error)
	SaveTriage(ctx context.Context, ticketID int64, r triage.Result) (models.AIDraft, error)
	FailTriage(ctx context.Context, ticketID int64, reason string) error
	ReleaseTriage(ctx context.Context, ticketID int64) error
	ResetRunningTriage(ctx context.Context) (int64, error)
	PendingTriage(ctx context.Context, limit int) ([]int64, error)
}

// Triager runs the agent (implemented by *triage.Triager).
type Triager interface {
	Triage(ctx context.Context, in triage.Input) (triage.Result, error)
}

// Options tunes the pool.
type Options struct {
	Workers    int           // concurrent agent runs
	QueueSize  int           // buffered ids
	JobTimeout time.Duration // per-ticket limit
	SweepEvery time.Duration // how often to re-scan for pending tickets (0 = never)
}

// Pool is a fixed set of goroutines reading ticket ids from a channel.
type Pool struct {
	store   Store
	triager Triager
	opts    Options
	log     *zap.Logger

	queue  chan int64
	ctx    context.Context // cancelled by Stop; parent of every job
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu      sync.Mutex
	started bool
	stopped bool
}

// New creates a pool. Call Start to launch the workers.
func New(st Store, tr Triager, opts Options, log *zap.Logger) *Pool {
	if opts.Workers < 1 {
		opts.Workers = 1
	}
	if opts.QueueSize < 1 {
		opts.QueueSize = 100
	}
	if opts.JobTimeout <= 0 {
		opts.JobTimeout = 5 * time.Minute
	}
	if log == nil {
		log = zap.NewNop()
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Pool{store: st, triager: tr, opts: opts, log: log,
		queue: make(chan int64, opts.QueueSize), ctx: ctx, cancel: cancel}
}

// Start launches the workers and, if configured, the sweeper.
func (p *Pool) Start() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.started || p.stopped {
		return
	}
	p.started = true
	for i := 0; i < p.opts.Workers; i++ {
		p.wg.Add(1)
		go p.work(i)
	}
	if p.opts.SweepEvery > 0 {
		p.wg.Add(1)
		go p.sweep()
	}
	p.log.Info("triage pool started", zap.Int("workers", p.opts.Workers), zap.Int("queue", p.opts.QueueSize))
}

// Enqueue schedules a ticket without blocking. It returns false if the pool
// is stopped or the queue is full; the ticket stays pending in the database
// and the next sweep or restart picks it up.
func (p *Pool) Enqueue(ticketID int64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped {
		return false
	}
	select {
	case p.queue <- ticketID:
		return true
	default:
		p.log.Warn("triage queue full; ticket will be picked up by the sweeper", zap.Int64("ticket_id", ticketID))
		return false
	}
}

// Resume recovers after a restart: tickets left "running" by a crash go back
// to pending, then every pending ticket is enqueued. Call it once, after
// Start, before serving traffic.
func (p *Pool) Resume(ctx context.Context) (int, error) {
	reset, err := p.store.ResetRunningTriage(ctx)
	if err != nil {
		return 0, err
	}
	if reset > 0 {
		p.log.Info("reset interrupted triage jobs", zap.Int64("count", reset))
	}
	return p.enqueuePending(ctx)
}

func (p *Pool) enqueuePending(ctx context.Context) (int, error) {
	ids, err := p.store.PendingTriage(ctx, p.opts.QueueSize)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		if p.Enqueue(id) {
			n++
		}
	}
	return n, nil
}

// Stop cancels running jobs (they are released back to pending so the next
// start resumes them), and waits for the workers to exit or ctx to expire.
func (p *Pool) Stop(ctx context.Context) error {
	p.mu.Lock()
	p.stopped = true
	p.mu.Unlock()
	p.cancel()

	done := make(chan struct{})
	go func() { p.wg.Wait(); close(done) }()
	select {
	case <-done:
		p.log.Info("triage pool stopped")
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *Pool) work(n int) {
	defer p.wg.Done()
	for {
		select {
		case <-p.ctx.Done():
			return
		case id := <-p.queue:
			p.Process(p.ctx, id)
		}
	}
}

func (p *Pool) sweep() {
	defer p.wg.Done()
	t := time.NewTicker(p.opts.SweepEvery)
	defer t.Stop()
	for {
		select {
		case <-p.ctx.Done():
			return
		case <-t.C:
			if n, err := p.enqueuePending(p.ctx); err != nil && p.ctx.Err() == nil {
				p.log.Error("triage sweep failed", zap.Error(err))
			} else if n > 0 {
				p.log.Info("triage sweep enqueued tickets", zap.Int("count", n))
			}
		}
	}
}

// Process claims and triages one ticket. It is exported so cmd/triage and
// tests can run a single job synchronously.
func (p *Pool) Process(ctx context.Context, ticketID int64) {
	log := p.log.With(zap.Int64("ticket_id", ticketID))
	in, ok, err := p.store.ClaimTriage(ctx, ticketID)
	if err != nil {
		log.Error("claim triage", zap.Error(err))
		return
	}
	if !ok {
		log.Debug("ticket not pending; skipping")
		return
	}

	start := time.Now()
	jobCtx, cancel := context.WithTimeout(ctx, p.opts.JobTimeout)
	res, err := p.triager.Triage(jobCtx, in)
	cancel()

	// Use a fresh context for bookkeeping so it still runs during shutdown.
	bg, cancelBG := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelBG()

	if err != nil {
		if ctx.Err() != nil { // shutting down: not the ticket's fault
			log.Info("triage interrupted by shutdown; released to pending")
			if err := p.store.ReleaseTriage(bg, ticketID); err != nil {
				log.Error("release triage", zap.Error(err))
			}
			return
		}
		if errors.Is(err, context.DeadlineExceeded) {
			err = errors.New("triage timed out after " + p.opts.JobTimeout.String())
		}
		log.Warn("triage failed", zap.Error(err), zap.Duration("took", time.Since(start)))
		if err := p.store.FailTriage(bg, ticketID, err.Error()); err != nil {
			log.Error("mark triage failed", zap.Error(err))
		}
		return
	}

	d, err := p.store.SaveTriage(bg, ticketID, res)
	if err != nil {
		log.Error("save triage", zap.Error(err))
		_ = p.store.FailTriage(bg, ticketID, "could not save draft: "+err.Error())
		return
	}
	log.Info("triage done", zap.Int64("draft_id", d.ID), zap.String("category", res.Category),
		zap.String("priority", res.Priority), zap.Int("steps", res.Steps), zap.Duration("took", time.Since(start)))
}
