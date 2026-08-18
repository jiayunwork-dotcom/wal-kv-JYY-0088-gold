package engine

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// ErrBadRecord is returned when a WAL payload cannot be interpreted as a
// mutation. It surfaces from Open while replaying a log whose bytes passed the
// WAL's own checksum but do not describe a key/value operation, for example a
// log written by a different program.
var ErrBadRecord = errors.New("engine: malformed wal record")

// opKind identifies the mutation stored in a WAL payload.
type opKind byte

const (
	// opPut records "key now holds value".
	opPut opKind = 1
	// opDelete records "key is gone".
	opDelete opKind = 2
)

// Mutation payload layout inside a single WAL record:
//
//	[op 1 byte][key length uint32 big endian][key ... keyLen bytes][value ... rest]
//
// A delete carries no value bytes, so the payload ends right after the key. The
// key length is explicit rather than delimiter-based so that keys may contain
// any byte, including the separators a text format would need to escape.
const (
	opSize     = 1
	keyLenSize = 4
	mutHeader  = opSize + keyLenSize
)

// String renders an opKind for diagnostics.
func (o opKind) String() string {
	switch o {
	case opPut:
		return "put"
	case opDelete:
		return "delete"
	default:
		return fmt.Sprintf("op(%d)", byte(o))
	}
}

// valid reports whether o is a known operation.
func (o opKind) valid() bool {
	return o == opPut || o == opDelete
}

// mutation is one durable change to the store.
type mutation struct {
	op    opKind
	key   []byte
	value []byte
}

// encodeMutation frames m into the payload handed to the WAL.
func encodeMutation(m mutation) []byte {
	value := m.value
	if m.op == opDelete {
		value = nil
	}

	buf := make([]byte, mutHeader+len(m.key)+len(value))
	buf[0] = byte(m.op)
	binary.BigEndian.PutUint32(buf[opSize:mutHeader], uint32(len(m.key)))
	copy(buf[mutHeader:], m.key)
	copy(buf[mutHeader+len(m.key):], value)
	return buf
}

// decodeMutation parses a WAL payload back into a mutation.
//
// Every field is bounds-checked against the payload length before it is used, so
// a truncated or scrambled payload produces ErrBadRecord instead of an
// out-of-range slice. The returned key and value are copies, independent of the
// payload buffer.
func decodeMutation(payload []byte) (mutation, error) {
	if len(payload) < mutHeader {
		return mutation{}, fmt.Errorf("%w: payload is %d bytes, need at least %d",
			ErrBadRecord, len(payload), mutHeader)
	}

	op := opKind(payload[0])
	if !op.valid() {
		return mutation{}, fmt.Errorf("%w: unknown op %d", ErrBadRecord, payload[0])
	}

	keyLen := int(binary.BigEndian.Uint32(payload[opSize:mutHeader]))
	rest := payload[mutHeader:]
	if keyLen > len(rest) {
		return mutation{}, fmt.Errorf("%w: key length %d exceeds %d remaining bytes",
			ErrBadRecord, keyLen, len(rest))
	}
	if keyLen == 0 {
		return mutation{}, fmt.Errorf("%w: empty key", ErrBadRecord)
	}

	key := make([]byte, keyLen)
	copy(key, rest[:keyLen])

	m := mutation{op: op, key: key}
	if op == opPut {
		valueBytes := rest[keyLen:]
		m.value = make([]byte, len(valueBytes))
		copy(m.value, valueBytes)
	} else if len(rest) != keyLen {
		return mutation{}, fmt.Errorf("%w: delete carries %d trailing bytes",
			ErrBadRecord, len(rest)-keyLen)
	}
	return m, nil
}
