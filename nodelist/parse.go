package nodelist

import (
	"strconv"
	"strings"

	"github.com/uncleeugene/motoss/ftn"
)

// Entry is a system in a nodelist or pointlist.
type Entry struct {
	Addr ftn.Addr
	// Kind is zone, region, host, hub, node or point.
	Kind string
	// Status is "", pvt, hold or down (the keyword of a node that is not
	// a normal one).
	Status string
	// Hub is where mail for the system goes on its way through the net:
	// its hub, or its host if it has none (for a point: its boss's). Zero
	// for zones, regions and hosts.
	Hub ftn.Addr
	// Region is the region number the system is in, 0 if none.
	Region int
	// Name, Location and Sysop have the nodelist's underscores turned
	// back into spaces.
	Name, Location, Sysop string
	Phone                 string
	Speed                 int
	// Flags is the rest of the line ("CM,IBN,INA:f1.example.org").
	Flags string
	// List is the name of the list it is from (set by the index).
	List string
}

// ParseOptions are the settings of Parse.
type ParseOptions struct {
	// Zone is the zone of a list that has no Zone line (a regional
	// segment); 0 drops entries before the first Zone line.
	Zone uint16
	// Decode turns text fields into UTF-8 (nil: kept as they are).
	Decode func(string) string
}

// Parse reads the entries of a nodelist or pointlist. It understands the
// standard format with Point lines after their node, and the Boss format
// of pointlists ("Boss,2:5020/1042" and the points after it). It returns
// the number of lines it could not read.
func Parse(data []byte, opts ParseOptions) (entries []Entry, bad int) {
	text := func(s string) string {
		s = strings.ReplaceAll(s, "_", " ")
		if opts.Decode != nil {
			s = opts.Decode(s)
		}
		return s
	}
	var zone, net uint16 = opts.Zone, 0
	region := 0
	var hub, boss ftn.Addr // the current hub or host; the node points belong to
	var lastNode Entry     // the last zone, region, host, hub or node read
	inBoss := false
	haveNet := false
	for _, raw := range lines(data) {
		line := strings.TrimSpace(strings.TrimRight(raw, "\r"))
		if line == "" || line[0] == ';' {
			continue
		}
		f := strings.Split(line, ",")
		kw := strings.ToLower(strings.TrimSpace(f[0]))
		if kw == "boss" {
			if len(f) < 2 {
				bad++
				continue
			}
			a, err := ftn.ParseAddr(strings.TrimSpace(f[1]))
			if err != nil {
				bad++
				continue
			}
			boss, inBoss = a, true
			continue
		}
		if len(f) < 7 {
			bad++
			continue
		}
		n, err := strconv.ParseUint(strings.TrimSpace(f[1]), 10, 16)
		if err != nil {
			bad++
			continue
		}
		num := uint16(n)
		e := Entry{Name: text(f[2]), Location: text(f[3]), Sysop: text(f[4]), Phone: f[5], Flags: strings.Join(f[7:], ",")}
		e.Speed, _ = strconv.Atoi(strings.TrimSpace(f[6]))

		point := kw == "point" || (inBoss && kw == "")
		switch {
		case point:
			if boss.Zone == 0 {
				bad++
				continue
			}
			e.Kind, e.Addr = "point", ftn.Addr{Zone: boss.Zone, Net: boss.Net, Node: boss.Node, Point: num}
			// The boss's hub, when the boss is in this list; otherwise
			// the boss's own entry (in another list) tells.
			if lastNode.Addr.Is4D(boss) {
				e.Hub, e.Region = lastNode.Hub, lastNode.Region
				if lastNode.Kind != "node" {
					e.Hub = lastNode.Addr
				}
			}
		case kw == "zone":
			zone, net, region, haveNet, inBoss = num, num, 0, true, false
			e.Kind, e.Addr = "zone", ftn.Addr{Zone: zone, Net: num}
			hub = e.Addr
		case kw == "region":
			net, region, haveNet, inBoss = num, int(num), true, false
			e.Kind, e.Addr = "region", ftn.Addr{Zone: zone, Net: num}
			hub = e.Addr
		case kw == "host":
			net, haveNet, inBoss = num, true, false
			e.Kind, e.Addr = "host", ftn.Addr{Zone: zone, Net: num}
			hub = e.Addr
		case kw == "hub", kw == "", kw == "pvt", kw == "hold", kw == "down":
			if !haveNet || zone == 0 {
				bad++
				continue
			}
			e.Addr = ftn.Addr{Zone: zone, Net: net, Node: num}
			e.Region = region
			if kw == "hub" {
				e.Kind = "hub"
				e.Hub = ftn.Addr{Zone: zone, Net: net} // the host
				hub = e.Addr
			} else {
				e.Kind, e.Status = "node", kw
				e.Hub = hub
			}
			inBoss = false
		default:
			bad++
			continue
		}
		if e.Kind == "zone" || e.Kind == "region" || e.Kind == "host" {
			e.Region = region
		}
		if e.Addr.Zone == 0 {
			bad++
			continue
		}
		if e.Kind != "point" {
			boss, lastNode = e.Addr, e // Point lines follow their node
		}
		entries = append(entries, e)
	}
	return entries, bad
}
