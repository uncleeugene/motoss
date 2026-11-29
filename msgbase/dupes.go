package msgbase

import (
	"hash/crc32"
	"time"

	"github.com/uncleeugene/motoss/msgtext"
)

// DupeStore is implemented by bases that can keep the tosser's duplicate
// history in the same transaction as the messages, so that a message and
// its record are stored together or not at all. Use it through a type
// assertion on the Base passed to Update.
type DupeStore interface {
	// SeenDupe records id as seen in area at time at. It reports true if it
	// was already recorded (the message is a duplicate).
	SeenDupe(area, id string, at time.Time) (dupe bool, err error)
	// ExpireDupes forgets the area's records older than before, and
	// returns how many it removed.
	ExpireDupes(area string, before time.Time) (int, error)
}

// DupeID returns the identity used for duplicate checking, as hpt does by
// default: the MSGID value, or, for messages without one, a pseudo-ID from
// a CRC32 of the message content (the lines between the leading kludges
// and the trailing SEEN-BY/PATH block) with the from and to names, the
// date and the subject.
func DupeID(text []byte, from, to, date, subject []byte) string {
	tx := msgtext.Parse(text)
	if id, ok := tx.MsgID(); ok && id != "" {
		return id
	}
	start, end := 0, len(tx.Lines)
	for start < end && tx.Lines[start].Kind == msgtext.Kludge {
		start++
	}
	for end > start && (tx.Lines[end-1].Kind == msgtext.SeenBy || tx.Lines[end-1].Kind == msgtext.Kludge) {
		end--
	}
	h := crc32.NewIEEE()
	for i := start; i < end; i++ {
		h.Write(tx.Lines[i].Raw)
		h.Write([]byte{'\r'})
	}
	for _, f := range [][]byte{from, date, to, subject} {
		h.Write(f)
	}
	return "crc " + hex8(h.Sum32())
}

func hex8(v uint32) string {
	const digits = "0123456789abcdef"
	b := make([]byte, 8)
	for i := 7; i >= 0; i-- {
		b[i] = digits[v&0xf]
		v >>= 4
	}
	return string(b)
}
