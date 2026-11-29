package pkt

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// Limits the reader applies so that a damaged packet cannot make it read
// without end. They are far above what FTS-0001 allows.
const (
	maxHeaderString = 255
	// DefaultMaxText is the default limit for one message's text.
	DefaultMaxText = 16 << 20
)

// ErrNoTerminator is returned by Next when the packet ends after a complete
// message but without the two zero bytes that should end it. The messages
// before it are intact; many tossers accept such packets.
var ErrNoTerminator = errors.New("pkt: packet ends without terminator")

// FormatError describes damage in a packet: what is wrong and where.
type FormatError struct {
	Offset int64
	Msg    string
	Err    error // underlying error, e.g. io.ErrUnexpectedEOF
}

func (e *FormatError) Error() string {
	return fmt.Sprintf("pkt: offset %d: %s", e.Offset, e.Msg)
}

func (e *FormatError) Unwrap() error { return e.Err }

// Reader reads the messages of a packet in order.
type Reader struct {
	Header Header
	// MaxText limits the size of one message's text (DefaultMaxText).
	MaxText int

	r    *bufio.Reader
	off  int64
	done bool
}

// NewReader reads the packet header and returns a reader for its messages.
func NewReader(r io.Reader) (*Reader, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	buf := make([]byte, HeaderSize)
	if _, err := io.ReadFull(br, buf); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, ErrShortHeader
		}
		return nil, err
	}
	h, err := ParseHeader(buf)
	if err != nil {
		return nil, err
	}
	return &Reader{Header: h, MaxText: DefaultMaxText, r: br, off: HeaderSize}, nil
}

// Next returns the next message. At the end of the packet it returns
// io.EOF, or ErrNoTerminator if the terminator is missing. Damage is
// reported as a *FormatError; the messages before it were valid.
func (r *Reader) Next() (*Message, error) {
	if r.done {
		return nil, io.EOF
	}
	start := r.off
	var t [2]byte
	n, err := io.ReadFull(r.r, t[:])
	r.off += int64(n)
	switch {
	case err == io.EOF:
		r.done = true
		return nil, ErrNoTerminator
	case err != nil:
		r.done = true
		return nil, r.fail(start, "truncated message type", err)
	}
	switch typ := binary.LittleEndian.Uint16(t[:]); typ {
	case 0:
		r.done = true
		return nil, io.EOF
	case messageTypeTwo:
	default:
		r.done = true
		return nil, r.fail(start, fmt.Sprintf("message type %d, want 2", typ), nil)
	}

	var fixed [12]byte
	n, err = io.ReadFull(r.r, fixed[:])
	r.off += int64(n)
	if err != nil {
		r.done = true
		return nil, r.fail(start, "truncated message header", err)
	}
	u := func(i int) uint16 { return binary.LittleEndian.Uint16(fixed[i:]) }
	m := &Message{
		OrigNode: u(0), DestNode: u(2), OrigNet: u(4), DestNet: u(6),
		Attr: u(8), Cost: u(10),
	}
	fields := []struct {
		dst  *[]byte
		max  int
		name string
	}{
		{&m.DateTime, maxHeaderString, "date"},
		{&m.To, maxHeaderString, "to name"},
		{&m.From, maxHeaderString, "from name"},
		{&m.Subject, maxHeaderString, "subject"},
		{&m.Text, r.MaxText, "text"},
	}
	for _, f := range fields {
		v, err := r.cstring(f.max)
		if err != nil {
			r.done = true
			return nil, r.fail(start, "message at this offset: "+f.name+": "+err.Error(), err)
		}
		*f.dst = v
	}
	return m, nil
}

// Offset is the number of bytes consumed so far.
func (r *Reader) Offset() int64 { return r.off }

var errTooLong = errors.New("no NUL within limit")

// cstring reads bytes up to a NUL, which it consumes but does not return.
func (r *Reader) cstring(max int) ([]byte, error) {
	var out []byte
	for {
		chunk, err := r.r.ReadSlice(0)
		r.off += int64(len(chunk))
		if len(out)+len(chunk) > max+1 {
			return nil, errTooLong
		}
		switch {
		case err == nil:
			out = append(out, chunk[:len(chunk)-1]...)
			if out == nil {
				out = []byte{}
			}
			return out, nil
		case errors.Is(err, bufio.ErrBufferFull):
			out = append(out, chunk...)
		case errors.Is(err, io.EOF):
			return nil, io.ErrUnexpectedEOF
		default:
			return nil, err
		}
	}
}

func (r *Reader) fail(start int64, msg string, err error) error {
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return &FormatError{Offset: start, Msg: msg, Err: err}
}
