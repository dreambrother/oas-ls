package handler

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestDebounce_RescheduleAndCallOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		debouncer := &TimerDebouncer{}
		before := time.Now()
		calls := make(chan time.Time, 2)

		debouncer.Debounce("1", time.Second, func() {
			calls <- time.Now()
		})
		time.Sleep(550 * time.Millisecond)
		debouncer.Debounce("1", time.Second, func() {
			calls <- time.Now()
		})

		var call time.Time
		select {
		case call = <-calls:
		case <-time.After(2 * time.Second):
			t.Fatal("expected debounced call, but none arrived")
		}
		if call.Sub(before) < 1500*time.Millisecond {
			t.Fatalf("expected call after %d ms delay, but was %q", 1500, call.Sub(before))
		}

		// Give a stray second call a chance to show up before declaring success.
		select {
		case extra := <-calls:
			t.Fatalf("expected only 1 debounced call, but got another after %q", extra.Sub(before))
		case <-time.After(200 * time.Millisecond):
		}
	})
}

func TestDebounce_IndependentCalls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		debouncer := &TimerDebouncer{}
		calls := make(chan time.Time, 2)

		debouncer.Debounce("1", 300*time.Millisecond, func() {
			calls <- time.Now()
		})
		debouncer.Debounce("2", 300*time.Millisecond, func() {
			calls <- time.Now()
		})

		for i := range 2 {
			select {
			case <-calls:
			case <-time.After(time.Second):
				t.Fatalf("expected 2 debounced calls, but got only %d", i)
			}
		}
	})
}

func TestDebounce_LastCallbackWins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		debouncer := &TimerDebouncer{}
		calls := make(chan string, 2)

		debouncer.Debounce("1", time.Second, func() {
			calls <- "first"
		})
		time.Sleep(100 * time.Millisecond)
		debouncer.Debounce("1", time.Second, func() {
			calls <- "second"
		})

		select {
		case got := <-calls:
			if got != "second" {
				t.Fatalf("expected the last debounced callback to run, but %q ran", got)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("expected debounced call, but none arrived")
		}

		select {
		case extra := <-calls:
			t.Fatalf("expected only 1 debounced call, but got another (%q)", extra)
		case <-time.After(200 * time.Millisecond):
		}
	})
}

func TestDebounce_StopCancelsPending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		debouncer := &TimerDebouncer{}
		calls := make(chan struct{}, 1)

		debouncer.Debounce("1", 50*time.Millisecond, func() {
			calls <- struct{}{}
		})
		debouncer.Stop()

		select {
		case <-calls:
			t.Fatal("expected the pending call to be canceled by Stop")
		case <-time.After(200 * time.Millisecond):
		}
	})
}

func TestDebounce_Cancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		debouncer := &TimerDebouncer{}
		calls := make(chan struct{}, 1)

		debouncer.Debounce("1", 50*time.Millisecond, func() {
			calls <- struct{}{}
		})
		debouncer.Cancel("1")

		select {
		case <-calls:
			t.Fatal("expected the pending call to be canceled by Cancel")
		case <-time.After(200 * time.Millisecond):
		}
	})
}
