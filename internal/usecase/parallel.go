package usecase

import (
	"os"
	"runtime"
	"strconv"
	"sync"
)

// Bounded parallelism for build stages.
//
// A build is mostly a chain of heavy external tools (kotlinc, R8)
// that already use every core internally and gigabytes of heap:
// running several of those at once is what freezes a phone. The
// stages tamk itself can parallelize are the independent light
// ones around them — metadata fetches, downloads, AAR extraction,
// aapt2 resource compiles, hashing, file copies, asset encryption,
// icon rendering — and each gets a pool sized from the device, not
// a fixed number that is timid on a desktop and reckless on a
// 3 GB phone. TAMK_JOBS overrides the pool size (1 = fully serial).
//
// Cross-build contention (several `tamk build` at once) is the
// governor's job, in build_governor.go: by default only as many
// builds run at once as the device can feed, the rest wait in a
// fair queue instead of fighting over CPU and RAM.

type buildLimits struct {
	cpu      int
	ramMB    int
	io       int // hashing, copies, extraction, encryption, icons
	download int // network fetches (metadata + artifacts)
	heavy    int // aapt2 compiles (native, moderate memory)
	slots    int // simultaneous builds the governor admits
}

// computeBuildLimits derives pool sizes from CPU and RAM. Unknown
// RAM (0, non-Linux) is treated as a mid-range device, never as
// infinite: the caps below are the phone-safe ceilings.
func computeBuildLimits(cpu, ramMB int) buildLimits {
	if cpu < 1 {
		cpu = 1
	}
	limits := buildLimits{cpu: cpu, ramMB: ramMB}
	limits.io = clampInt(cpu, 2, 8)
	limits.download = clampInt(cpu*2, 4, 8)
	limits.heavy = 1
	if cpu >= 4 {
		limits.heavy = 2
	}
	if cpu >= 8 {
		limits.heavy = 3
	}
	// RAM is the binding constraint on a phone: shrink every pool
	// before the low-memory killer does it for us.
	switch {
	case ramMB > 0 && ramMB < 2048:
		limits.io = min(limits.io, 2)
		limits.download = min(limits.download, 4)
		limits.heavy = 1
	case ramMB > 0 && ramMB < 4096:
		limits.io = min(limits.io, 4)
		limits.heavy = min(limits.heavy, 2)
	}
	limits.slots = buildSlots(cpu, ramMB)
	if jobs := envJobs(); jobs > 0 {
		limits.io = jobs
		limits.download = jobs
		limits.heavy = min(jobs, 4)
	}
	return limits
}

// buildSlots is how many full builds may run at once on this
// device. One build's R8 already peaks around 1.3 GB RSS with a
// heap sized at half the RAM, so a phone (under 12 GB) runs one
// build at a time and queues the rest; bigger machines admit more,
// capped so a many-core box does not stampede itself. Unknown RAM
// admits one: queueing is recoverable, an OOM kill is not.
func buildSlots(cpu, ramMB int) int {
	if override := envInt("TAMK_BUILD_SLOTS"); override > 0 {
		return clampInt(override, 1, 8)
	}
	switch {
	case ramMB >= 24576 && cpu >= 8:
		return 3
	case ramMB >= 12288 && cpu >= 6:
		return 2
	default:
		return 1
	}
}

func currentBuildLimits() buildLimits {
	return computeBuildLimits(runtime.NumCPU(), totalRAMMB())
}

func clampInt(value, low, high int) int {
	return max(low, min(value, high))
}

func envInt(name string) int {
	value, err := strconv.Atoi(os.Getenv(name))
	if err != nil {
		return 0
	}
	return value
}

// envJobs reads TAMK_JOBS, the explicit pool-size override.
func envJobs() int {
	jobs := envInt("TAMK_JOBS")
	if jobs <= 0 {
		return 0
	}
	return clampInt(jobs, 1, 32)
}

// parallelFor runs fn(0..n-1) on a bounded pool and returns the
// first error by index, so failures are deterministic regardless
// of completion order. fn must be safe for concurrent use and
// write only to its own index. A pool of 1 (or n <= 1) runs
// inline, with no goroutines at all.
func parallelFor(n, workers int, fn func(i int) error) error {
	if n <= 0 {
		return nil
	}
	if workers <= 1 || n == 1 {
		for i := 0; i < n; i++ {
			if err := fn(i); err != nil {
				return err
			}
		}
		return nil
	}
	if workers > n {
		workers = n
	}
	errs := make([]error, n)
	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				errs[i] = fn(i)
			}
		}()
	}
	for i := 0; i < n; i++ {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
