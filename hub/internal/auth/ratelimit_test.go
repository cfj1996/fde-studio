package auth

import (
	"context"
	"testing"
	"time"
)

func TestInMemoryLoginRateLimiter(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	rl := NewInMemoryLoginRateLimiter(3, 15*time.Minute)
	rl.now = func() time.Time { return now }

	for i := 0; i < 3; i++ {
		if blocked, _ := rl.IsBlocked(ctx, "10.0.0.1", "ten1", "a@b.com"); blocked {
			t.Fatalf("attempt %d should not be blocked yet", i)
		}
		_ = rl.RecordFailure(ctx, "10.0.0.1", "ten1", "a@b.com")
	}

	// Same IP or same tenant:email must now be blocked.
	if blocked, _ := rl.IsBlocked(ctx, "10.0.0.1", "ten1", "other@b.com"); !blocked {
		t.Fatal("expected IP to be blocked after 3 failures")
	}
	if blocked, _ := rl.IsBlocked(ctx, "10.0.0.2", "ten1", "A@B.COM"); !blocked {
		t.Fatal("expected tenant:email to be blocked after 3 failures")
	}

	// Different IP & email stays allowed.
	if blocked, _ := rl.IsBlocked(ctx, "10.0.0.9", "ten1", "clean@b.com"); blocked {
		t.Fatal("expected unrelated IP & email to remain allowed")
	}

	// After window expires, lock clears.
	now = now.Add(16 * time.Minute)
	if blocked, _ := rl.IsBlocked(ctx, "10.0.0.1", "ten1", "a@b.com"); blocked {
		t.Fatal("expected lock to expire after window")
	}
}
