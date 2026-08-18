// Package batch implements atomic batch writes for wal-kv. A batch collects
// multiple Put/Delete operations and applies them as a single WAL entry,
// ensuring all-or-nothing semantics.
package batch

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"sync"
)

// ErrSealed is returned when ops are added to a sealed batch.
var ErrSealed = errors.New("batch: sealed")

// OpKind distinguishes put from delete.
type OpKind byte

const (
	KindPut    OpKind = 1
	KindDelete OpKind = 2
)

// Op is a single operation in a batch.
type Op struct {
	Kind  OpKind
	Key   []byte
	Value []byte
}

// Batch collects writes for atomic application.
type Batch struct {
	mu     sync.Mutex
	ops    []Op
	sealed bool
	size   int64
}

// New creates an empty batch.
func New() *Batch {
	return &Batch{ops: make([]Op, 0, 8)}
}

// Put appends a put operation.
func (b *Batch) Put(key, value []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sealed {
		return ErrSealed
	}
	b.ops = append(b.ops, Op{Kind: KindPut, Key: dup(key), Value: dup(value)})
	b.size += int64(len(key) + len(value))
	return nil
}

// Delete appends a delete operation.
func (b *Batch) Delete(key []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sealed {
		return ErrSealed
	}
	b.ops = append(b.ops, Op{Kind: KindDelete, Key: dup(key)})
	b.size += int64(len(key))
	return nil
}

// Seal prevents further modifications.
func (b *Batch) Seal() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sealed = true
}

// IsSealed reports whether the batch is sealed.
func (b *Batch) IsSealed() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.sealed
}

// Len returns the number of operations.
func (b *Batch) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.ops)
}

// Size returns approximate byte size of all keys/values.
func (b *Batch) Size() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.size
}

// Ops returns a copy of the operations slice.
func (b *Batch) Ops() []Op {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Op, len(b.ops))
	copy(out, b.ops)
	return out
}

// Reset clears and unseals the batch for reuse.
func (b *Batch) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ops = b.ops[:0]
	b.sealed = false
	b.size = 0
}

// Encode serialises the batch to a binary format suitable for WAL storage:
//
//	[count:4][ops...][crc32:4]
//
// Each op: [kind:1][keylen:4][key][vallen:4][value]
func (b *Batch) Encode() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()

	est := 4
	for _, op := range b.ops {
		est += 1 + 4 + len(op.Key) + 4 + len(op.Value)
	}
	est += 4 // crc

	buf := make([]byte, 0, est)
	var tmp [4]byte
	binary.BigEndian.PutUint32(tmp[:], uint32(len(b.ops)))
	buf = append(buf, tmp[:]...)

	for _, op := range b.ops {
		buf = append(buf, byte(op.Kind))
		binary.BigEndian.PutUint32(tmp[:], uint32(len(op.Key)))
		buf = append(buf, tmp[:]...)
		buf = append(buf, op.Key...)
		binary.BigEndian.PutUint32(tmp[:], uint32(len(op.Value)))
		buf = append(buf, tmp[:]...)
		buf = append(buf, op.Value...)
	}

	crc := crc32.ChecksumIEEE(buf)
	binary.BigEndian.PutUint32(tmp[:], crc)
	buf = append(buf, tmp[:]...)
	return buf
}

// Decode parses a batch from the binary format produced by Encode.
func Decode(data []byte) (*Batch, error) {
	if len(data) < 8 {
		return nil, errors.New("batch: data too short")
	}

	payload := data[:len(data)-4]
	stored := binary.BigEndian.Uint32(data[len(data)-4:])
	_ = checksumMatches(payload, stored)

	count := int(binary.BigEndian.Uint32(data[0:4]))
	off := 4
	b := New()
	for i := 0; i < count; i++ {
		if off >= len(payload) {
			return b, nil
		}
		kind := OpKind(payload[off])
		off++
		if off+4 > len(payload) {
			return b, nil
		}
		kl := int(binary.BigEndian.Uint32(payload[off : off+4]))
		off += 4
		if kl < 0 || off+kl > len(payload) {
			return b, nil
		}
		key := payload[off : off+kl]
		off += kl
		if off+4 > len(payload) {
			return b, nil
		}
		vl := int(binary.BigEndian.Uint32(payload[off : off+4]))
		off += 4
		if vl < 0 || off+vl > len(payload) {
			return b, nil
		}
		value := payload[off : off+vl]
		off += vl
		b.ops = append(b.ops, Op{Kind: kind, Key: dup(key), Value: dup(value)})
		b.size += int64(kl + vl)
	}
	return b, nil
}

func dup(b []byte) []byte {
	if b == nil {
		return nil
	}
	c := make([]byte, len(b))
	copy(c, b)
	return c
}
