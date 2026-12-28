// Package framebus reads aligned (v1) and packed (v2) triple-buffer mappings.
package framebus

import (
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/Kuddev/reimv/internal/vm"
)

const HeaderBytes = 4096
const Version = 1
const PackedVersion = 2
const BGRA8 = 1
const magic uint64 = 0x31304d5246504e53
const writing uint32 = 1 << 31
const maxDirtyRects = 16

var ErrNoFrame = errors.New("no complete frame available")
var ErrBusy = errors.New("frame mapping has active readers")

type Rect struct{ X, Y, Width, Height uint32 }
type Buffer struct {
	life                  sync.RWMutex
	textures              [3]SharedTexture
	data                  []byte
	width, height, stride int
	version               uint32
	slotBytes             int
	unmap                 func() error
	closed                atomic.Bool
	leases                atomic.Int32
	retiring              atomic.Bool
	retired               chan struct{}
	retireErr             error
}
type Frame struct {
	Sequence, TimestampNS uint64
	Width, Height, Stride int
	ABIVersion            uint32
	Dirty                 []Rect
	Pixels                []byte
	buffer                *Buffer
	slot                  int
	released              atomic.Bool
	hasTexture            bool
	dirtyRects            [maxDirtyRects]Rect
}

// Frame leases are short-lived window-thread objects. Pooling the small lease
// header removes one heap allocation per acquired frame without pooling pixel
// mappings or extending their lifetime.
var framePool = sync.Pool{New: func() any { return new(Frame) }}

func Name(id string, display uint32) (string, error) {
	if !vm.ValidID(id) || display > 15 {
		return "", errors.New("invalid frame segment identity")
	}
	return fmt.Sprintf("sinapis-frames-%s-%d", id, display), nil
}

// OutputSize negotiates a fresh mapping from physical scanout pixels. Scale
// is the F7 sampling divisor, independent of the guest desktop's point scale.
func OutputSize(width, height, scale uint32) (int, int, error) {
	if width == 0 || height == 0 || width > 8192 || height > 8192 || (scale != 1 && scale != 2 && scale != 4) {
		return 0, 0, errors.New("invalid frame mode or scale")
	}
	return int((width + scale - 1) / scale), int((height + scale - 1) / scale), nil
}

func Layout(width, height int) (int, int, error) {
	return layout(width, height, Version)
}

// v2 has the same header and lease protocol. Only the row pitch changes.
// For an already aligned scanout use v1, avoiding two encodings of one size.
func layout(width, height int, version uint32) (int, int, error) {
	if width < 1 || height < 1 || width > 8192 || height > 8192 {
		return 0, 0, errors.New("invalid frame dimensions")
	}
	stride := width * 4
	switch version {
	case Version:
		stride = (stride + 63) &^ 63
	case PackedVersion:
		if stride%64 == 0 {
			return 0, 0, errors.New("aligned frames require ABI v1")
		}
	default:
		return 0, 0, errors.New("unsupported frame ABI")
	}
	return stride, HeaderBytes + 3*stride*height, nil
}
func Initialize(data []byte, width, height int) error {
	stride, size, err := Layout(width, height)
	if err != nil {
		return err
	}
	if len(data) != size {
		return errors.New("frame mapping has wrong length")
	}
	initializeHeader(data, width, height, stride, Version)
	return nil
}
func initializeHeader(data []byte, width, height, stride int, version uint32) {
	clear(data[:HeaderBytes])
	binary.LittleEndian.PutUint64(data, magic)
	binary.LittleEndian.PutUint32(data[8:], version)
	binary.LittleEndian.PutUint32(data[12:], HeaderBytes)
	for offset, value := range map[int]uint32{32: uint32(width), 36: uint32(height), 40: uint32(stride), 44: BGRA8} {
		binary.LittleEndian.PutUint32(data[offset:], value)
	}
	binary.LittleEndian.PutUint64(data[48:], uint64(stride*height))
}
func attach(data []byte, unmap func() error) (*Buffer, error) {
	if len(data) < HeaderBytes || uintptr(unsafe.Pointer(&data[0]))%8 != 0 {
		return nil, errors.New("unaligned or short frame mapping")
	}
	version := binary.LittleEndian.Uint32(data[8:])
	if binary.LittleEndian.Uint64(data) != magic || binary.LittleEndian.Uint32(data[12:]) != HeaderBytes || binary.LittleEndian.Uint32(data[44:]) != BGRA8 {
		return nil, errors.New("unsupported frame header")
	}
	width, height := int(binary.LittleEndian.Uint32(data[32:])), int(binary.LittleEndian.Uint32(data[36:]))
	stride, size, err := layout(width, height, version)
	if err != nil {
		return nil, err
	}
	if len(data) != size || binary.LittleEndian.Uint32(data[40:]) != uint32(stride) || binary.LittleEndian.Uint64(data[48:]) != uint64(stride*height) {
		return nil, errors.New("inconsistent frame size/stride")
	}
	return &Buffer{data: data, version: version, width: width, height: height, stride: stride, slotBytes: stride * height, unmap: unmap}, nil
}
func (b *Buffer) u32(offset int) *uint32 { return (*uint32)(unsafe.Pointer(&b.data[offset])) }
func (b *Buffer) u64(offset int) *uint64 { return (*uint64)(unsafe.Pointer(&b.data[offset])) }

// SetSubscribers is called by the engine owner as control subscriptions open or
// close. It does not schedule a timer; a producer can skip all work at zero.
func (b *Buffer) SetSubscribers(count uint32) error {
	b.life.RLock()
	defer b.life.RUnlock()
	if b.closed.Load() {
		return errors.New("frame mapping closed")
	}
	atomic.StoreUint32(b.u32(28), count)
	return nil
}

// Acquire returns the newest frame with damage relative to after. A producer
// reports only changes since its previous publication, never cumulative damage.
func (b *Buffer) Acquire(after uint64) (*Frame, error) {
	b.life.RLock()
	defer b.life.RUnlock()
	if b.closed.Load() {
		return nil, errors.New("frame mapping closed")
	}
	for attempt := 0; attempt < 24; attempt++ {
		seq := atomic.LoadUint64(b.u64(16))
		if seq == 0 || seq <= after {
			return nil, ErrNoFrame
		}
		slot := int(atomic.LoadUint32(b.u32(24)))
		if slot >= 3 {
			return nil, errors.New("invalid published frame slot")
		}
		offset := 128 + 320*slot
		state := b.u32(offset)
		readers := atomic.LoadUint32(state)
		if readers&writing != 0 || readers >= 1<<20 {
			if attempt < 4 {
				runtime.Gosched()
			} else {
				time.Sleep(50 * time.Microsecond)
			}
			continue
		}
		if !atomic.CompareAndSwapUint32(state, readers, readers+1) {
			continue
		}
		if binary.LittleEndian.Uint64(b.data[offset+8:]) != seq || atomic.LoadUint64(b.u64(16)) != seq {
			atomic.AddUint32(state, ^uint32(0))
			continue
		}
		return b.leaseSlot(slot, seq, after != 0 && seq-after == 1)
	}
	return nil, ErrNoFrame
}

// leaseSlot takes ownership of one pin while life is read-locked.
func (b *Buffer) leaseSlot(slot int, seq uint64, consecutive bool) (*Frame, error) {
	offset := 128 + 320*slot
	count := binary.LittleEndian.Uint32(b.data[offset+24:])
	if count > maxDirtyRects {
		atomic.AddUint32(b.u32(offset), ^uint32(0))
		return nil, errors.New("too many dirty rectangles")
	}
	frame := framePool.Get().(*Frame)
	frame.Sequence = seq
	frame.TimestampNS = binary.LittleEndian.Uint64(b.data[offset+16:])
	frame.Width, frame.Height, frame.Stride = b.width, b.height, b.stride
	frame.ABIVersion = b.version
	frame.Dirty = nil
	frame.Pixels = nil
	frame.buffer = b
	frame.slot = slot
	frame.released.Store(false)
	// F7 v1 reserved2 is tagged only after a successful GPU upload.
	frame.hasTexture = binary.LittleEndian.Uint32(b.data[offset+28:]) == 0x31443344 // D3D1
	// Cap the view at the current damage so a shorter lease cannot expose
	// previous rectangles. A gap still validates every producer rectangle.
	if !consecutive {
		frame.Dirty = frame.dirtyRects[:1:1]
	} else if count != 0 {
		frame.Dirty = frame.dirtyRects[:count:count]
	}
	for i := range int(count) {
		p := b.data[offset+32+i*16:]
		r := Rect{binary.LittleEndian.Uint32(p), binary.LittleEndian.Uint32(p[4:]), binary.LittleEndian.Uint32(p[8:]), binary.LittleEndian.Uint32(p[12:])}
		if r.X > uint32(b.width) || r.Y > uint32(b.height) || r.Width > uint32(b.width)-r.X || r.Height > uint32(b.height)-r.Y {
			atomic.AddUint32(b.u32(offset), ^uint32(0))
			frame.buffer = nil
			frame.Dirty = nil
			framePool.Put(frame)
			return nil, errors.New("dirty rectangle exceeds frame")
		}
		if consecutive {
			frame.Dirty[i] = r
		}
	}
	if !consecutive {
		frame.Dirty[0] = Rect{Width: uint32(b.width), Height: uint32(b.height)}
	}
	begin := HeaderBytes + slot*b.slotBytes
	frame.Pixels = b.data[begin : begin+b.slotBytes : begin+b.slotBytes]
	b.leases.Add(1)
	return frame, nil
}

// Release ends the zero-copy lease. Do not use the Frame, Dirty or Pixels
// afterwards; a later acquisition may reuse the same Frame.
func (f *Frame) Release() {
	if f == nil || f.released.Swap(true) {
		return
	}
	buffer := f.buffer
	atomic.AddUint32(buffer.u32(128+320*f.slot), ^uint32(0))
	f.Pixels = nil
	f.Dirty = nil
	f.buffer = nil
	if buffer.leases.Add(-1) == 0 && buffer.retiring.Load() {
		// Releasing from the UI never waits for unmapping or file cleanup.
		go buffer.finishRetire()
	}
	framePool.Put(f)
}

// Retire prevents new readers and unmaps after the final lease is returned.
// Callers may remove the mapping file once the returned channel closes.
func (b *Buffer) Retire() <-chan struct{} {
	b.life.Lock()
	defer b.life.Unlock()
	if b.retired != nil {
		return b.retired
	}
	b.retired = make(chan struct{})
	if b.closed.Load() {
		close(b.retired)
		return b.retired
	}
	b.closed.Store(true)
	b.retiring.Store(true)
	if b.leases.Load() == 0 {
		go b.finishRetire()
	}
	return b.retired
}

func (b *Buffer) finishRetire() {
	b.life.Lock()
	defer b.life.Unlock()
	if !b.retiring.Swap(false) {
		return
	}
	if b.unmap != nil {
		b.retireErr = b.unmap()
	}
	close(b.retired)
}

// RetireError is available after the retirement channel closes.
func (b *Buffer) RetireError() error {
	b.life.RLock()
	defer b.life.RUnlock()
	return b.retireErr
}
func (b *Buffer) Close() error {
	b.life.Lock()
	defer b.life.Unlock()
	if !b.closed.CompareAndSwap(false, true) {
		return nil
	}
	if b.leases.Load() != 0 {
		b.closed.Store(false)
		return ErrBusy
	}
	if b.unmap != nil {
		return b.unmap()
	}
	return nil
}
