package pkt

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
)

// Writer writes a packet: the header, then messages, then the terminator on
// Close.
type Writer struct {
	w      *bufio.Writer
	closed bool
}

// NewWriter writes the header and returns a writer for the messages.
func NewWriter(w io.Writer, h *Header) (*Writer, error) {
	b, err := h.MarshalBinary()
	if err != nil {
		return nil, err
	}
	bw := bufio.NewWriterSize(w, 64<<10)
	if _, err := bw.Write(b); err != nil {
		return nil, err
	}
	return &Writer{w: bw}, nil
}

// NewAppender returns a writer that adds messages to an existing packet
// whose terminator has been removed: it writes no header.
func NewAppender(w io.Writer) *Writer {
	return &Writer{w: bufio.NewWriterSize(w, 64<<10)}
}

// Write appends a message. Its fields are written as they are; only NUL
// bytes, which would break the packet, are refused. Call Message.Validate
// first for messages created locally.
func (w *Writer) Write(m *Message) error {
	if w.closed {
		return errors.New("pkt: write to closed packet")
	}
	for _, f := range [][]byte{m.DateTime, m.To, m.From, m.Subject, m.Text} {
		if bytes.IndexByte(f, 0) >= 0 {
			return errors.New("pkt: message field contains a NUL byte")
		}
	}
	var fixed [14]byte
	p := func(i int, v uint16) { binary.LittleEndian.PutUint16(fixed[i:], v) }
	p(0, messageTypeTwo)
	p(2, m.OrigNode)
	p(4, m.DestNode)
	p(6, m.OrigNet)
	p(8, m.DestNet)
	p(10, m.Attr)
	p(12, m.Cost)
	w.w.Write(fixed[:])
	for _, f := range [][]byte{m.DateTime, m.To, m.From, m.Subject, m.Text} {
		w.w.Write(f)
		w.w.WriteByte(0)
	}
	return nil // bufio reports write errors on Flush, in Close
}

// Close writes the packet terminator and flushes. It does not close the
// underlying writer.
func (w *Writer) Close() error {
	if w.closed {
		return nil
	}
	w.closed = true
	w.w.Write([]byte{0, 0})
	return w.w.Flush()
}
