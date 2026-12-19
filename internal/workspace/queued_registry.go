package workspace

import (
	"context"
	"sync"
)

// QueuedRegistry serializes Registry mutations through a single background
// worker. Mutation methods enqueue a job and return immediately. Schemas reads
// the current snapshot without waiting, so callers may observe stale data while
// indexing is in progress.
type QueuedRegistry struct {
	registry *Registry
	queueMu  sync.Mutex
	queue    []queuedJob
	running  bool
}

type queuedJob struct {
	ctx context.Context
	run func()
}

func NewQueuedRegistry(registry *Registry) *QueuedRegistry {
	return &QueuedRegistry{registry: registry}
}

func (q *QueuedRegistry) Schemas() []Schema {
	return q.registry.Schemas()
}

func (q *QueuedRegistry) Find(path, pointer string) (Schema, bool) {
	return q.registry.Find(path, pointer)
}

func (q *QueuedRegistry) Index(ctx context.Context, scope Scope) {
	q.enqueue(ctx, func() {
		q.registry.Index(ctx, scope)
	})
}

func (q *QueuedRegistry) Reindex(ctx context.Context, scope Scope, path, text string) {
	q.enqueue(ctx, func() {
		q.registry.Reindex(ctx, scope, path, text)
	})
}

func (q *QueuedRegistry) ReindexFile(ctx context.Context, scope Scope, path string) {
	q.enqueue(ctx, func() {
		q.registry.ReindexFile(ctx, scope, path)
	})
}

func (q *QueuedRegistry) Remove(ctx context.Context, path string) {
	q.enqueue(ctx, func() {
		q.registry.Remove(ctx, path)
	})
}

// Wait blocks until all operations queued before the call have completed or ctx
// is done.
func (q *QueuedRegistry) Wait(ctx context.Context) error {
	done := make(chan struct{})
	q.enqueue(ctx, func() { close(done) })
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (q *QueuedRegistry) enqueue(ctx context.Context, run func()) {
	q.queueMu.Lock()
	q.queue = append(q.queue, queuedJob{ctx: ctx, run: run})
	if q.running {
		q.queueMu.Unlock()
		return
	}
	q.running = true
	q.queueMu.Unlock()

	go q.runWorker()
}

func (q *QueuedRegistry) runWorker() {
	for {
		q.queueMu.Lock()
		if len(q.queue) == 0 {
			q.running = false
			q.queueMu.Unlock()
			return
		}
		j := q.queue[0]
		q.queue[0] = queuedJob{}
		q.queue = q.queue[1:]
		if len(q.queue) == 0 {
			q.queue = nil
		}
		q.queueMu.Unlock()
		q.runJob(j)
	}
}

func (q *QueuedRegistry) runJob(j queuedJob) {
	defer func() {
		if r := recover(); r != nil {
			q.registry.log.ErrorContext(j.ctx, "panic during registry job", "panic", r)
		}
	}()
	j.run()
}
