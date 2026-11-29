// Package squishtest writes Squish bases for tests, healthy or with the
// damage real bases have.
package squishtest

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/uncleeugene/motoss/squish"
)

const (
	baseHeaderSize  = 256
	frameHeaderSize = 28
	xmsgSize        = 238
	frameID         = 0xAFAE4453
)

// Msg is a message to write into a test base.
type Msg struct {
	UID     uint32
	Attr    uint32
	From    string
	To      string // "All" if empty
	Subj    string
	MsgID   string
	Arrived time.Time
	ReplyTo uint32
	// Free makes a free frame (a deleted message).
	Free bool
	// Unlisted leaves the message out of both the chain and the index.
	Unlisted bool
	// Unchain breaks the chain before the message: it and the messages
	// after it are only in the index.
	Unchain bool
}

// Write writes a Squish base the way Squish lays it out, with damage
// where the messages ask for it, and returns its path.
func Write(t *testing.T, msgs []Msg, lastRead ...uint32) string {
	t.Helper()
	le := binary.LittleEndian
	var data bytes.Buffer
	data.Write(make([]byte, baseHeaderSize))
	var offs []uint32
	for _, m := range msgs {
		ofs := uint32(data.Len())
		offs = append(offs, ofs)
		x := make([]byte, xmsgSize)
		le.PutUint32(x, m.Attr|squish.AttrUID)
		copy(x[4:], m.From)
		to := m.To
		if to == "" {
			to = "All"
		}
		copy(x[40:], to)
		copy(x[76:], m.Subj)
		for i, v := range []uint16{2, 5083, 444, 0, 2, 5083, 85, 0} {
			le.PutUint16(x[148+2*i:], v)
		}
		dos := func(t time.Time) (uint16, uint16) {
			return uint16(t.Day() | int(t.Month())<<5 | (t.Year()-1980)<<9), uint16(t.Second()/2 | t.Minute()<<5 | t.Hour()<<11)
		}
		d, tm := dos(m.Arrived)
		le.PutUint16(x[164:], d)
		le.PutUint16(x[166:], tm)
		le.PutUint16(x[168:], d)
		le.PutUint16(x[170:], tm)
		le.PutUint32(x[174:], m.ReplyTo)
		le.PutUint32(x[214:], m.UID)
		copy(x[218:], m.Arrived.Format("02 Jan 06  15:04:05"))
		ctl := []byte("\x01MSGID: " + m.MsgID + "\x01CHRS: CP866 2\x00")
		body := []byte("Hello\r--- test\r * Origin: test (2:5083/444)\rSEEN-BY: 5083/85 444\r\x01PATH: 5083/444\r\x00")
		h := make([]byte, frameHeaderSize)
		le.PutUint32(h, frameID)
		msgLen := uint32(len(x) + len(ctl) + len(body))
		le.PutUint32(h[12:], msgLen+16) // some slack, as Squish leaves
		le.PutUint32(h[16:], msgLen)
		le.PutUint32(h[20:], uint32(len(ctl)))
		if m.Free {
			le.PutUint16(h[24:], 1)
		}
		data.Write(h)
		data.Write(x)
		data.Write(ctl)
		data.Write(body)
		data.Write(make([]byte, 16))
	}
	b := data.Bytes()
	// Chain the listed frames; an unchained one is skipped by its
	// predecessor (and nothing after it is reachable then).
	var chain []uint32
	for i, m := range msgs {
		if m.Free || m.Unlisted {
			continue
		}
		if m.Unchain {
			break
		}
		chain = append(chain, offs[i])
	}
	for i, ofs := range chain {
		if i+1 < len(chain) {
			le.PutUint32(b[ofs+4:], chain[i+1])
		}
		if i > 0 {
			le.PutUint32(b[ofs+8:], chain[i-1])
		}
	}
	var idx bytes.Buffer
	count := 0
	for i, m := range msgs {
		if m.Free || m.Unlisted {
			continue
		}
		count++
		rec := make([]byte, 12)
		le.PutUint32(rec, offs[i])
		le.PutUint32(rec[4:], m.UID)
		idx.Write(rec)
	}
	le.PutUint16(b, baseHeaderSize)
	le.PutUint32(b[4:], uint32(count))
	if len(chain) > 0 {
		le.PutUint32(b[104:], chain[0])
		le.PutUint32(b[108:], chain[len(chain)-1])
	}
	le.PutUint16(b[126:], frameHeaderSize)

	path := filepath.Join(t.TempDir(), "area")
	var lr bytes.Buffer
	for _, v := range lastRead {
		binary.Write(&lr, le, v)
	}
	for ext, content := range map[string][]byte{".sqd": b, ".sqi": idx.Bytes(), ".sql": lr.Bytes()} {
		if err := os.WriteFile(path+ext, content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return path
}
