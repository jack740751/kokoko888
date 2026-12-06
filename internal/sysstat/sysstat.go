// Package sysstat collects node load metrics from /proc and statfs.
package sysstat

import (
	"bufio"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

// Status mirrors the panel POST /status payload fields.
type Status struct {
	CPU       float64
	MemTotal  uint64
	MemUsed   uint64
	SwapTotal uint64
	SwapUsed  uint64
	DiskTotal uint64
	DiskUsed  uint64
}

// Collector keeps previous CPU counters to compute usage deltas.
type Collector struct {
	mu        sync.Mutex
	prevIdle  uint64
	prevTotal uint64
	hasPrev   bool
}

// Collect reads current system metrics. CPU% is computed against the
// previous sample; the first call returns 0.
func (c *Collector) Collect() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := Status{}
	st.CPU = c.cpuPercent()
	st.MemTotal, st.MemUsed, st.SwapTotal, st.SwapUsed = memInfo()
	st.DiskTotal, st.DiskUsed = diskInfo("/")
	return st
}

func (c *Collector) cpuPercent() float64 {
	idle, total, ok := readCPU()
	if !ok {
		return 0
	}
	if !c.hasPrev {
		c.prevIdle, c.prevTotal, c.hasPrev = idle, total, true
		return 0
	}
	dIdle := idle - c.prevIdle
	dTotal := total - c.prevTotal
	c.prevIdle, c.prevTotal = idle, total
	if dTotal == 0 {
		return 0
	}
	usage := 100 * (1 - float64(dIdle)/float64(dTotal))
	if usage < 0 {
		return 0
	}
	if usage > 100 {
		return 100
	}
	return usage
}

func readCPU() (idle, total uint64, ok bool) {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 5 || fields[0] != "cpu" {
			continue
		}
		var sum uint64
		for _, s := range fields[1:] {
			v, err := strconv.ParseUint(s, 10, 64)
			if err != nil {
				return 0, 0, false
			}
			sum += v
		}
		// fields: cpu user nice system idle iowait irq softirq steal ...
		idleAll, _ := strconv.ParseUint(fields[4], 10, 64) // idle
		if len(fields) > 5 {
			iowait, _ := strconv.ParseUint(fields[5], 10, 64)
			idleAll += iowait
		}
		return idleAll, sum, true
	}
	return 0, 0, false
}

func memInfo() (memTotal, memUsed, swapTotal, swapUsed uint64) {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0, 0, 0
	}
	vals := map[string]uint64{}
	for _, line := range strings.Split(string(data), "\n") {
		parts := strings.Fields(line)
		if len(parts) < 2 {
			continue
		}
		v, err := strconv.ParseUint(parts[1], 10, 64)
		if err != nil {
			continue
		}
		vals[strings.TrimSuffix(parts[0], ":")] = v * 1024 // kB -> bytes
	}
	memTotal = vals["MemTotal"]
	if avail, ok := vals["MemAvailable"]; ok && memTotal >= avail {
		memUsed = memTotal - avail
	} else if free, ok := vals["MemFree"]; ok && memTotal >= free {
		memUsed = memTotal - free
	}
	swapTotal = vals["SwapTotal"]
	if free, ok := vals["SwapFree"]; ok && swapTotal >= free {
		swapUsed = swapTotal - free
	}
	return memTotal, memUsed, swapTotal, swapUsed
}

func diskInfo(path string) (total, used uint64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0
	}
	total = st.Blocks * uint64(st.Bsize)
	free := st.Bavail * uint64(st.Bsize)
	if total >= free {
		used = total - free
	}
	return total, used
}
