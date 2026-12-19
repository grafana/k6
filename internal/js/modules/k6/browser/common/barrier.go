package common

import (
	"context"
	"sync"
	"time"
)

// Barrier coordinates waiting for any top-frame navigations triggered during an action.
type Barrier struct {
	mu      sync.Mutex
	pending int
	done    chan struct{}
	err     error
}

// NewBarrier creates a new Barrier.
func NewBarrier() *Barrier {
	return &Barrier{}
}

// AddFrameNavigation registers a pending navigation wait on frame if it is a top-level frame.
func (b *Barrier) AddFrameNavigation(frame *Frame) {
	if frame.parentFrame != nil {
		return // We only care about top-frame navigation
	}

	ch, evCancelFn := createWaitForEventHandler(frame.ctx, frame, []string{EventFrameNavigation}, func(data any) bool {
		return true
	})

	b.mu.Lock()
	b.pending++
	if b.done == nil {
		b.done = make(chan struct{})
	}
	b.mu.Unlock()

	go func() {
		defer evCancelFn() // Remove event handler

		timer := time.NewTimer(frame.manager.timeoutSettings.navigationTimeout())
		defer timer.Stop()

		var err error
		select {
		case <-frame.ctx.Done():
		case <-timer.C:
			err = ErrTimedOut
		case <-ch:
		}
		b.finish(err)
	}()
}

func (b *Barrier) finish(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if err != nil && b.err == nil {
		b.err = err
	}
	b.pending--
	if b.pending == 0 && b.done != nil {
		close(b.done)
		b.done = nil
	}
}

// Wait blocks until all registered frame navigations complete, time out, or ctx is cancelled.
func (b *Barrier) Wait(ctx context.Context) error {
	b.mu.Lock()
	done := b.done
	err := b.err
	b.mu.Unlock()

	if done == nil {
		return err
	}

	select {
	case <-ctx.Done():
		return nil
	case <-done:
		b.mu.Lock()
		err = b.err
		b.mu.Unlock()
		return err
	}
}
