package channels

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

type stubLeaderDriver struct {
	started atomic.Int32
	stopped atomic.Int32
}

func (d *stubLeaderDriver) Start(_ context.Context) error    { d.started.Add(1); return nil }
func (d *stubLeaderDriver) Stop() error                      { d.stopped.Add(1); return nil }
func (d *stubLeaderDriver) SendProactiveBriefing(_ context.Context, _, _, _, _ string) error {
	return nil
}
func (d *stubLeaderDriver) Status() ChannelStatus {
	return ChannelStatus{ChannelType: store.IMChannelWeComWS, State: StateConnected}
}

func TestManager_LeaderLockHeartbeatRenewsAndStopsDriverOnLoss(t *testing.T) {
	var calls atomic.Int32
	drv := &stubLeaderDriver{}

	mgr := NewManager(ManagerConfig{
		LeaderLock: func(_ context.Context, _ string, _ time.Duration) (bool, error) {
			n := calls.Add(1)
			// Initial acquire + first renewal succeed; 3rd call loses leadership
			return n <= 2, nil
		},
	})
	mgr.leaderTTL = 90 * time.Millisecond // heartbeat every 30ms

	if err := mgr.RegisterDriver("wecom-hb", store.IMChannelWeComWS, drv); err != nil {
		t.Fatalf("RegisterDriver: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := mgr.StartAll(ctx); err != nil {
		t.Fatalf("StartAll: %v", err)
	}
	defer mgr.StopAll()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if calls.Load() >= 3 && drv.stopped.Load() >= 1 {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("expected leader heartbeat renewal (>=3) and driver Stop() on loss, calls=%d stopped=%d", calls.Load(), drv.stopped.Load())
}
