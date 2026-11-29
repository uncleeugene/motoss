package toss

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"

	"github.com/uncleeugene/motoss/ftn"
	"github.com/uncleeugene/motoss/msgbase"
)

// Post is a message to post from a program (statistics, announcements),
// as "hpt post" does.
type Post struct {
	// Area is the tag of an echo or local area, or of the netmail area.
	Area    string
	From    string // default: the sysop
	To      string // default: "All"; required for netmail
	ToAddr  ftn.Addr
	Subject string
	// Text is the message text in UTF-8, lines ending in \n or \r\n. It is
	// converted to the area's character set where it can be; otherwise it
	// is sent as UTF-8.
	Text string
	// Origin is the origin line's text (default: the system name).
	Origin string
}

// Post stores a message written by a program as a local message: the next
// export sends it. It returns the stored message.
func (t *Tosser) Post(p Post) (*msgbase.Message, error) {
	if p.From == "" {
		p.From = t.cfg.Sysop
	}
	if p.From == "" {
		return nil, errors.New("post: no author: give one, or set system.sysop")
	}
	if p.Origin == "" {
		p.Origin = t.cfg.SystemName
	}
	netmail := t.cfg.NetmailArea != "" && strings.EqualFold(p.Area, t.cfg.NetmailArea)
	var area *Area
	our := t.cfg.main()
	charset := ""
	if netmail {
		if p.To == "" || p.ToAddr.Zone == 0 {
			return nil, errors.New("post: netmail needs a recipient name and address")
		}
		our = t.cfg.ourAKA(t.cfg.link(p.ToAddr))
	} else {
		if area = t.cfg.area(p.Area); area == nil {
			return nil, fmt.Errorf("post: no area %s", p.Area)
		}
		if area.Passthrough {
			return nil, fmt.Errorf("post: %s is a passthrough area", area.Tag)
		}
		if area.AKA.Zone != 0 {
			our = area.AKA
		}
		charset = area.Charset
		if p.To == "" {
			p.To = "All"
		}
	}
	id, ok := t.areaIDs[strings.ToUpper(p.Area)]
	if !ok {
		return nil, fmt.Errorf("post: %s is not in the message base", p.Area)
	}

	// Names, subject and text share one character set.
	enc, chrs := encoderFor(charset)
	from, to, subj, body := []byte(p.From), []byte(p.To), []byte(p.Subject), []byte(normalizeLines(p.Text))
	if enc != nil {
		var err error
		var conv [4][]byte
		for i, b := range [][]byte{from, to, subj, body} {
			if conv[i], err = enc.NewEncoder().Bytes(b); err != nil {
				break
			}
		}
		if err == nil {
			from, to, subj, body = conv[0], conv[1], conv[2], conv[3]
		} else {
			chrs = "UTF-8 4" // not representable: send it as it is
		}
	} else if !isASCII(from, to, subj, body) {
		chrs = "UTF-8 4"
	}

	now := t.Now()
	_, offset := now.Zone()
	tz := offset / 60
	msgid := t.newMsgID(our)
	var k bytes.Buffer
	if netmail {
		fmt.Fprintf(&k, "\x01INTL %d:%d/%d %d:%d/%d\r", p.ToAddr.Zone, p.ToAddr.Net, p.ToAddr.Node, our.Zone, our.Net, our.Node)
		if our.Point != 0 {
			fmt.Fprintf(&k, "\x01FMPT %d\r", our.Point)
		}
		if p.ToAddr.Point != 0 {
			fmt.Fprintf(&k, "\x01TOPT %d\r", p.ToAddr.Point)
		}
	}
	fmt.Fprintf(&k, "\x01MSGID: %s\r", msgid)
	fmt.Fprintf(&k, "\x01TZUTC: %s\r", tzutc(tz))
	fmt.Fprintf(&k, "\x01PID: %s\r", t.cfg.ProductName)
	if chrs != "" {
		fmt.Fprintf(&k, "\x01CHRS: %s\r", chrs)
	}
	k.Write(body)
	if !bytes.HasSuffix(body, []byte("\r")) {
		k.WriteByte('\r')
	}
	fmt.Fprintf(&k, "\r--- %s\r", t.cfg.ProductName)
	if !netmail {
		origin := []byte(p.Origin)
		if enc != nil && chrs != "UTF-8 4" {
			if b, err := enc.NewEncoder().Bytes(origin); err == nil {
				origin = b
			}
		}
		// The origin line may be 79 characters long.
		tail := fmt.Sprintf(" (%s)", our)
		origin = truncateBytes(origin, 79-len(" * Origin: ")-len(tail))
		fmt.Fprintf(&k, " * Origin: %s%s\r", origin, tail)
	}

	m := &msgbase.Message{
		AreaID: id, From: truncateBytes(from, 35), To: truncateBytes(to, 35), Subject: truncateBytes(subj, 71),
		OrigAddr: our.String(), WrittenAt: now.UTC(), TZOffset: &tz, ArrivedAt: now,
		Attr: 0x0100, // local
		Text: k.Bytes(), MsgID: msgid, State: msgbase.LocalNew,
	}
	if chrs != "" {
		m.Charset = strings.Fields(chrs)[0]
	}
	if netmail {
		m.DestAddr = p.ToAddr.String()
		m.Attr |= 0x0001 // private
	}
	if err := t.base.Add(m); err != nil {
		return nil, err
	}
	t.Log.Printf("posted %q to %s from %s", p.Subject, strings.ToUpper(p.Area), p.From)
	return m, nil
}

// encoderFor returns the encoding of an area's character set and its CHRS
// value; nil for none or UTF-8.
func encoderFor(charset string) (encoding.Encoding, string) {
	switch strings.ToUpper(strings.ReplaceAll(charset, "_", "-")) {
	case "CP866", "IBM866", "IBMPC", "+7-FIDO", "+7":
		return charmap.CodePage866, "CP866 2"
	case "CP1251", "WINDOWS-1251":
		return charmap.Windows1251, "CP1251 2"
	case "KOI8-R", "KOI8":
		return charmap.KOI8R, "KOI8-R 2"
	case "KOI8-U":
		return charmap.KOI8U, "KOI8-U 2"
	case "CP437":
		return charmap.CodePage437, "CP437 2"
	case "CP850":
		return charmap.CodePage850, "CP850 2"
	case "LATIN-1", "ISO-8859-1", "LATIN1":
		return charmap.ISO8859_1, "LATIN-1 2"
	case "UTF-8", "UTF8":
		return nil, "UTF-8 4"
	}
	return nil, ""
}

// tzutc formats a TZUTC kludge value: minutes east of UTC as [-]hhmm.
func tzutc(minutes int) string {
	sign := ""
	if minutes < 0 {
		sign, minutes = "-", -minutes
	}
	return fmt.Sprintf("%s%02d%02d", sign, minutes/60, minutes%60)
}

// normalizeLines turns \r\n and \n line ends into the FTN \r.
func normalizeLines(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\r")
	return strings.ReplaceAll(s, "\n", "\r")
}

func isASCII(parts ...[]byte) bool {
	for _, p := range parts {
		for _, c := range p {
			if c >= 0x80 {
				return false
			}
		}
	}
	return true
}

// truncateBytes cuts b to n bytes, without splitting a UTF-8 character
// (in single-byte character sets every cut is fine).
func truncateBytes(b []byte, n int) []byte {
	if len(b) <= n {
		return b
	}
	if utf8.Valid(b) {
		for n > 0 && !utf8.RuneStart(b[n]) {
			n--
		}
	}
	return b[:n]
}
