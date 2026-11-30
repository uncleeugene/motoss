// Package bso handles a Binkley-style outbound (FTS-5005): where the files
// for a system go, flow files, netmail packets and busy flags. It uses the
// same layout as momail.
package bso

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/uncleeugene/motoss/ftn"
	"github.com/uncleeugene/motoss/pkt"
)

// Flavor is the priority of outbound mail.
type Flavor string

const (
	Normal Flavor = "normal"
	Hold   Flavor = "hold"
	Crash  Flavor = "crash"
	Direct Flavor = "direct"
)

// ParseFlavor accepts the flavor names used in hpt configurations.
func ParseFlavor(s string) (Flavor, error) {
	switch strings.ToLower(s) {
	case "", "normal":
		return Normal, nil
	case "hold":
		return Hold, nil
	case "crash":
		return Crash, nil
	case "direct", "immediate":
		return Direct, nil
	}
	return "", fmt.Errorf("bso: unknown flavor %q", s)
}

func (f Flavor) letter() string {
	switch f {
	case Hold:
		return "h"
	case Crash:
		return "c"
	case Direct:
		return "d"
	}
	return "f"
}

// Outbound is the outbound of the default zone; other zones are its
// siblings with a ".zzz" (hex) suffix, as in hpt's "outbound" setting.
type Outbound struct {
	Root        string
	DefaultZone uint16
	// StaleBusy is the age after which a busy flag is considered left over
	// from a crashed program and removed (default 24 hours, like momail).
	StaleBusy time.Duration
}

// Dir returns the directory and the file name base for a system.
func (o Outbound) Dir(a ftn.Addr) (dir, base string) {
	dir = o.Root
	if a.Zone != o.DefaultZone {
		dir = fmt.Sprintf("%s.%03x", o.Root, a.Zone)
	}
	if a.Point != 0 {
		return filepath.Join(dir, fmt.Sprintf("%04x%04x.pnt", a.Net, a.Node)), fmt.Sprintf("%08x", a.Point)
	}
	return dir, fmt.Sprintf("%04x%04x", a.Net, a.Node)
}

// FlowPath is the flow file of a system for a flavor (.flo, .hlo, ...).
func (o Outbound) FlowPath(a ftn.Addr, f Flavor) string {
	dir, base := o.Dir(a)
	return filepath.Join(dir, base+"."+f.letter()+"lo")
}

// NetmailPath is the netmail packet of a system for a flavor (.out,
// .hut, .cut, .dut).
func (o Outbound) NetmailPath(a ftn.Addr, f Flavor) string {
	dir, base := o.Dir(a)
	ext := ".out"
	if f != Normal {
		ext = "." + f.letter() + "ut"
	}
	return filepath.Join(dir, base+ext)
}

// ErrBusy is returned by Lock when a session or another program is
// working with the system.
var ErrBusy = errors.New("bso: system is busy")

// Lock creates the busy flag of a system. The returned function removes
// it. A flag older than StaleBusy is removed first.
func (o Outbound) Lock(a ftn.Addr) (unlock func(), err error) {
	dir, base := o.Dir(a)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	bsy := filepath.Join(dir, base+".bsy")
	stale := o.StaleBusy
	if stale == 0 {
		stale = 24 * time.Hour
	}
	for attempt := 0; attempt < 2; attempt++ {
		f, err := os.OpenFile(bsy, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			fmt.Fprintf(f, "%d\n", os.Getpid())
			f.Close()
			return func() { os.Remove(bsy) }, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		info, serr := os.Stat(bsy)
		if serr != nil || time.Since(info.ModTime()) < stale {
			return nil, ErrBusy
		}
		os.Remove(bsy)
	}
	return nil, ErrBusy
}

// AddToFlow adds a line ("#/path/bundle.fr0", "^/path/file") to a flow
// file unless the same line is already in it.
func (o Outbound) AddToFlow(a ftn.Addr, f Flavor, line string) error {
	path := o.FlowPath(a, f)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, l := range strings.Split(string(data), "\n") {
		if strings.TrimRight(l, "\r") == line {
			return nil
		}
	}
	fh, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if len(data) > 0 && data[len(data)-1] != '\n' {
		fh.WriteString("\n")
	}
	_, err = fh.WriteString(line + "\n")
	if cerr := fh.Close(); err == nil {
		err = cerr
	}
	return err
}

// AppendNetmail adds messages to the netmail packet of a system, creating
// it with header h if it does not exist. A packet without a terminator is
// extended as it is.
func (o Outbound) AppendNetmail(a ftn.Addr, f Flavor, h *pkt.Header, msgs []*pkt.Message) error {
	path := o.NetmailPath(a, f)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	fh, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	defer fh.Close()
	info, err := fh.Stat()
	if err != nil {
		return err
	}
	var w *pkt.Writer
	if info.Size() == 0 {
		if w, err = pkt.NewWriter(fh, h); err != nil {
			return err
		}
	} else {
		if info.Size() < pkt.HeaderSize {
			return fmt.Errorf("bso: %s is not a packet", path)
		}
		end := info.Size()
		var tail [2]byte
		if _, err := fh.ReadAt(tail[:], end-2); err != nil {
			return err
		}
		if tail == [2]byte{0, 0} && end > pkt.HeaderSize {
			end -= 2
		}
		if _, err := fh.Seek(end, io.SeekStart); err != nil {
			return err
		}
		if err := fh.Truncate(end); err != nil {
			return err
		}
		w = pkt.NewAppender(fh)
	}
	for _, m := range msgs {
		if err := w.Write(m); err != nil {
			return err
		}
	}
	if err := w.Close(); err != nil {
		return err
	}
	return fh.Sync()
}

// FlowEntries lists the file paths in a flow file, without their prefixes.
func FlowEntries(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []string
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if l == "" || l[0] == '~' {
			continue
		}
		if strings.ContainsRune("^#-@", rune(l[0])) {
			l = l[1:]
		}
		out = append(out, l)
	}
	return out, sc.Err()
}

// RewriteFlow replaces the lines of a system's flow file with what edit
// returns for them; a flow file left without lines is removed. The caller
// should hold the system's busy flag.
func (o Outbound) RewriteFlow(a ftn.Addr, f Flavor, edit func(lines []string) []string) error {
	path := o.FlowPath(a, f)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var lines []string
	for _, l := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		if l != "" {
			lines = append(lines, l)
		}
	}
	out := edit(lines)
	if strings.Join(out, "\n") == strings.Join(lines, "\n") {
		return nil
	}
	if len(out) == 0 {
		return os.Remove(path)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(out, "\n")+"\n"), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Flavors lists every flavor.
var Flavors = []Flavor{Normal, Hold, Crash, Direct}
