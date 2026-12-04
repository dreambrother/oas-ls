package handler

import (
	"sync"
	"time"
)

type TimerDebouncer struct {
	mu      sync.Mutex
	pending map[string]*pendingCall
}

type pendingCall struct {
	timer *time.Timer
	fn    func()
}

func NewTimerDebouncer() *TimerDebouncer {
	return &TimerDebouncer{
		pending: make(map[string]*pendingCall),
	}
}

// Debounce schedules f to run after duration of inactivity for key. Repeated
// calls with the same key replace the pending callback and restart the timer,
// so the last scheduled callback is the one that runs.
func (d *TimerDebouncer) Debounce(key string, duration time.Duration, f func()) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.pending == nil {
		d.pending = make(map[string]*pendingCall)
	}

	if call, ok := d.pending[key]; ok {
		call.fn = f
		call.timer.Reset(duration)
		return
	}

	call := &pendingCall{fn: f}
	call.timer = time.AfterFunc(duration, func() {
		d.mu.Lock()
		if d.pending[key] != call {
			// Replaced or stopped while the timer was firing.
			d.mu.Unlock()
			return
		}
		delete(d.pending, key)
		fn := call.fn
		d.mu.Unlock()

		fn()
	})
	d.pending[key] = call
}

func (d *TimerDebouncer) Cancel(path string) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if call, ok := d.pending[path]; ok {
		call.timer.Stop()
		delete(d.pending, path)
	}
}

// Stop cancels all pending callbacks.
func (d *TimerDebouncer) Stop() {
	d.mu.Lock()
	defer d.mu.Unlock()

	for _, call := range d.pending {
		call.timer.Stop()
	}
	clear(d.pending)
}
