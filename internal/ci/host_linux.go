package ci

import (
	"fmt"
	"os"
	"strings"
	"syscall"
)

// Machine is the computer that runs Docker: /proc shows it whole, even from a container.
type Machine struct {
	MemoryUsed, MemoryTotal int64
	DiskUsed, DiskTotal     int64
	SwapUsed, SwapTotal     int64
	Load                    [3]float64
	Uptime                  int64 // seconds
	Model                   string
	busy, total             uint64
}

func ReadMachine(folder string) (m Machine, ok bool) {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return m, false
	}
	line, _, _ := strings.Cut(string(b), "\n")
	var v [8]uint64
	fmt.Sscanf(line, "cpu %d %d %d %d %d %d %d %d", &v[0], &v[1], &v[2], &v[3], &v[4], &v[5], &v[6], &v[7])
	for i, n := range v {
		m.total += n
		if i != 3 && i != 4 { // idle and waiting for the disk
			m.busy += n
		}
	}
	b, _ = os.ReadFile("/proc/meminfo")
	var free, swap int64
	for l := range strings.Lines(string(b)) {
		var k string
		var n int64
		fmt.Sscan(l, &k, &n)
		switch k {
		case "MemTotal:":
			m.MemoryTotal = n << 10
		case "MemAvailable:":
			free = n << 10
		case "SwapTotal:":
			m.SwapTotal = n << 10
		case "SwapFree:":
			swap = n << 10
		}
	}
	m.MemoryUsed, m.SwapUsed = m.MemoryTotal-free, m.SwapTotal-swap
	b, _ = os.ReadFile("/proc/loadavg")
	fmt.Sscan(string(b), &m.Load[0], &m.Load[1], &m.Load[2])
	b, _ = os.ReadFile("/proc/uptime")
	var up float64
	fmt.Sscan(string(b), &up)
	m.Uptime = int64(up)
	b, _ = os.ReadFile("/proc/cpuinfo")
	for l := range strings.Lines(string(b)) {
		if k, v, _ := strings.Cut(l, ":"); strings.TrimSpace(k) == "model name" {
			m.Model = strings.TrimSpace(v)
			break
		}
	}
	var st syscall.Statfs_t
	if syscall.Statfs(folder, &st) == nil {
		m.DiskTotal = int64(st.Blocks) * int64(st.Bsize)
		m.DiskUsed = m.DiskTotal - int64(st.Bavail)*int64(st.Bsize)
	}
	return m, true
}
