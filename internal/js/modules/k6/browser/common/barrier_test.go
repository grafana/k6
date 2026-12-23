package common

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"

	"go.k6.io/k6/v2/internal/js/modules/k6/browser/log"
)

func TestBarrier(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	log := log.NewNullLogger()

	timeoutSettings := NewTimeoutSettings(nil)
	frameManager := NewFrameManager(ctx, nil, nil, timeoutSettings, log)
	frame := NewFrame(ctx, frameManager, nil, cdp.FrameID("frame_id_0123456789"), log)

	barrier := NewBarrier()
	barrier.AddFrameNavigation(frame)
	frame.emit(EventFrameNavigation, "some data")

	err := barrier.Wait(ctx)
	require.Nil(t, err)
}

func TestBarrierNoNavigations(t *testing.T) {
	t.Parallel()

	barrier := NewBarrier()
	require.NoError(t, barrier.Wait(context.Background()))
}

func TestBarrierWaitRaceBeforeGoroutineStarts(t *testing.T) {
	t.Parallel()

	for range 20 {
		ctx, cancel := context.WithCancel(context.Background())
		log := log.NewNullLogger()
		timeoutSettings := NewTimeoutSettings(nil)
		frameManager := NewFrameManager(ctx, nil, nil, timeoutSettings, log)
		frame := NewFrame(ctx, frameManager, nil, cdp.FrameID("frame_1"), log)

		barrier := NewBarrier()
		barrier.AddFrameNavigation(frame)

		// Navigation has not finished yet, so Wait must block until waitCtx expires.
		waitCtx, waitCancel := context.WithTimeout(ctx, 15*time.Millisecond)
		start := time.Now()
		err := barrier.Wait(waitCtx)
		elapsed := time.Since(start)
		waitCancel()
		cancel()

		require.NoError(t, err)
		require.GreaterOrEqual(t, elapsed, 10*time.Millisecond,
			"Wait() returned early before AddFrameNavigation goroutine ran")
	}
}

func TestBarrierFrameContextCancelledUnblocksWait(t *testing.T) {
	t.Parallel()

	frameCtx, frameCancel := context.WithCancel(context.Background())
	log := log.NewNullLogger()
	timeoutSettings := NewTimeoutSettings(nil)
	frameManager := NewFrameManager(frameCtx, nil, nil, timeoutSettings, log)
	frame := NewFrame(frameCtx, frameManager, nil, cdp.FrameID("frame_1"), log)

	barrier := NewBarrier()
	barrier.AddFrameNavigation(frame)

	go func() {
		time.Sleep(15 * time.Millisecond)
		frameCancel()
	}()

	waitCtx, waitCancel := context.WithTimeout(context.Background(), time.Second)
	defer waitCancel()

	err := barrier.Wait(waitCtx)
	require.NoError(t, err)
	require.NoError(t, waitCtx.Err(), "Wait() should unblock when frame context is cancelled")
}

func TestBarrierTimeout(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	log := log.NewNullLogger()
	timeoutSettings := NewTimeoutSettings(nil)
	timeoutSettings.setDefaultNavigationTimeout(20 * time.Millisecond)
	frameManager := NewFrameManager(ctx, nil, nil, timeoutSettings, log)
	frame := NewFrame(ctx, frameManager, nil, cdp.FrameID("frame_1"), log)

	barrier := NewBarrier()
	barrier.AddFrameNavigation(frame)

	err := barrier.Wait(ctx)
	require.ErrorIs(t, err, ErrTimedOut)
}

//nolint:paralleltest // goleak requires sequential test execution
func TestBarrierGoroutineLeaks(t *testing.T) {
	t.Run("multiple navigations", func(t *testing.T) {
		defer goleak.VerifyNone(t, goleak.IgnoreCurrent())

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		log := log.NewNullLogger()
		timeoutSettings := NewTimeoutSettings(nil)
		frameManager := NewFrameManager(ctx, nil, nil, timeoutSettings, log)
		frame1 := NewFrame(ctx, frameManager, nil, cdp.FrameID("frame_1"), log)
		frame2 := NewFrame(ctx, frameManager, nil, cdp.FrameID("frame_2"), log)
		frame3 := NewFrame(ctx, frameManager, nil, cdp.FrameID("frame_3"), log)

		barrier := NewBarrier()
		barrier.AddFrameNavigation(frame1)
		barrier.AddFrameNavigation(frame2)
		barrier.AddFrameNavigation(frame3)

		frame1.emit(EventFrameNavigation, "nav1")
		frame2.emit(EventFrameNavigation, "nav2")
		frame3.emit(EventFrameNavigation, "nav3")

		err := barrier.Wait(ctx)
		require.NoError(t, err)
	})

	t.Run("wait context cancelled early", func(t *testing.T) {
		defer goleak.VerifyNone(t, goleak.IgnoreCurrent())

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		log := log.NewNullLogger()
		timeoutSettings := NewTimeoutSettings(nil)
		frameManager := NewFrameManager(ctx, nil, nil, timeoutSettings, log)
		frame1 := NewFrame(ctx, frameManager, nil, cdp.FrameID("frame_1"), log)
		frame2 := NewFrame(ctx, frameManager, nil, cdp.FrameID("frame_2"), log)

		barrier := NewBarrier()
		barrier.AddFrameNavigation(frame1)
		barrier.AddFrameNavigation(frame2)

		waitCtx, waitCancel := context.WithCancel(ctx)
		waitCancel()
		require.NoError(t, barrier.Wait(waitCtx))

		frame1.emit(EventFrameNavigation, "nav1")
		frame2.emit(EventFrameNavigation, "nav2")
	})
}
