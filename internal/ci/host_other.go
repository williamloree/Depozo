//go:build !linux

package ci

// Machine is only known on Linux, where servers run.
type Machine struct {
	MemoryUsed, MemoryTotal int64
	DiskUsed, DiskTotal     int64
	SwapUsed, SwapTotal     int64
	Load                    [3]float64
	Uptime                  int64
	Model                   string
	busy, total             uint64
}

func ReadMachine(string) (m Machine, ok bool) { return m, false }
