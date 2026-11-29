// Package squish reads Squish message bases (the .sqd, .sqi and .sql files
// of an area), as written by Maximus, hpt and GoldED. It only reads: it is
// used to move mail into the motoss message base.
package squish

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/uncleeugene/motoss/ftn"
)

const (
	baseHeaderSize  = 256
	frameHeaderSize = 28
	xmsgSize        = 238
	frameID         = 0xAFAE4453

	frameNormal = 0
	frameFree   = 1
)

// Squish message attributes beyond the 16 FTS-0001 bits.
const (
	AttrScanned = 0x00010000 // exported by the tosser
	AttrUID     = 0x00020000 // the message header carries its UMSGID
	AttrSeen    = 0x00080000 // the message was read (Maximus)
)

// FTS-0001 attribute bits, as Squish keeps them in the low word.
const (
	AttrPrivate = 0x0001
	AttrCrash   = 0x0002
	AttrRead    = 0x0004 // "Rcvd": the addressee read it
	AttrSent    = 0x0008
	AttrLocal   = 0x0100
)

// Message is one message of a Squish base.
type Message struct {
	UID              uint32 // the area's UMSGID: stable, unlike the number
	Attr             uint32
	From, To, Subj   []byte
	Orig, Dest       ftn.Addr
	Written, Arrived time.Time // local time of the system that wrote them
	// FTSCDate is the date string from the packet, if the tosser kept it.
	FTSCDate []byte
	ReplyTo  uint32   // UID of the message this replies to, 0 if none
	Replies  []uint32 // UIDs of replies, as far as known
	// Kludges are the control lines, without the leading ^A.
	Kludges [][]byte
	// Body is the message text, CR-separated.
	Body []byte
	// Recovered is set for a message found in neither the frame chain nor
	// the index: Squish no longer lists it, so its state is uncertain (it
	// may be a draft that was never meant to be sent).
	Recovered bool
}

// Base is an open Squish area.
type Base struct {
	data  []byte
	uids  map[uint32]uint32 // frame offset -> UID, from the index
	count uint32
	first uint32
	// LastRead holds the last-read UID of each user, in user order
	// (0 is the first user, normally the sysop).
	LastRead []uint32
}

// Open reads a Squish area. path is the base name, without extension, as
// it appears in fidoconfig. The .sqd must exist; .sqi and .sql are used
// if present.
func Open(path string) (*Base, error) {
	if ext := filepath.Ext(path); strings.EqualFold(ext, ".sqd") {
		path = strings.TrimSuffix(path, ext)
	}
	data, err := readExt(path, ".sqd")
	if err != nil {
		return nil, err
	}
	if len(data) < baseHeaderSize {
		return nil, fmt.Errorf("squish %s: too short for a base header", path)
	}
	if l := binary.LittleEndian.Uint16(data[0:]); l != baseHeaderSize {
		return nil, fmt.Errorf("squish %s: base header size %d, want %d", path, l, baseHeaderSize)
	}
	b := &Base{
		data:  data,
		count: binary.LittleEndian.Uint32(data[4:]),
		first: binary.LittleEndian.Uint32(data[104:]),
		uids:  map[uint32]uint32{},
	}
	if hs := binary.LittleEndian.Uint16(data[126:]); hs != 0 && hs != frameHeaderSize {
		return nil, fmt.Errorf("squish %s: frame header size %d, want %d", path, hs, frameHeaderSize)
	}
	if idx, err := readExt(path, ".sqi"); err == nil {
		for i := 0; i+12 <= len(idx); i += 12 {
			ofs := binary.LittleEndian.Uint32(idx[i:])
			uid := binary.LittleEndian.Uint32(idx[i+4:])
			if ofs != 0 && uid != 0 {
				b.uids[ofs] = uid
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if lr, err := readExt(path, ".sql"); err == nil {
		for i := 0; i+4 <= len(lr); i += 4 {
			b.LastRead = append(b.LastRead, binary.LittleEndian.Uint32(lr[i:]))
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return b, nil
}

// readExt reads path+ext, trying the upper-case extension too (bases
// copied from DOS systems).
func readExt(path, ext string) ([]byte, error) {
	data, err := os.ReadFile(path + ext)
	if errors.Is(err, os.ErrNotExist) {
		if d, err2 := os.ReadFile(path + strings.ToUpper(ext)); err2 == nil {
			return d, nil
		}
	}
	return data, err
}

// Count is the number of messages the base header records.
func (b *Base) Count() int { return int(b.count) }

// Report says how the messages were found. Squish keeps a message in
// two structures, the frame chain and the index, and real bases often
// have one of them damaged (a crash or an editor bug part-way through
// a write), so Messages reads every frame in the file and uses both.
type Report struct {
	// Live counts the messages the chain or the index knows.
	Live int
	// Recovered counts frames neither knows that hold a message found
	// nowhere else: they are returned too.
	Recovered int
	// Stale counts frames neither knows that are old copies of a live
	// message (left behind when it was rewritten): they are skipped.
	Stale int
	// Problems describes the damage found, for the user.
	Problems []string
}

// Messages returns the messages of the base, oldest first, with a report
// of what was found. An error means the file could not be read at all.
func (b *Base) Messages() ([]Message, Report, error) {
	var rep Report
	le := binary.LittleEndian

	// The frames the chain links, as far as it goes.
	chained := map[uint32]bool{}
	for ofs := b.first; ofs != 0; {
		if chained[ofs] || !b.frameAt(ofs) {
			rep.Problems = append(rep.Problems, fmt.Sprintf("the frame chain is broken at offset %d", ofs))
			break
		}
		chained[ofs] = true
		ofs = le.Uint32(b.data[ofs+4:])
	}

	// Every frame in the file, in file order.
	type frame struct {
		ofs  uint32
		msg  Message
		live bool
	}
	var frames []frame
	for ofs := uint32(baseHeaderSize); uint64(ofs)+frameHeaderSize <= uint64(len(b.data)); {
		if !b.frameAt(ofs) {
			rep.Problems = append(rep.Problems, fmt.Sprintf("no frame at offset %d; the %d bytes after it were not read", ofs, len(b.data)-int(ofs)))
			break
		}
		h := b.data[ofs:]
		frameLen := le.Uint32(h[12:])
		msgLen := le.Uint32(h[16:])
		ctlLen := le.Uint32(h[20:])
		typ := le.Uint16(h[24:])
		start := uint64(ofs) + frameHeaderSize
		if start+uint64(frameLen) > uint64(len(b.data)) {
			rep.Problems = append(rep.Problems, fmt.Sprintf("the frame at offset %d runs past the end of the file", ofs))
			break
		}
		if typ == frameNormal {
			if msgLen > frameLen || uint64(msgLen) < xmsgSize+uint64(ctlLen) {
				rep.Problems = append(rep.Problems, fmt.Sprintf("the message at offset %d has bad lengths; skipped", ofs))
			} else {
				m := parse(b.data[start:start+uint64(msgLen)], ctlLen)
				uid, indexed := b.uids[ofs]
				switch {
				case indexed:
					m.UID = uid
				case m.Attr&AttrUID == 0:
					m.UID = 0 // not known
				}
				frames = append(frames, frame{ofs, m, indexed || chained[ofs]})
			}
		}
		ofs = uint32(start) + frameLen
	}

	// Frames outside both structures are stale copies of live messages,
	// or messages lost from both.
	key := func(m *Message) string {
		for _, k := range m.Kludges {
			if bytes.HasPrefix(k, []byte("MSGID:")) {
				return string(bytes.TrimSpace(k[6:]))
			}
		}
		return string(bytes.Join([][]byte{m.From, m.To, m.Subj, m.FTSCDate}, []byte{0}))
	}
	have := map[string]bool{}
	for i := range frames {
		if frames[i].live {
			have[key(&frames[i].msg)] = true
		}
	}
	var out []Message
	for i := range frames {
		f := &frames[i]
		switch {
		case f.live:
			rep.Live++
		case have[key(&f.msg)]:
			rep.Stale++
			continue
		default:
			rep.Recovered++
			f.msg.Recovered = true
			have[key(&f.msg)] = true
		}
		out = append(out, f.msg)
	}
	if len(chained) < rep.Live {
		rep.Problems = append(rep.Problems, fmt.Sprintf("%s missing from the frame chain and found through the index", messages(rep.Live-len(chained), "was", "were")))
	}
	if rep.Recovered > 0 {
		rep.Problems = append(rep.Problems, fmt.Sprintf("%s in neither the chain nor the index; recovered", messages(rep.Recovered, "was", "were")))
	}
	if rep.Stale > 0 {
		rep.Problems = append(rep.Problems, fmt.Sprintf("%d old %s of rewritten messages left in the file; skipped", rep.Stale, map[bool]string{true: "copy was", false: "copies were"}[rep.Stale == 1]))
	}
	if int(b.count) != len(out) {
		rep.Problems = append(rep.Problems, fmt.Sprintf("the base header says %d messages, %d were found", b.count, len(out)))
	}

	// Oldest first: by arrival, file order breaking ties. Squish adds
	// messages at the end, but reuses freed space.
	sort.SliceStable(out, func(i, j int) bool { return arrival(&out[i]).Before(arrival(&out[j])) })
	return out, rep, nil
}

// messages says "1 message was" or "3 messages were".
func messages(n int, one, many string) string {
	if n == 1 {
		return "1 message " + one
	}
	return fmt.Sprintf("%d messages %s", n, many)
}

func arrival(m *Message) time.Time {
	if !m.Arrived.IsZero() {
		return m.Arrived
	}
	return m.Written
}

// frameAt reports whether a frame header starts at ofs.
func (b *Base) frameAt(ofs uint32) bool {
	return ofs >= baseHeaderSize && uint64(ofs)+frameHeaderSize <= uint64(len(b.data)) &&
		binary.LittleEndian.Uint32(b.data[ofs:]) == frameID
}

func parse(p []byte, ctlLen uint32) Message {
	le := binary.LittleEndian
	addr := func(q []byte) ftn.Addr {
		return ftn.Addr{Zone: le.Uint16(q), Net: le.Uint16(q[2:]), Node: le.Uint16(q[4:]), Point: le.Uint16(q[6:])}
	}
	m := Message{
		Attr:    le.Uint32(p),
		From:    cstr(p[4:40]),
		To:      cstr(p[40:76]),
		Subj:    cstr(p[76:148]),
		Orig:    addr(p[148:]),
		Dest:    addr(p[156:]),
		Written: stamp(le.Uint16(p[164:]), le.Uint16(p[166:])),
		Arrived: stamp(le.Uint16(p[168:]), le.Uint16(p[170:])),
		ReplyTo: le.Uint32(p[174:]),
		UID:     le.Uint32(p[214:]),
	}
	for i := 0; i < 9; i++ {
		if r := le.Uint32(p[178+4*i:]); r != 0 {
			m.Replies = append(m.Replies, r)
		}
	}
	m.FTSCDate = cstr(p[218:238])
	ctl := cstr(p[xmsgSize : xmsgSize+ctlLen])
	for _, k := range bytes.Split(ctl, []byte{1}) {
		if len(k) > 0 {
			m.Kludges = append(m.Kludges, k)
		}
	}
	body := p[xmsgSize+ctlLen:]
	if i := bytes.IndexByte(body, 0); i >= 0 {
		body = body[:i]
	}
	m.Body = body
	return m
}

// cstr copies a NUL-terminated field.
func cstr(f []byte) []byte {
	if i := bytes.IndexByte(f, 0); i >= 0 {
		f = f[:i]
	}
	return append([]byte(nil), f...)
}

// stamp decodes a DOS date and time; zero if unset or invalid.
func stamp(date, tm uint16) time.Time {
	if date == 0 {
		return time.Time{}
	}
	day, mon, year := int(date&0x1f), int(date>>5&0xf), 1980+int(date>>9)
	sec, min, hour := int(tm&0x1f)*2, int(tm>>5&0x3f), int(tm>>11)
	if day < 1 || day > 31 || mon < 1 || mon > 12 || hour > 23 || min > 59 || sec > 59 {
		return time.Time{}
	}
	return time.Date(year, time.Month(mon), day, hour, min, sec, 0, time.Local)
}

// Text returns the message as packet text: the kludges as ^A lines, then
// the body (Squish keeps them apart). The echomail AREA line is not part
// of it: Squish does not store it.
func (m *Message) Text() []byte {
	var buf bytes.Buffer
	for _, k := range m.Kludges {
		buf.WriteByte(1)
		buf.Write(k)
		buf.WriteByte('\r')
	}
	buf.Write(m.Body)
	return buf.Bytes()
}
