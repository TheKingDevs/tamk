package usecase

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/TheKingDevs/tamk/pkg/logger"
	"github.com/TheKingDevs/tamk/pkg/progress"
)

// Build governor: several `tamk build` processes on one device.
//
// Each build's heavy tools (kotlinc, R8) already saturate the CPU
// and take a heap sized from the RAM, so N builds at once do not
// finish N times faster — they thrash, and on a phone the whole
// device stutters or the low-memory killer picks a victim. The
// governor admits only as many simultaneous builds as the device
// can feed (buildSlots: one on a phone) and queues the rest
// fairly, with a clear waiting message and real elapsed time. The
// queue is files under TAMK_HOME/build-locks, so it works across
// Termux sessions with no daemon:
//
//   - a slot is a lock file created with O_EXCL, holding a token;
//     the holder heartbeats its mtime, so a crashed or killed
//     build's slot goes stale and is reclaimed instead of wedging
//     every later build;
//   - a waiter takes a ticket file named by arrival time and may
//     only claim a slot when it is at the head of the queue, so
//     builds start in the order they were launched;
//   - releasing removes the slot only when the token still matches.
//
// Forcing is explicit: --parallel on the build command, or
// TAMK_FORCE_PARALLEL=1, skips the governor entirely. TAMK_BUILD_SLOTS
// raises or lowers the admitted count.

const (
	governorHeartbeat = 5 * time.Second
	governorStale     = 30 * time.Second
	governorPoll      = 250 * time.Millisecond
)

type buildGovernor struct {
	dir   string
	slots int
	// Test seams: stale/poll intervals shrink in tests.
	stale time.Duration
	poll  time.Duration
}

type governorLease struct {
	slotPath string
	token    string
	stop     chan struct{}
	done     chan struct{}
}

// forceParallelBuilds reports whether the user explicitly opted
// out of the governor for this process.
func forceParallelBuilds() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("TAMK_FORCE_PARALLEL"))) {
	case "1", "true", "yes":
		return true
	}
	return false
}

func newBuildGovernor(tamkHome string, limits buildLimits) *buildGovernor {
	return &buildGovernor{
		dir:   filepath.Join(tamkHome, "build-locks"),
		slots: max(1, limits.slots),
		stale: governorStale,
		poll:  governorPoll,
	}
}

// acquire waits for a build slot and returns the lease. Waiting is
// announced once, behind the honest loading spinner (real elapsed
// time, queue position, no invented percentage), and only when the
// build actually has to wait.
func (g *buildGovernor) acquire(ctx context.Context, label string) (*governorLease, error) {
	if err := os.MkdirAll(g.dir, 0o700); err != nil {
		return nil, fmt.Errorf("build governor: %w", err)
	}
	token := governorToken()
	ticketName := fmt.Sprintf("ticket-%020d-%d-%s", time.Now().UnixNano(), os.Getpid(), token)
	ticketPath := filepath.Join(g.dir, ticketName)
	if err := os.WriteFile(ticketPath, []byte(label), 0o600); err != nil {
		return nil, fmt.Errorf("build governor: %w", err)
	}
	defer os.Remove(ticketPath)

	var spinner *progress.Spinner
	waited := false
	heartbeat := time.NewTicker(governorHeartbeat)
	defer heartbeat.Stop()
	for {
		g.reclaimStale()
		position := g.queuePosition(ticketName)
		if position < g.slots {
			if lease, ok := g.tryClaim(token); ok {
				if spinner != nil {
					spinner.DoneMsg("Build slot acquired")
				} else if waited {
					logger.Info("Build slot acquired")
				}
				lease.startHeartbeat()
				return lease, nil
			}
		}
		if spinner == nil {
			waited = true
			spinner = progress.Start(os.Stderr,
				"Waiting for another build to finish (device limit: "+
					strconv.Itoa(g.slots)+" at a time; --parallel forces)")
			defer spinner.Stop()
		}
		spinner.SetDetail(fmt.Sprintf("queue position %d", position+1))
		select {
		case <-ctx.Done():
			spinner.FailMsg("Stopped waiting for a build slot")
			return nil, ctx.Err()
		case <-heartbeat.C:
			now := time.Now()
			_ = os.Chtimes(ticketPath, now, now)
		case <-time.After(g.poll):
		}
	}
}

// tryClaim takes the first free slot, if any.
func (g *buildGovernor) tryClaim(token string) (*governorLease, bool) {
	for slot := 0; slot < g.slots; slot++ {
		path := filepath.Join(g.dir, fmt.Sprintf("slot-%d.lock", slot))
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			continue
		}
		_, _ = fmt.Fprintf(f, "%s\n%d\n", token, os.Getpid())
		_ = f.Close()
		return &governorLease{slotPath: path, token: token}, true
	}
	return nil, false
}

// queuePosition is the ticket's index among live tickets, in
// arrival order. Stale tickets (a waiter that died) are reclaimed
// by reclaimStale before this runs.
func (g *buildGovernor) queuePosition(ticketName string) int {
	entries, err := os.ReadDir(g.dir)
	if err != nil {
		return 0
	}
	var tickets []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "ticket-") {
			tickets = append(tickets, entry.Name())
		}
	}
	sort.Strings(tickets)
	for i, name := range tickets {
		if name == ticketName {
			return i
		}
	}
	return len(tickets)
}

// reclaimStale removes slot locks and tickets whose heartbeat
// stopped: their owner crashed, was killed, or the device
// rebooted. A lock is renamed aside first so two reclaimers
// cannot both delete a fresh lock that replaced it.
func (g *buildGovernor) reclaimStale() {
	entries, err := os.ReadDir(g.dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-g.stale)
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "slot-") && !strings.HasPrefix(name, "ticket-") {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		path := filepath.Join(g.dir, name)
		aside := path + ".stale-" + governorToken()
		if err := os.Rename(path, aside); err == nil {
			_ = os.Remove(aside)
		}
	}
}

func (l *governorLease) startHeartbeat() {
	l.stop = make(chan struct{})
	l.done = make(chan struct{})
	go func() {
		defer close(l.done)
		ticker := time.NewTicker(governorHeartbeat)
		defer ticker.Stop()
		for {
			select {
			case <-l.stop:
				return
			case <-ticker.C:
				now := time.Now()
				_ = os.Chtimes(l.slotPath, now, now)
			}
		}
	}()
}

// release frees the slot. It removes the lock only when the token
// still matches, so a lease that was reclaimed as stale (a build
// suspended past the stale window) never deletes the slot of the
// build that legitimately took over.
func (l *governorLease) release() {
	if l == nil {
		return
	}
	if l.stop != nil {
		close(l.stop)
		<-l.done
	}
	data, err := os.ReadFile(l.slotPath) // #nosec G304 -- governor lock path under TAMK_HOME
	if err == nil && strings.HasPrefix(string(data), l.token) {
		_ = os.Remove(l.slotPath)
	}
}

func governorToken() string {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return hex.EncodeToString(buf[:])
}
