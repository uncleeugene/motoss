// Package squishimport moves the mail of Squish areas (hpt's usual
// message base) into a motoss message base, keeping what the sysop has
// read and what is still waiting to be sent.
package squishimport

import (
	"bytes"
	"fmt"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"

	"github.com/uncleeugene/motoss/msgbase"
	"github.com/uncleeugene/motoss/pkt"
	"github.com/uncleeugene/motoss/squish"
)

// Options for Import.
type Options struct {
	// Reader is whose read state the Squish last-read pointer becomes
	// (the name the editors use; motoss defaults to the sysop). "" leaves
	// everything unread.
	Reader string
	// DefaultZone completes netmail addresses that lack a zone.
	DefaultZone uint16
	// NoSend imports every local message as already sent, instead of
	// leaving those hpt had not sent yet for the next scan.
	NoSend bool
	// Force imports into an area that already has messages. Without it
	// such an area is skipped, so an import can be run again safely.
	Force bool
}

// Result says what was imported into an area.
type Result struct {
	Tag      string
	Imported int
	// Pending counts local messages hpt had not sent: the next scan
	// sends them.
	Pending int
	Read    int // messages marked read for the reader
	Dupes   int // records added to the duplicate history
	// Skipped says why the area was not imported; "" if it was.
	Skipped string
	// Problems describes damage found in the Squish base.
	Problems []string
	// Recovered describes the messages found outside the base's lists
	// (from, to, subject, date): imported, but never sent.
	Recovered []string
}

// Import copies the Squish base at path (without extension) into area,
// in one transaction: on error nothing is stored.
func Import(b msgbase.Base, area msgbase.Area, path string, opt Options) (*Result, error) {
	res := &Result{Tag: area.Tag}
	if n, err := b.Count(area.ID); err != nil {
		return nil, err
	} else if n > 0 && !opt.Force {
		res.Skipped = fmt.Sprintf("it already has %d messages", n)
		return res, nil
	}
	sq, err := squish.Open(path)
	if err != nil {
		return nil, err
	}
	msgs, rep, err := sq.Messages()
	if err != nil {
		return nil, err
	}
	res.Problems = rep.Problems

	// UIDs are only trusted where they are unique: damaged bases repeat
	// them.
	uidCount := map[uint32]int{}
	for i := range msgs {
		uidCount[msgs[i].UID]++
	}
	unique := func(uid uint32) bool { return uid != 0 && uidCount[uid] == 1 }

	var lastRead uint32
	if len(sq.LastRead) > 0 && opt.Reader != "" {
		lastRead = sq.LastRead[0]
	}
	// Messages up to the last one read are read; those with an unknown
	// UID go by their position.
	readUpTo := -1
	for i := range msgs {
		if msgs[i].UID != 0 && msgs[i].UID <= lastRead {
			readUpTo = i
		}
	}

	err = b.Update(func(b msgbase.Base) error {
		ds, _ := b.(msgbase.DupeStore)
		ids := map[uint32]int64{}
		var lastReadID int64
		for i := range msgs {
			sm := &msgs[i]
			m := convert(sm, area, opt)
			if unique(sm.ReplyTo) {
				m.ReplyToID = ids[sm.ReplyTo] // kludge threading may override it
			}
			if err := b.Add(&m); err != nil {
				return err
			}
			res.Imported++
			if m.State == msgbase.LocalNew {
				res.Pending++
			}
			if unique(sm.UID) {
				ids[sm.UID] = m.ID
			}
			if sm.Recovered {
				res.Recovered = append(res.Recovered, describe(sm))
			}
			if ds != nil && area.Kind == msgbase.Echo && m.State == msgbase.Received {
				id := msgbase.DupeID(m.Text, m.From, m.To, m.DateRaw, m.Subject)
				if dupe, err := ds.SeenDupe(area.Tag, id, m.ArrivedAt); err != nil {
					return err
				} else if !dupe {
					res.Dupes++
				}
			}
			if i <= readUpTo {
				if err := b.SetFlags(opt.Reader, m.ID, msgbase.FlagRead, 0); err != nil {
					return err
				}
				res.Read++
				if i == readUpTo {
					lastReadID = m.ID
				}
			}
		}
		if lastReadID != 0 {
			return b.SetLastRead(opt.Reader, area.ID, lastReadID)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// convert makes a motoss message of a Squish one by rebuilding it as a
// packed message and reading that as the tosser does, so kludges, dates
// and addresses come out the same as for tossed mail. Squish's own
// header fills in what the text lacks.
func convert(sm *squish.Message, area msgbase.Area, opt Options) msgbase.Message {
	text := sm.Text()
	if area.Kind == msgbase.Echo || area.Kind == msgbase.Local {
		// Squish drops the AREA line; FromPacked tells echomail by it.
		text = append([]byte("AREA:"+area.Tag+"\r"), text...)
	}
	date := sm.FTSCDate
	if len(date) == 0 && !sm.Written.IsZero() {
		date = pkt.FormatDate(sm.Written)
	}
	pm := &pkt.Message{
		OrigNet: sm.Orig.Net, OrigNode: sm.Orig.Node, DestNet: sm.Dest.Net, DestNode: sm.Dest.Node,
		Attr: uint16(sm.Attr), DateTime: date,
		From: sm.From, To: sm.To, Subject: sm.Subj, Text: text,
	}
	arrived := sm.Arrived
	if arrived.IsZero() {
		arrived = sm.Written
	}
	// FromPacked fails only on netmail addresses it cannot work out
	// (no INTL and no default zone); Squish's header has them in full.
	p, err := msgbase.FromPacked(pm, "", opt.DefaultZone, arrived)
	m := p.Message
	if (err != nil || m.OrigAddr == "") && sm.Orig.Zone != 0 {
		m.OrigAddr = sm.Orig.String()
	}
	if area.Kind != msgbase.Echo && area.Kind != msgbase.Local && (err != nil || m.DestAddr == "") && sm.Dest.Zone != 0 {
		m.DestAddr = sm.Dest.String()
	}
	if m.WrittenAt.IsZero() && !sm.Written.IsZero() {
		m.WrittenAt = sm.Written.UTC()
	}
	m.AreaID = area.ID

	local := sm.Attr&squish.AttrLocal != 0
	switch {
	case !local:
		m.State = msgbase.Received
	case sm.Attr&squish.AttrSent == 0 && !sm.Recovered && !opt.NoSend &&
		(area.Kind == msgbase.Echo || area.Kind == msgbase.Netmail):
		// Written here and not sent yet: the next scan sends it.
		m.State = msgbase.LocalNew
		m.DateRaw = nil
	default:
		m.State = msgbase.Exported
		m.ExportedAt = m.ArrivedAt
	}
	return m
}

// describe names a message for the user: from, to, subject and date.
func describe(m *squish.Message) string {
	return fmt.Sprintf("%s -> %s, %q, %s", readable(m.From), readable(m.To), readable(m.Subj), m.Written.Format(time.DateTime))
}

// readable decodes a header field for display: UTF-8 as is, anything
// else as CP866, the usual character set of Squish bases.
func readable(b []byte) string {
	b = bytes.TrimSpace(b)
	if utf8.Valid(b) {
		return string(b)
	}
	s, err := charmap.CodePage866.NewDecoder().Bytes(b)
	if err != nil {
		return string(b)
	}
	return string(s)
}
