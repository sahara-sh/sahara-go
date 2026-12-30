package sahara

const (
	// Contract, shapes: the unit of Limits.CPU, so that a whole processor is 1000.
	millicpuInACPU = 1000
	// Contract, shapes: the unit of Limits.Memory, which is the byte.
	bytesInAGiB = 1 << 30
)

// CPUs is a number of processors in the unit of [Limits].CPU.
func CPUs(count int64) int64 { return count * millicpuInACPU }

// GiB is a number of GiB in the unit of [Limits].Memory.
func GiB(count int64) int64 { return count * bytesInAGiB }
