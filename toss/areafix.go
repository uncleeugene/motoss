package toss

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/text/encoding/charmap"

	"github.com/uncleeugene/motoss/areafix"
	"github.com/uncleeugene/motoss/ftn"
	"github.com/uncleeugene/motoss/msgbase"
	"github.com/uncleeugene/motoss/msgtext"
)

// Change is a change the tosser made to the configuration.
type Change struct {
	Tag         string
	Link        ftn.Addr
	Subscribe   bool
	Unsubscribe bool
	// File tells that Tag is a file area (filefix).
	File bool
	// NewArea is set for an area created from incoming echomail.
	NewArea *Area
	// NewFileArea is set for a file area created from an incoming TIC.
	NewFileArea *FileArea
}

// robot is the areafix or the filefix robot.
type robot struct {
	name string // in reply subjects: "Areafix", "Filefix"
	cfg  *AreafixConfig
	file bool // works on file areas
}

// robotFor returns the robot a netmail addressed to name is for, or nil.
func (t *Tosser) robotFor(name []byte) *robot {
	n := strings.TrimSpace(string(name))
	for _, r := range []*robot{{"Areafix", &t.cfg.Areafix, false}, {"Filefix", &t.cfg.Filefix, true}} {
		for _, rn := range r.cfg.Names {
			if strings.EqualFold(n, rn) {
				return r
			}
		}
	}
	return nil
}

func (r *robot) password(l *Link) string {
	pwd := l.AreafixPassword
	if r.file {
		pwd = l.FilefixPassword
	}
	if pwd == "" {
		pwd = l.Password
	}
	return pwd
}

// areafix handles a request to the areafix or filefix robot straight from
// the packet (hpt: areafixfrompkt), checks it as hpt does, applies the
// subscription changes and queues the replies as local netmail for the
// export step.
func (t *Tosser) areafix(b msgbase.Base, msg *msgbase.Message, link *Link, rb *robot, out *outbox, st *Stats) error {
	if rb.file {
		st.Filefix++
	} else {
		st.Areafix++
	}
	if rb.cfg.KeepRequests {
		req := *msg
		req.AreaID = t.areaIDs[strings.ToUpper(t.cfg.NetmailArea)]
		if err := b.Add(&req); err != nil {
			return err
		}
	}
	from, err := ftn.ParseAddr(msg.OrigAddr)
	if err != nil {
		return t.toBad(b, msg, "", strings.ToLower(rb.name)+" request without a sender address", st)
	}
	var violation string
	switch {
	case link == nil:
		violation = "your system is unknown"
	case !link.Addr.Is4D(from):
		violation = "different pkt and msg addresses"
	default:
		if pwd := rb.password(link); pwd != "" && !strings.EqualFold(strings.TrimSpace(string(msg.Subject)), pwd) {
			violation = "password error"
		}
	}
	if violation != "" {
		t.Log.Printf("%s: security violation from %s: %s", strings.ToLower(rb.name), from, violation)
		return t.robotReply(b, msg, from, link, rb, areafix.SecurityViolation(rb.name, violation))
	}

	req := areafix.Request{Robot: rb.name, Groups: link.Groups, System: t.cfg.ourAKA(link).String(), Link: link.Addr.String()}
	for _, l := range msgtext.Parse(msg.Text).Body() {
		req.Lines = append(req.Lines, strings.TrimPrefix(string(l.Raw), "\n"))
	}
	if rb.file {
		for _, a := range t.cfg.FileAreas {
			req.Areas = append(req.Areas, areafix.Area{Tag: a.Tag, Description: a.Description, Group: a.Group, Linked: a.subscribed(link.Addr)})
		}
	} else {
		for _, a := range t.cfg.Areas {
			if a.Kind == msgbase.Echo {
				req.Areas = append(req.Areas, areafix.Area{Tag: a.Tag, Description: a.Description, Group: a.Group, Linked: a.subscribed(link.Addr)})
			}
		}
	}
	if rb.cfg.HelpFile != "" {
		if help, err := os.ReadFile(rb.cfg.HelpFile); err == nil {
			req.Help = string(help)
		} else {
			t.Log.Printf("%s: help file: %v", strings.ToLower(rb.name), err)
		}
	}
	var workErr error
	if rb.file {
		req.Resend = func(file, tag string) string {
			status, err := t.resendFile(file, tag, link, st)
			if err != nil && workErr == nil {
				workErr = err
			}
			return status
		}
	} else {
		req.Rescan = func(tag string, count, days int) (int, bool) {
			n, ok, err := t.rescan(b, tag, count, days, link, out, st)
			if err != nil && workErr == nil {
				workErr = err
			}
			return n, ok
		}
	}
	res := areafix.Process(req)
	if workErr != nil {
		return workErr
	}

	var changes []Change
	for _, c := range res.Changes {
		var links *[]ftn.Addr
		var tag string
		if rb.file {
			a := t.cfg.fileArea(c.Tag)
			links, tag = &a.Links, a.Tag
		} else {
			a := t.cfg.area(c.Tag)
			links, tag = &a.Links, a.Tag
		}
		if c.Subscribe {
			*links = append(*links, link.Addr)
		} else {
			kept := (*links)[:0]
			for _, l := range *links {
				if !l.Is4D(link.Addr) {
					kept = append(kept, l)
				}
			}
			*links = kept
		}
		changes = append(changes, Change{Tag: tag, Link: link.Addr, Subscribe: c.Subscribe, Unsubscribe: !c.Subscribe, File: rb.file})
		t.Log.Printf("%s: %s %s %s", strings.ToLower(rb.name), link.Addr, map[bool]string{true: "subscribed to", false: "unsubscribed from"}[c.Subscribe], strings.ToUpper(tag))
	}
	if len(changes) > 0 && t.OnChange != nil {
		if err := t.OnChange(changes); err != nil {
			return err
		}
	}
	for _, r := range res.Replies {
		if err := t.robotReply(b, msg, from, link, rb, r); err != nil {
			return err
		}
	}
	return nil
}

// rescan sends messages of an area stored here to a link again (hpt
// %RESCAN): each with a RESCANNED kludge (FSC-0057) after the AREA line,
// this system and the link added to SEEN-BY and this system to PATH,
// whatever SEEN-BY says. Passthrough areas keep nothing to rescan.
func (t *Tosser) rescan(b msgbase.Base, tag string, count, days int, link *Link, out *outbox, st *Stats) (int, bool, error) {
	area := t.cfg.area(tag)
	id, ok := t.areaIDs[strings.ToUpper(tag)]
	if area == nil || area.Passthrough || !ok {
		return 0, false, nil
	}
	var since time.Time
	if days > 0 {
		since = t.Now().AddDate(0, 0, -days)
	}
	msgs, err := b.ForRescan(id, count, since)
	if err != nil {
		return 0, false, err
	}
	our := area.AKA
	if our.Zone == 0 {
		our = t.cfg.main()
	}
	kludge := []byte("\x01RESCANNED " + t.cfg.ourAKA(link).String() + "\r")
	for i := range msgs {
		m := &msgs[i]
		text := append(append([]byte(nil), kludge...), m.Text...)
		pm := msgbase.ToPacked(m, "", 0, 0, 0, 0)
		t.sendEcho(area, text, pm, our, msgtext.Parse(m.Text).SeenBy(), []*Link{link}, true, out, st)
	}
	t.Log.Printf("areafix: rescanned %d messages of %s to %s", len(msgs), strings.ToUpper(tag), link.Addr)
	return len(msgs), true, nil
}

var msgSerial atomic.Uint32

// newMsgID returns a MSGID value for a message written by this system.
func (t *Tosser) newMsgID(our ftn.Addr) string {
	n := uint32(t.Now().Unix()) + msgSerial.Add(1)
	return fmt.Sprintf("%s %08x", our, n)
}

// maxReply is the largest reply text sent in one message; longer replies
// are split into parts.
const maxReply = 16 << 10

// robotReply stores a reply from the robot as local netmail to the sender
// of req, to be sent by the export step.
func (t *Tosser) robotReply(b msgbase.Base, req *msgbase.Message, to ftn.Addr, link *Link, rb *robot, r areafix.Reply) error {
	our := t.cfg.ourAKA(link)
	parts := splitText(r.Text, maxReply)
	for i, part := range parts {
		subject := r.Subject
		if len(parts) > 1 {
			subject = fmt.Sprintf("%s (%d/%d)", r.Subject, i+1, len(parts))
		}
		body, charset := encodeReply(part)
		id := t.newMsgID(our)
		var k bytes.Buffer
		fmt.Fprintf(&k, "\x01INTL %d:%d/%d %d:%d/%d\r", to.Zone, to.Net, to.Node, our.Zone, our.Net, our.Node)
		if our.Point != 0 {
			fmt.Fprintf(&k, "\x01FMPT %d\r", our.Point)
		}
		if to.Point != 0 {
			fmt.Fprintf(&k, "\x01TOPT %d\r", to.Point)
		}
		fmt.Fprintf(&k, "\x01MSGID: %s\r", id)
		if req.MsgID != "" {
			fmt.Fprintf(&k, "\x01REPLY: %s\r", req.MsgID)
		}
		fmt.Fprintf(&k, "\x01PID: %s\r", t.cfg.ProductName)
		if charset != "" {
			fmt.Fprintf(&k, "\x01CHRS: %s 2\r", charset)
		}
		k.Write(body)
		fmt.Fprintf(&k, "\r--- %s\r", t.cfg.ProductName)
		now := t.Now()
		m := msgbase.Message{
			AreaID: t.areaIDs[strings.ToUpper(t.cfg.NetmailArea)],
			From:   []byte(rb.cfg.FromName), To: req.From, Subject: []byte(truncate(subject, 71)),
			OrigAddr: our.String(), DestAddr: to.String(),
			WrittenAt: now, ArrivedAt: now,
			Attr: 0x0001 | 0x0080 | 0x0100, // private, kill/sent, local (hpt: loc pvt k/s)
			Text: k.Bytes(), Charset: charset, MsgID: id, Reply: req.MsgID, State: msgbase.LocalNew,
		}
		if err := b.Add(&m); err != nil {
			return err
		}
	}
	return nil
}

// encodeReply encodes a reply in CP866 when it is not plain ASCII (area
// descriptions may be Cyrillic), naming the character set.
func encodeReply(s string) ([]byte, string) {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return []byte(s), ""
	}
	if b, err := charmap.CodePage866.NewEncoder().Bytes([]byte(s)); err == nil {
		return b, "CP866"
	}
	return []byte(s), "UTF-8"
}

func splitText(s string, max int) []string {
	if len(s) <= max {
		return []string{s}
	}
	var parts []string
	for len(s) > max {
		cut := strings.LastIndexByte(s[:max], '\r')
		if cut <= 0 {
			cut = max - 1
		}
		parts = append(parts, s[:cut+1])
		s = s[cut+1:]
	}
	if s != "" {
		parts = append(parts, s)
	}
	return parts
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
