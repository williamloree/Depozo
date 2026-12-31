//go:build !linux

package ci

// Machine is only known on Linux, where servers run.
type Machine struct {
	MemoryUsed, MemoryTotal int64
	DiskUsed, DiskTotal     int64
	busy, total             uint64
}

func ReadMachine(string) (m Machine, ok bool) { return m, false }
