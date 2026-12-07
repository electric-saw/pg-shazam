package proxy

import (
	"sync"
	"sync/atomic"

	"github.com/electric-saw/pg-shazam/internal/pkg/log"
)

// Buffer size constants
const (
	SmallBufferSize  = 4 * 1024        // 4KB - for small messages
	MediumBufferSize = 64 * 1024       // 64KB - for typical query results
	LargeBufferSize  = 1 * 1024 * 1024 // 1MB - for large result sets
)

// BufferPool manages pooled byte slices of different sizes
type BufferPool struct {
	smallPool  *sync.Pool
	mediumPool *sync.Pool
	largePool  *sync.Pool

	// Statistics
	smallGets   uint64
	smallPuts   uint64
	mediumGets  uint64
	mediumPuts  uint64
	largeGets   uint64
	largePuts   uint64
	allocations uint64 // Buffers that exceeded large size
}

// NewBufferPool creates a new buffer pool
func NewBufferPool() *BufferPool {
	return &BufferPool{
		smallPool: &sync.Pool{
			New: func() interface{} {
				buf := make([]byte, SmallBufferSize)
				return &buf
			},
		},
		mediumPool: &sync.Pool{
			New: func() interface{} {
				buf := make([]byte, MediumBufferSize)
				return &buf
			},
		},
		largePool: &sync.Pool{
			New: func() interface{} {
				buf := make([]byte, LargeBufferSize)
				return &buf
			},
		},
	}
}

// Get returns a buffer of at least the requested size
func (bp *BufferPool) Get(size int) []byte {
	switch {
	case size <= SmallBufferSize:
		atomic.AddUint64(&bp.smallGets, 1)
		bufPtr := bp.smallPool.Get().(*[]byte)
		return (*bufPtr)[:size]
	case size <= MediumBufferSize:
		atomic.AddUint64(&bp.mediumGets, 1)
		bufPtr := bp.mediumPool.Get().(*[]byte)
		return (*bufPtr)[:size]
	case size <= LargeBufferSize:
		atomic.AddUint64(&bp.largeGets, 1)
		bufPtr := bp.largePool.Get().(*[]byte)
		return (*bufPtr)[:size]
	default:
		// For very large buffers, allocate directly
		atomic.AddUint64(&bp.allocations, 1)
		log.Debugf("Buffer pool: allocating non-pooled buffer of size %d bytes", size)
		return make([]byte, size)
	}
}

// Put returns a buffer to the pool
func (bp *BufferPool) Put(buf []byte) {
	if buf == nil {
		return
	}

	capacity := cap(buf)

	switch capacity {
	case SmallBufferSize:
		atomic.AddUint64(&bp.smallPuts, 1)
		// Reset length to full capacity
		buf = buf[:SmallBufferSize]
		bp.smallPool.Put(&buf)
	case MediumBufferSize:
		atomic.AddUint64(&bp.mediumPuts, 1)
		buf = buf[:MediumBufferSize]
		bp.mediumPool.Put(&buf)
	case LargeBufferSize:
		atomic.AddUint64(&bp.largePuts, 1)
		buf = buf[:LargeBufferSize]
		bp.largePool.Put(&buf)
	default:
		// Non-pooled buffer, let GC handle it
	}
}

// GetStats returns buffer pool statistics
func (bp *BufferPool) GetStats() BufferPoolStats {
	return BufferPoolStats{
		SmallGets:   atomic.LoadUint64(&bp.smallGets),
		SmallPuts:   atomic.LoadUint64(&bp.smallPuts),
		MediumGets:  atomic.LoadUint64(&bp.mediumGets),
		MediumPuts:  atomic.LoadUint64(&bp.mediumPuts),
		LargeGets:   atomic.LoadUint64(&bp.largeGets),
		LargePuts:   atomic.LoadUint64(&bp.largePuts),
		Allocations: atomic.LoadUint64(&bp.allocations),
	}
}

// BufferPoolStats contains buffer pool statistics
type BufferPoolStats struct {
	SmallGets   uint64
	SmallPuts   uint64
	MediumGets  uint64
	MediumPuts  uint64
	LargeGets   uint64
	LargePuts   uint64
	Allocations uint64 // Non-pooled allocations
}

// GetSmallPoolUsage returns the number of small buffers currently in use
func (s BufferPoolStats) GetSmallPoolUsage() int64 {
	return int64(s.SmallGets) - int64(s.SmallPuts)
}

// GetMediumPoolUsage returns the number of medium buffers currently in use
func (s BufferPoolStats) GetMediumPoolUsage() int64 {
	return int64(s.MediumGets) - int64(s.MediumPuts)
}

// GetLargePoolUsage returns the number of large buffers currently in use
func (s BufferPoolStats) GetLargePoolUsage() int64 {
	return int64(s.LargeGets) - int64(s.LargePuts)
}

// GetTotalPoolUsage returns the total number of pooled buffers in use
func (s BufferPoolStats) GetTotalPoolUsage() int64 {
	return s.GetSmallPoolUsage() + s.GetMediumPoolUsage() + s.GetLargePoolUsage()
}

// GetReuseRate returns the buffer reuse rate as a percentage
func (s BufferPoolStats) GetReuseRate() float64 {
	totalGets := s.SmallGets + s.MediumGets + s.LargeGets
	if totalGets == 0 {
		return 0.0
	}
	// Estimate reuse: if we have more gets than puts, some were created new
	// A high reuse rate means most gets are returning existing buffers
	totalPuts := s.SmallPuts + s.MediumPuts + s.LargePuts
	if totalPuts > totalGets {
		return 100.0
	}
	return float64(totalPuts) / float64(totalGets) * 100.0
}

// GlobalBufferPool is the singleton buffer pool instance
var GlobalBufferPool *BufferPool

// InitGlobalBufferPool initializes the global buffer pool
func InitGlobalBufferPool() {
	GlobalBufferPool = NewBufferPool()
	log.Infof("[BufferPool] Global buffer pool initialized with sizes: 4KB, 64KB, 1MB")
}

// GetBuffer is a convenience function that uses the global buffer pool
func GetBuffer(size int) []byte {
	if GlobalBufferPool == nil {
		return make([]byte, size)
	}
	return GlobalBufferPool.Get(size)
}

// PutBuffer is a convenience function that uses the global buffer pool
func PutBuffer(buf []byte) {
	if GlobalBufferPool != nil {
		GlobalBufferPool.Put(buf)
	}
}
