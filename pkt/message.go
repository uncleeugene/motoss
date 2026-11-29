package pkt

import (
	"bytes"
	"fmt"
	"time"
)

// FTS-0001 limits for the variable-length header fields, without the
// terminating NUL.
const (
	MaxNameLen     = 35
	MaxSubjectLen  = 71
	DateTimeLen    = 19
	messageTypeTwo = 2
)

// Message is a packed message as stored in a packet. All fields are raw.
type Message struct {
	OrigNode, DestNode uint16
	OrigNet, DestNet   uint16
	Attr, Cost         uint16

	// DateTime is the date string, usually "DD Mon YY  HH:MM:SS".
	DateTime []byte
	To, From []byte
	Subject  []byte
	// Text is the message text: for echomail starting with the AREA line,
	// with kludge lines, body, SEEN-BY and PATH lines, lines ended by CR.
	Text []byte
}

// SplitArea returns the echotag and the text after the "AREA:" line, for
// echomail. ok is false for netmail (no AREA line). The returned text
// starts right after the CR that ends the AREA line; nothing else is
// changed, so "AREA:" + tag + "\r" + rest rebuilds the original text when
// the line had no extra spaces.
func (m *Message) SplitArea() (tag string, rest []byte, ok bool) {
	if !bytes.HasPrefix(m.Text, []byte("AREA:")) {
		return "", m.Text, false
	}
	line, after, found := bytes.Cut(m.Text, []byte{'\r'})
	if !found {
		after = nil
	}
	tag = string(bytes.TrimSpace(line[len("AREA:"):]))
	if tag == "" {
		return "", m.Text, false
	}
	return tag, after, true
}

// Date parses DateTime (see ParseDate).
func (m *Message) Date() (time.Time, error) { return ParseDate(m.DateTime) }

// Validate checks the FTS-0001 limits: names up to 35 bytes, subject up to
// 71, a 19-byte date, and no NUL in any field. Use it for messages a
// program creates; received messages often break these limits and should
// be passed on as they are.
func (m *Message) Validate() error {
	fields := []struct {
		name string
		v    []byte
		max  int
	}{
		{"to", m.To, MaxNameLen}, {"from", m.From, MaxNameLen},
		{"subject", m.Subject, MaxSubjectLen}, {"date", m.DateTime, DateTimeLen},
	}
	for _, f := range fields {
		if len(f.v) > f.max {
			return fmt.Errorf("pkt: %s is %d bytes, at most %d allowed", f.name, len(f.v), f.max)
		}
		if bytes.IndexByte(f.v, 0) >= 0 {
			return fmt.Errorf("pkt: %s contains a NUL byte", f.name)
		}
	}
	if len(m.DateTime) != DateTimeLen {
		return fmt.Errorf("pkt: date is %d bytes, want %d", len(m.DateTime), DateTimeLen)
	}
	if bytes.IndexByte(m.Text, 0) >= 0 {
		return fmt.Errorf("pkt: text contains a NUL byte")
	}
	return nil
}
