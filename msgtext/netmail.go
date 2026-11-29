package msgtext

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/uncleeugene/motoss/ftn"
)

// NetmailAddrs works out the full origin and destination of a netmail
// message from the net/node fields of its packed header and its INTL, FMPT
// and TOPT kludges (FTS-4001). Without INTL, both addresses are taken to be
// in defaultZone.
func (t *Text) NetmailAddrs(origNet, origNode, destNet, destNode, defaultZone uint16) (orig, dest ftn.Addr, err error) {
	orig = ftn.Addr{Zone: defaultZone, Net: origNet, Node: origNode}
	dest = ftn.Addr{Zone: defaultZone, Net: destNet, Node: destNode}
	if v, ok := t.Kludge("INTL"); ok {
		f := strings.Fields(v)
		if len(f) != 2 {
			return orig, dest, fmt.Errorf("msgtext: bad INTL %q", v)
		}
		d, err1 := ftn.ParseAddr(f[0])
		o, err2 := ftn.ParseAddr(f[1])
		if err1 != nil || err2 != nil {
			return orig, dest, fmt.Errorf("msgtext: bad INTL %q", v)
		}
		dest.Zone, dest.Net, dest.Node = d.Zone, d.Net, d.Node
		orig.Zone, orig.Net, orig.Node = o.Zone, o.Net, o.Node
	}
	for _, k := range []struct {
		name string
		dst  *uint16
	}{{"FMPT", &orig.Point}, {"TOPT", &dest.Point}} {
		if v, ok := t.Kludge(k.name); ok {
			p, err := strconv.ParseUint(v, 10, 16)
			if err != nil {
				return orig, dest, fmt.Errorf("msgtext: bad %s %q", k.name, v)
			}
			*k.dst = uint16(p)
		}
	}
	return orig, dest, nil
}

// AddVia appends a Via kludge line (FTS-4009) at the end of the text:
// "^AVia 2:5083/85 @20261128.190405.UTC motoss 0.1".
func (t *Text) AddVia(line string) {
	t.Lines = append(t.Lines, Line{Kind: Kludge, Raw: []byte("\x01Via " + line)})
	t.FinalCR = true
}
