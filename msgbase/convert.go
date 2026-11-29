package msgbase

import (
	"time"

	"github.com/uncleeugene/motoss/msgtext"
	"github.com/uncleeugene/motoss/pkt"
)

// Packed is the result of FromPacked.
type Packed struct {
	Message Message
	// Area is the echotag from the AREA line; "" for netmail.
	Area string
}

// FromPacked turns a message from a packet into a Message ready to store,
// following the spec: the AREA line is removed and everything else kept
// as bytes; WrittenAt is corrected by TZUTC; addresses come from the
// origin line (echomail) or INTL/FMPT/TOPT (netmail, with defaultZone when
// INTL is missing). AreaID is left for the caller.
func FromPacked(m *pkt.Message, fromLink string, defaultZone uint16, arrived time.Time) (Packed, error) {
	tag, text, isEcho := m.SplitArea()
	tx := msgtext.Parse(text)
	out := Message{
		From: m.From, To: m.To, Subject: m.Subject,
		DateRaw: m.DateTime, ArrivedAt: arrived.UTC(),
		Attr: m.Attr, Cost: m.Cost, Text: text,
		State: Received, FromLink: fromLink,
	}
	if t, err := m.Date(); err == nil {
		out.WrittenAt = t
		if off, ok := tx.TZUTC(); ok {
			out.WrittenAt = t.Add(-time.Duration(off) * time.Minute)
			out.TZOffset = &off
		}
	}
	if cs, _, ok := tx.Charset(); ok {
		out.Charset = cs
	}
	out.MsgID, _ = tx.MsgID()
	out.Reply, _ = tx.Reply()

	if isEcho {
		if a, ok := tx.OriginAddr(); ok {
			out.OrigAddr = a.String()
		}
		return Packed{Message: out, Area: tag}, nil
	}
	orig, dest, err := tx.NetmailAddrs(m.OrigNet, m.OrigNode, m.DestNet, m.DestNode, defaultZone)
	if err != nil {
		return Packed{Message: out}, err
	}
	out.OrigAddr, out.DestAddr = orig.String(), dest.String()
	return Packed{Message: out}, nil
}

// ToPacked rebuilds the packed message for a stored message: the exact
// original for received messages. area is the echotag to put back in the
// AREA line ("" for netmail); origNet/Node and destNet/Node are the
// packed-header fields.
func ToPacked(m *Message, area string, origNet, origNode, destNet, destNode uint16) *pkt.Message {
	text := m.Text
	if area != "" {
		text = append([]byte("AREA:"+area+"\r"), m.Text...)
	}
	date := m.DateRaw
	if date == nil {
		t := m.WrittenAt
		if m.TZOffset != nil {
			t = t.In(time.FixedZone("", *m.TZOffset*60))
		}
		date = pkt.FormatDate(t)
	}
	return &pkt.Message{
		OrigNode: origNode, DestNode: destNode, OrigNet: origNet, DestNet: destNet,
		Attr: m.Attr, Cost: m.Cost, DateTime: date,
		To: m.To, From: m.From, Subject: m.Subject, Text: text,
	}
}
