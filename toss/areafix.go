package toss

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"sync/atomic"

	"golang.org/x/text/encoding/charmap"

	"uncleeugene.kz/motoss/areafix"
	"uncleeugene.kz/motoss/ftn"
	"uncleeugene.kz/motoss/msgbase"
	"uncleeugene.kz/motoss/msgtext"
)

// Change is a change the tosser made to the configuration.
type Change struct {
	Tag         string
	Link        ftn.Addr
	Subscribe   bool
	Unsubscribe bool
	// NewArea is set for an area created from incoming echomail.
	NewArea *Area
}

func (t *Tosser) isRobot(to []byte) bool {
	for _, n := range t.cfg.Areafix.Names {
		if strings.EqualFold(strings.TrimSpace(string(to)), n) {
			return true
		}
	}
	return false
}

// areafix handles a request to the areafix robot straight from the packet
// (hpt: areafixfrompkt), checks it as hpt does, applies the subscription
// changes and queues the replies as local netmail for the export step.
func (t *Tosser) areafix(b msgbase.Base, msg *msgbase.Message, link *Link, st *Stats) error {
	st.Areafix++
	if t.cfg.Areafix.KeepRequests {
		req := *msg
		req.AreaID = t.areaIDs[strings.ToUpper(t.cfg.NetmailArea)]
		if err := b.Add(&req); err != nil {
			return err
		}
	}
	from, err := ftn.ParseAddr(msg.OrigAddr)
	if err != nil {
		return t.toBad(b, msg, "", "areafix request without a sender address", st)
	}
	var violation string
	switch {
	case link == nil:
		violation = "your system is unknown"
	case !link.Addr.Is4D(from):
		violation = "different pkt and msg addresses"
	default:
		pwd := link.AreafixPassword
		if pwd == "" {
			pwd = link.Password
		}
		if pwd != "" && !strings.EqualFold(strings.TrimSpace(string(msg.Subject)), pwd) {
			violation = "password error"
		}
	}
	if violation != "" {
		t.Log.Printf("areafix: security violation from %s: %s", from, violation)
		return t.robotReply(b, msg, from, link, areafix.SecurityViolation(violation))
	}

	req := areafix.Request{Groups: link.Groups, System: t.cfg.ourAKA(link).String(), Link: link.Addr.String()}
	for _, l := range msgtext.Parse(msg.Text).Body() {
		req.Lines = append(req.Lines, strings.TrimPrefix(string(l.Raw), "\n"))
	}
	for _, a := range t.cfg.Areas {
		if a.Kind == msgbase.Echo {
			req.Areas = append(req.Areas, areafix.Area{Tag: a.Tag, Description: a.Description, Group: a.Group, Linked: a.subscribed(link.Addr)})
		}
	}
	if t.cfg.Areafix.HelpFile != "" {
		if help, err := os.ReadFile(t.cfg.Areafix.HelpFile); err == nil {
			req.Help = string(help)
		} else {
			t.Log.Printf("areafix: help file: %v", err)
		}
	}
	res := areafix.Process(req)

	var changes []Change
	for _, c := range res.Changes {
		a := t.cfg.area(c.Tag)
		if c.Subscribe {
			a.Links = append(a.Links, link.Addr)
		} else {
			kept := a.Links[:0]
			for _, l := range a.Links {
				if !l.Is4D(link.Addr) {
					kept = append(kept, l)
				}
			}
			a.Links = kept
		}
		changes = append(changes, Change{Tag: a.Tag, Link: link.Addr, Subscribe: c.Subscribe, Unsubscribe: !c.Subscribe})
		t.Log.Printf("areafix: %s %s %s", link.Addr, map[bool]string{true: "subscribed to", false: "unsubscribed from"}[c.Subscribe], strings.ToUpper(a.Tag))
	}
	if len(changes) > 0 && t.OnChange != nil {
		if err := t.OnChange(changes); err != nil {
			return err
		}
	}
	for _, r := range res.Replies {
		if err := t.robotReply(b, msg, from, link, r); err != nil {
			return err
		}
	}
	return nil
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
func (t *Tosser) robotReply(b msgbase.Base, req *msgbase.Message, to ftn.Addr, link *Link, r areafix.Reply) error {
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
			From:   []byte(t.cfg.Areafix.FromName), To: req.From, Subject: []byte(truncate(subject, 71)),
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
