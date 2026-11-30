package toss

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/uncleeugene/motoss/bso"
	"github.com/uncleeugene/motoss/bundle"
	"github.com/uncleeugene/motoss/ftn"
	"github.com/uncleeugene/motoss/pkt"
)

// outbox collects outgoing messages per link, kind ("e" echomail, "n"
// netmail) and flavor until they are written as packets.
type outbox struct {
	order []string
	boxes map[string]*box
}

type box struct {
	link   *Link
	kind   string
	flavor bso.Flavor
	msgs   []*pkt.Message
}

func newOutbox() *outbox { return &outbox{boxes: map[string]*box{}} }

func (o *outbox) add(l *Link, kind string, flavor bso.Flavor, m *pkt.Message) {
	key := l.Addr.String() + "|" + kind + "|" + string(flavor)
	b := o.boxes[key]
	if b == nil {
		b = &box{link: l, kind: kind, flavor: flavor}
		o.boxes[key] = b
		o.order = append(o.order, key)
	}
	b.msgs = append(b.msgs, m)
}

// tempName encodes the destination in the file name of a packet in the
// temporary outbound: "2.5083.85.1_e_hold_<random>.pkt".
func tempName(a ftn.Addr, kind string, flavor bso.Flavor) string {
	var r [4]byte
	rand.Read(r[:])
	return fmt.Sprintf("%d.%d.%d.%d_%s_%s_%s.pkt", a.Zone, a.Net, a.Node, a.Point, kind, flavor, hex.EncodeToString(r[:]))
}

// parseTempName reads the name of a packet ("e" echomail or "n" netmail,
// .pkt) or of queued flow file lines ("f", .flow) in the temporary
// outbound.
func parseTempName(name string) (a ftn.Addr, kind string, flavor bso.Flavor, ok bool) {
	ext := filepath.Ext(name)
	if ext != ".pkt" && ext != ".flow" {
		return a, "", "", false
	}
	parts := strings.Split(strings.TrimSuffix(name, ext), "_")
	if len(parts) != 4 {
		return a, "", "", false
	}
	if _, err := fmt.Sscanf(parts[0], "%d.%d.%d.%d", &a.Zone, &a.Net, &a.Node, &a.Point); err != nil {
		return a, "", "", false
	}
	f, err := bso.ParseFlavor(parts[2])
	kindOK := (ext == ".pkt" && (parts[1] == "e" || parts[1] == "n")) || (ext == ".flow" && parts[1] == "f")
	return a, parts[1], f, err == nil && kindOK
}

// packItem is a file in the temporary outbound waiting for Pack.
type packItem struct {
	path   string
	kind   string
	flavor bso.Flavor
}

// writeOutbox writes the collected messages as packets into the temporary
// outbound, starting a new packet when one reaches PacketSize. Pack moves
// them into the outbound proper.
func (t *Tosser) writeOutbox(o *outbox) error {
	if err := os.MkdirAll(t.cfg.TempOutbound, 0o755); err != nil {
		return err
	}
	for _, key := range o.order {
		b := o.boxes[key]
		h, err := pkt.NewHeader(t.cfg.ourAKA(b.link), b.link.Addr, t.Now(), b.link.Password, 0x00FE, 0, 1)
		if err != nil {
			return err
		}
		for start := 0; start < len(b.msgs); {
			path := filepath.Join(t.cfg.TempOutbound, tempName(b.link.Addr, b.kind, b.flavor))
			tmp := path + ".tmp"
			f, err := os.Create(tmp)
			if err != nil {
				return err
			}
			w, err := pkt.NewWriter(f, &h)
			if err != nil {
				f.Close()
				return err
			}
			size := int64(pkt.HeaderSize)
			n := start
			for n < len(b.msgs) && (n == start || size < t.cfg.PacketSize) {
				m := b.msgs[n]
				if err := w.Write(m); err != nil {
					f.Close()
					return err
				}
				size += int64(14 + len(m.DateTime) + len(m.To) + len(m.From) + len(m.Subject) + len(m.Text) + 5)
				n++
			}
			if err := w.Close(); err == nil {
				err = f.Sync()
			}
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
			// Only complete packets get the .pkt name Pack looks for.
			if err := os.Rename(tmp, path); err != nil {
				return err
			}
			start = n
		}
	}
	return nil
}

// Pack moves the packets in the temporary outbound into the outbound:
// echomail packets into the link's bundle (listed in its flow file, to be
// truncated after sending), netmail into its netmail packet, and the
// queued lines for file echoes into the link's flow file. A link whose
// busy flag is set is skipped and tried again next time.
func (t *Tosser) Pack(st *Stats) error {
	entries, err := os.ReadDir(t.cfg.TempOutbound)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	byLink := map[string][]packItem{}
	addrs := map[string]ftn.Addr{}
	for _, e := range entries {
		a, kind, flavor, ok := parseTempName(e.Name())
		if !ok {
			continue
		}
		k := a.String()
		addrs[k] = a
		byLink[k] = append(byLink[k], packItem{filepath.Join(t.cfg.TempOutbound, e.Name()), kind, flavor})
	}
	keys := make([]string, 0, len(byLink))
	for k := range byLink {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		a := addrs[k]
		items := byLink[k]
		link := t.cfg.link(a)
		if link == nil {
			// Netmail may go to systems that are not links (crash and hold
			// mail is delivered directly); echomail only goes to links.
			for _, it := range items {
				if it.kind == "e" {
					st.Warnings = append(st.Warnings, fmt.Sprintf("echomail for %s, which is not a link, stays in %s", a, t.cfg.TempOutbound))
				}
			}
			link = &Link{Addr: a}
		}
		unlock, err := t.ob.Lock(a)
		if errors.Is(err, bso.ErrBusy) {
			st.Waiting = append(st.Waiting, a.String())
			continue
		}
		if err != nil {
			return err
		}
		if err := t.pruneFlows(a); err != nil {
			unlock()
			return err
		}
		sort.Slice(items, func(i, j int) bool { return items[i].path < items[j].path })
		var echo []string
		for _, it := range items {
			if it.kind == "e" {
				if t.cfg.link(a) != nil {
					echo = append(echo, it.path)
				}
				continue
			}
			if it.kind == "f" {
				if err := t.packFlow(a, it); err != nil {
					unlock()
					return err
				}
				continue
			}
			if err := t.packNetmail(a, it.flavor, it.path); err != nil {
				unlock()
				return err
			}
		}
		if len(echo) > 0 {
			if err := t.packEcho(link, echo); err != nil {
				unlock()
				return err
			}
		}
		unlock()
		packed := 0
		for _, it := range items {
			if it.kind == "n" || (it.kind == "e" && t.cfg.link(a) != nil) {
				packed++
			}
		}
		if packed > 0 {
			st.link(a).PacketsOut += packed
		}
	}
	return nil
}

func (t *Tosser) packEcho(link *Link, packets []string) error {
	dir, _ := t.ob.Dir(link.Addr)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	base := bundle.BaseName(t.cfg.ourAKA(link), link.Addr)
	t.removeOldTruncatedBundles(dir, base)
	choice, err := bundle.Choose(dir, base, t.Now(), t.cfg.BundleSize)
	if err != nil {
		return err
	}
	if err := bundle.Add(choice.Path, packets); err != nil {
		return err
	}
	// "#": momail truncates the bundle after sending, keeping its name
	// taken for the day as ArcMail requires.
	if err := t.ob.AddToFlow(link.Addr, link.EchoFlavor, "#"+choice.Path); err != nil {
		return err
	}
	for _, p := range packets {
		if err := os.Remove(p); err != nil {
			return err
		}
	}
	return nil
}

// removeOldTruncatedBundles deletes empty (sent) bundles of earlier days,
// so their names can be used again.
func (t *Tosser) removeOldTruncatedBundles(dir, base string) {
	entries, _ := os.ReadDir(dir)
	now := t.Now()
	today := now.Format("2006-01-02")
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(strings.ToLower(name), strings.ToLower(base)+".") || !bundle.IsBundleName(name) {
			continue
		}
		if info, err := e.Info(); err == nil && info.Size() == 0 && info.ModTime().In(now.Location()).Format("2006-01-02") != today {
			os.Remove(filepath.Join(dir, name))
		}
	}
}

func (t *Tosser) packNetmail(a ftn.Addr, flavor bso.Flavor, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	r, err := pkt.NewReader(f)
	if err != nil {
		f.Close()
		return err
	}
	var msgs []*pkt.Message
	for {
		m, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			f.Close()
			return err
		}
		msgs = append(msgs, m)
	}
	f.Close()
	if err := t.ob.AppendNetmail(a, flavor, &r.Header, msgs); err != nil {
		return err
	}
	return os.Remove(path)
}
