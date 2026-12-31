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
	var free int64
	for l := range strings.Lines(string(b)) {
		var k string
		var n int64
		fmt.Sscan(l, &k, &n)
		switch k {
		case "MemTotal:":
			m.MemoryTotal = n << 10
		case "MemAvailable:":
			free = n << 10
		}
	}
	m.MemoryUsed = m.MemoryTotal - free
	var st syscall.Statfs_t
	if syscall.Statfs(folder, &st) == nil {
		m.DiskTotal = int64(st.Blocks) * int64(st.Bsize)
		m.DiskUsed = m.DiskTotal - int64(st.Bavail)*int64(st.Bsize)
	}
	return m, true
}
