package thorvg

import (
	"syscall"

	"github.com/tetratelabs/wazero/experimental"
)

// allocator backs each instance's linear memory with one anonymous mapping
// the size of the cap. memory.grow then only extends the slice: nothing is
// copied, the kernel commits pages as the guest touches them, and closing
// the instance hands them all back at once instead of waiting for the GC.
// That takes less than half the memory that Go's slices do. What it implements is an
// experimental interface of wazero's: look at it again with every new version.
func allocator() experimental.MemoryAllocator {
	return experimental.MemoryAllocatorFunc(func(_, max uint64) experimental.LinearMemory {
		size := min(max, MemoryLimit)
		buf, err := syscall.Mmap(-1, 0, int(size), syscall.PROT_READ|syscall.PROT_WRITE,
			syscall.MAP_PRIVATE|syscall.MAP_ANON|syscall.MAP_NORESERVE)
		if err != nil {
			// Out of address space: grow a Go slice instead.
			return &sliceMemory{max: size}
		}
		return &mmapMemory{buf: buf}
	})
}

type mmapMemory struct{ buf []byte }

func (m *mmapMemory) Reallocate(size uint64) []byte {
	if size > uint64(len(m.buf)) {
		return nil
	}
	return m.buf[:size]
}

func (m *mmapMemory) Free() {
	if m.buf != nil {
		_ = syscall.Munmap(m.buf)
		m.buf = nil
	}
}

// sliceMemory grows like wazero's own memory: by copying into a larger
// slice.
type sliceMemory struct {
	buf []byte
	max uint64
}

func (m *sliceMemory) Reallocate(size uint64) []byte {
	if size > m.max {
		return nil
	}
	if size > uint64(cap(m.buf)) {
		buf := make([]byte, size)
		copy(buf, m.buf)
		m.buf = buf
	}
	m.buf = m.buf[:size]
	return m.buf
}

func (m *sliceMemory) Free() { m.buf = nil }
