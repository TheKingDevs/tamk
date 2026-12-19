package usecase

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestComputeBuildLimits(t *testing.T) {
	cases := []struct {
		cpu, ramMB          int
		io, download, heavy int
		slots               int
	}{
		{8, 8192, 8, 8, 3, 1},   // phone: wide pools, one build
		{4, 4096, 4, 8, 2, 1},   // small phone
		{8, 2048, 4, 8, 2, 1},   // RAM binds before CPU
		{8, 1024, 2, 4, 1, 1},   // weak device: everything shrinks
		{2, 2048, 2, 4, 1, 1},   // few cores
		{16, 32768, 8, 8, 3, 3}, // desktop
		{8, 16384, 8, 8, 3, 2},  // big laptop
		{8, 0, 8, 8, 3, 1},      // unknown RAM: one build, capped pools
		{1, 512, 2, 4, 1, 1},    // floor values
	}
	for _, tc := range cases {
		limits := computeBuildLimits(tc.cpu, tc.ramMB)
		if limits.io != tc.io || limits.download != tc.download ||
			limits.heavy != tc.heavy || limits.slots != tc.slots {
			t.Errorf("computeBuildLimits(%d, %d) = %+v, want io=%d download=%d heavy=%d slots=%d",
				tc.cpu, tc.ramMB, limits, tc.io, tc.download, tc.heavy, tc.slots)
		}
	}
}

func TestBuildLimitsEnvOverrides(t *testing.T) {
	t.Setenv("TAMK_JOBS", "1")
	limits := computeBuildLimits(8, 8192)
	if limits.io != 1 || limits.download != 1 || limits.heavy != 1 {
		t.Errorf("TAMK_JOBS=1 must serialize pools: %+v", limits)
	}
	t.Setenv("TAMK_JOBS", "")
	t.Setenv("TAMK_BUILD_SLOTS", "4")
	if got := computeBuildLimits(4, 4096).slots; got != 4 {
		t.Errorf("TAMK_BUILD_SLOTS=4 slots = %d", got)
	}
	t.Setenv("TAMK_BUILD_SLOTS", "99")
	if got := computeBuildLimits(4, 4096).slots; got != 8 {
		t.Errorf("TAMK_BUILD_SLOTS cap slots = %d, want 8", got)
	}
}

func TestParallelForBoundedAndDeterministic(t *testing.T) {
	var running, peak atomic.Int32
	err := parallelFor(50, 4, func(i int) error {
		cur := running.Add(1)
		for {
			old := peak.Load()
			if cur <= old || peak.CompareAndSwap(old, cur) {
				break
			}
		}
		time.Sleep(time.Millisecond)
		running.Add(-1)
		if i == 7 || i == 3 {
			return fmt.Errorf("err-%d", i)
		}
		return nil
	})
	if err == nil || err.Error() != "err-3" {
		t.Errorf("first error by index = %v, want err-3", err)
	}
	if peak.Load() > 4 {
		t.Errorf("peak concurrency = %d, want <= 4", peak.Load())
	}
	if peak.Load() < 2 {
		t.Errorf("peak concurrency = %d, work did not parallelize", peak.Load())
	}
	// Serial pool runs inline in order.
	var order []int
	_ = parallelFor(5, 1, func(i int) error {
		order = append(order, i)
		return nil
	})
	if fmt.Sprint(order) != "[0 1 2 3 4]" {
		t.Errorf("serial order = %v", order)
	}
	if err := parallelFor(0, 4, func(i int) error { return errors.New("x") }); err != nil {
		t.Errorf("empty parallelFor = %v", err)
	}
}

func testGovernor(t *testing.T, slots int) *buildGovernor {
	t.Helper()
	g := newBuildGovernor(t.TempDir(), buildLimits{slots: slots})
	g.stale = 300 * time.Millisecond
	g.poll = 10 * time.Millisecond
	return g
}

func TestGovernorSecondBuildWaits(t *testing.T) {
	g := testGovernor(t, 1)
	ctx := context.Background()
	first, err := g.acquire(ctx, "first")
	if err != nil {
		t.Fatal(err)
	}
	acquired := make(chan *governorLease, 1)
	go func() {
		lease, err := g.acquire(ctx, "second")
		if err != nil {
			t.Error(err)
			acquired <- nil
			return
		}
		acquired <- lease
	}()
	select {
	case <-acquired:
		t.Fatal("second build acquired while the first held the only slot")
	case <-time.After(150 * time.Millisecond):
	}
	first.release()
	select {
	case lease := <-acquired:
		if lease == nil {
			t.Fatal("second build failed to acquire after release")
		}
		lease.release()
	case <-time.After(2 * time.Second):
		t.Fatal("second build never acquired after release")
	}
}

func TestGovernorFairQueueOrder(t *testing.T) {
	g := testGovernor(t, 1)
	ctx := context.Background()
	first, err := g.acquire(ctx, "first")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var order []string
	var wg sync.WaitGroup
	for _, name := range []string{"second", "third", "fourth"} {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			// Stagger arrivals so queue order is defined.
			time.Sleep(time.Duration(len(name)) * 20 * time.Millisecond)
			lease, err := g.acquire(ctx, name)
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			order = append(order, name)
			mu.Unlock()
			lease.release()
		}(name)
	}
	time.Sleep(250 * time.Millisecond)
	first.release()
	wg.Wait()
	// Arrival stagger: third(5)=100ms, second(6)=120ms, fourth(6)=120ms.
	// The head of the queue must go first; exact tail order between
	// simultaneous arrivals is not asserted.
	if len(order) != 3 || order[0] != "third" {
		t.Errorf("acquisition order = %v, want third first (earliest ticket)", order)
	}
}

func TestGovernorReclaimsCrashedSlot(t *testing.T) {
	g := testGovernor(t, 1)
	if err := os.MkdirAll(g.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// A crashed build: lock file with a dead heartbeat.
	lock := filepath.Join(g.dir, "slot-0.lock")
	if err := os.WriteFile(lock, []byte("dead-token\n999999\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(lock, old, old); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	lease, err := g.acquire(ctx, "after-crash")
	if err != nil {
		t.Fatalf("stale slot not reclaimed: %v", err)
	}
	lease.release()
	if _, err := os.Stat(lock); !os.IsNotExist(err) {
		t.Errorf("slot lock remains after release: %v", err)
	}
}

func TestGovernorReleaseKeepsForeignSlot(t *testing.T) {
	g := testGovernor(t, 1)
	lease, err := g.acquire(context.Background(), "mine")
	if err != nil {
		t.Fatal(err)
	}
	// Someone else legitimately took over (our heartbeat lapsed):
	// releasing must not delete their lock.
	if err := os.WriteFile(lease.slotPath, []byte("other-token\n1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	lease.release()
	if _, err := os.Stat(lease.slotPath); err != nil {
		t.Errorf("foreign slot deleted by release: %v", err)
	}
}

func TestGovernorContextCancelWhileWaiting(t *testing.T) {
	g := testGovernor(t, 1)
	first, err := g.acquire(context.Background(), "first")
	if err != nil {
		t.Fatal(err)
	}
	defer first.release()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := g.acquire(ctx, "waiter"); err == nil {
		t.Fatal("cancelled waiter must not acquire")
	}
}

func TestForceParallelEnv(t *testing.T) {
	t.Setenv("TAMK_FORCE_PARALLEL", "")
	if forceParallelBuilds() {
		t.Error("empty TAMK_FORCE_PARALLEL must not force")
	}
	t.Setenv("TAMK_FORCE_PARALLEL", "1")
	if !forceParallelBuilds() {
		t.Error("TAMK_FORCE_PARALLEL=1 must force")
	}
}
