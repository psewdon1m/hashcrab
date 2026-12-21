package main

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

type EdgeBench struct {
	Requests        int     `json:"requests"`
	CPUUsec         int64   `json:"cpuUsec"`
	MemoryBytes     int64   `json:"memoryBytes"`
	PeakMemoryBytes int64   `json:"peakMemoryBytes"`
	WireBytes       int64   `json:"wireBytes"`
	P50MS           float64 `json:"p50Ms"`
	P95MS           float64 `json:"p95Ms"`
	P99MS           float64 `json:"p99Ms"`
}

func cgroup(id string) (cpu, memory, peak int64, err error) {
	data, err := command("", "docker", "exec", id, "/bin/sh", "-ec",
		"awk '$1==\"usage_usec\"{print $2}' /sys/fs/cgroup/cpu.stat; cat /sys/fs/cgroup/memory.current; cat /sys/fs/cgroup/memory.peak")
	if err != nil {
		return 0, 0, 0, err
	}
	fields := strings.Fields(data)
	if len(fields) != 3 {
		return 0, 0, 0, errors.New("unexpected cgroup counters")
	}
	cpu, e1 := strconv.ParseInt(fields[0], 10, 64)
	memory, e2 := strconv.ParseInt(fields[1], 10, 64)
	peak, e3 := strconv.ParseInt(fields[2], 10, 64)
	return cpu, memory, peak, errors.Join(e1, e2, e3)
}

func measureEdge(id, host string, paths []string, hit func(string, string) (int, int, error)) (EdgeBench, error) {
	var out EdgeBench
	before, _, _, err := cgroup(id)
	if err != nil {
		return out, err
	}
	durations := make([]time.Duration, 0, len(paths))
	for _, path := range paths {
		started := time.Now()
		status, count, err := hit(host, path)
		if err != nil || status != 200 {
			return out, fmt.Errorf("resource probe failed: HTTP %d", status)
		}
		durations = append(durations, time.Since(started))
		out.WireBytes += int64(count)
	}
	after, memory, peak, err := cgroup(id)
	if err != nil {
		return out, err
	}
	slices.Sort(durations)
	if len(durations) == 0 || after < before || memory <= 0 || peak < memory {
		return out, errors.New("resource measurement unavailable")
	}
	percentile := func(p int) float64 {
		return float64(durations[(len(durations)*p+99)/100-1]) / float64(time.Millisecond)
	}
	out.Requests, out.CPUUsec, out.MemoryBytes, out.PeakMemoryBytes = len(durations), after-before, memory, peak
	out.P50MS, out.P95MS, out.P99MS = percentile(50), percentile(95), percentile(99)
	return out, nil
}
