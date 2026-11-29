package pkt

import (
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/uncleeugene/motoss/ftn"
)

// HeaderSize is the size of every packet header type this package handles.
const HeaderSize = 58

// Format is the packet header layout.
type Format int

const (
	// Format2 is the original FTS-0001 type 2 ("stone age") header.
	Format2 Format = iota
	// Format2Plus is the type 2+ header (FSC-0039 / FSC-0048): type 2 with
	// a capability word, points and a second copy of the zones.
	Format2Plus
	// Format22 is the type 2.2 header (FSC-0045): points and domains, no
	// packet date.
	Format22
)

func (f Format) String() string {
	switch f {
	case Format2:
		return "2"
	case Format2Plus:
		return "2+"
	case Format22:
		return "2.2"
	}
	return fmt.Sprintf("Format(%d)", int(f))
}

// Header is a packet header. Which fields are meaningful depends on Format;
// the others are zero. All bytes of the header are represented, so
// MarshalBinary reproduces the header it was parsed from.
type Header struct {
	Format Format

	OrigNode, DestNode uint16
	OrigNet, DestNet   uint16
	// OrigZone and DestZone are the zone fields at offsets 34 and 36
	// (FSC-0039 "QOrgZone"/"QDstZone" in type 2+).
	OrigZone, DestZone uint16

	// Packet creation time, types 2 and 2+. Month is 0-based, as stored.
	Year, Month, Day, Hour, Minute, Second uint16
	// Baud is the baud rate field (types 2 and 2+).
	Baud uint16

	// ProductCode combines the low byte (offset 24) and, in type 2+, the
	// high byte (offset 42).
	ProductCode uint16
	// RevMajor (offset 25) and RevMinor (type 2+, offset 43) are the
	// product's version.
	RevMajor, RevMinor uint8
	Password           [8]byte

	// Type 2+ only.
	AuxNet               uint16
	CapWord              uint16
	OrigZone2, DestZone2 uint16 // zones at offsets 46 and 48
	// Points: type 2+ (offsets 50, 52) and type 2.2 (offsets 4, 6).
	OrigPoint, DestPoint uint16
	// ProductData: type 2+ and 2.2 (offset 54).
	ProductData [4]byte

	// Type 2.2 only.
	OrigDomain, DestDomain [8]byte
	Reserved               [8]byte // offsets 8..15

	// Fill holds offsets 38..57 of a type 2 header.
	Fill [20]byte
}

// ErrShortHeader is returned when fewer than HeaderSize bytes are available.
var ErrShortHeader = errors.New("pkt: packet shorter than its header")

// ParseHeader decodes a packet header. It detects the format: type 2.2 by
// its sub-version, type 2+ by a valid capability word with bit 0 set,
// anything else as type 2.
func ParseHeader(b []byte) (Header, error) {
	if len(b) < HeaderSize {
		return Header{}, ErrShortHeader
	}
	u := func(off int) uint16 { return binary.LittleEndian.Uint16(b[off:]) }
	if v := u(18); v != 2 {
		return Header{}, fmt.Errorf("pkt: packet version %d, want 2", v)
	}
	var h Header
	h.OrigNode, h.DestNode = u(0), u(2)
	h.OrigNet, h.DestNet = u(20), u(22)
	h.ProductCode = uint16(b[24])
	h.RevMajor = b[25]
	copy(h.Password[:], b[26:34])
	h.OrigZone, h.DestZone = u(34), u(36)

	capWord, cwCopy := u(44), u(40)
	switch {
	case u(16) == 2: // FSC-0045 sub-version where type 2 has the baud rate
		h.Format = Format22
		h.OrigPoint, h.DestPoint = u(4), u(6)
		copy(h.Reserved[:], b[8:16])
		copy(h.OrigDomain[:], b[38:46])
		copy(h.DestDomain[:], b[46:54])
		copy(h.ProductData[:], b[54:58])
	case capWord == cwCopy>>8|cwCopy<<8 && capWord&1 != 0:
		h.Format = Format2Plus
		h.readDate(u)
		h.AuxNet = u(38)
		h.ProductCode |= uint16(b[42]) << 8
		h.RevMinor = b[43]
		h.CapWord = capWord
		h.OrigZone2, h.DestZone2 = u(46), u(48)
		h.OrigPoint, h.DestPoint = u(50), u(52)
		copy(h.ProductData[:], b[54:58])
	default:
		h.Format = Format2
		h.readDate(u)
		copy(h.Fill[:], b[38:58])
	}
	return h, nil
}

func (h *Header) readDate(u func(int) uint16) {
	h.Year, h.Month, h.Day = u(4), u(6), u(8)
	h.Hour, h.Minute, h.Second = u(10), u(12), u(14)
	h.Baud = u(16)
}

// MarshalBinary encodes the header in its Format.
func (h *Header) MarshalBinary() ([]byte, error) {
	b := make([]byte, HeaderSize)
	p := func(off int, v uint16) { binary.LittleEndian.PutUint16(b[off:], v) }
	p(0, h.OrigNode)
	p(2, h.DestNode)
	p(18, 2)
	p(20, h.OrigNet)
	p(22, h.DestNet)
	b[24] = byte(h.ProductCode)
	b[25] = h.RevMajor
	copy(b[26:34], h.Password[:])
	p(34, h.OrigZone)
	p(36, h.DestZone)
	switch h.Format {
	case Format22:
		p(4, h.OrigPoint)
		p(6, h.DestPoint)
		copy(b[8:16], h.Reserved[:])
		p(16, 2)
		copy(b[38:46], h.OrigDomain[:])
		copy(b[46:54], h.DestDomain[:])
		copy(b[54:58], h.ProductData[:])
	case Format2Plus:
		if h.CapWord&1 == 0 {
			return nil, errors.New("pkt: type 2+ header needs capability word bit 0")
		}
		h.writeDate(p)
		p(38, h.AuxNet)
		p(40, h.CapWord>>8|h.CapWord<<8)
		b[42] = byte(h.ProductCode >> 8)
		b[43] = h.RevMinor
		p(44, h.CapWord)
		p(46, h.OrigZone2)
		p(48, h.DestZone2)
		p(50, h.OrigPoint)
		p(52, h.DestPoint)
		copy(b[54:58], h.ProductData[:])
	case Format2:
		h.writeDate(p)
		copy(b[38:58], h.Fill[:])
	default:
		return nil, fmt.Errorf("pkt: unknown header format %v", h.Format)
	}
	return b, nil
}

func (h *Header) writeDate(p func(int, uint16)) {
	p(4, h.Year)
	p(6, h.Month)
	p(8, h.Day)
	p(10, h.Hour)
	p(12, h.Minute)
	p(14, h.Second)
	p(16, h.Baud)
}

// Orig returns the address of the system that created the packet.
func (h *Header) Orig() ftn.Addr {
	a := ftn.Addr{Zone: h.OrigZone, Net: h.OrigNet, Node: h.OrigNode}
	switch h.Format {
	case Format2Plus:
		if h.OrigZone2 != 0 {
			a.Zone = h.OrigZone2
		}
		a.Point = h.OrigPoint
		// FSC-0048: a point may put -1 in the net field and its net in AuxNet.
		if a.Net == 0xFFFF && a.Point != 0 && h.AuxNet != 0 {
			a.Net = h.AuxNet
		}
	case Format22:
		a.Point = h.OrigPoint
		a.Domain = cString(h.OrigDomain[:])
	}
	return a
}

// Dest returns the address the packet is for.
func (h *Header) Dest() ftn.Addr {
	a := ftn.Addr{Zone: h.DestZone, Net: h.DestNet, Node: h.DestNode}
	switch h.Format {
	case Format2Plus:
		if h.DestZone2 != 0 {
			a.Zone = h.DestZone2
		}
		a.Point = h.DestPoint
	case Format22:
		a.Point = h.DestPoint
		a.Domain = cString(h.DestDomain[:])
	}
	return a
}

// PasswordString returns the packet password without its NUL padding.
// Passwords are compared case-insensitively by convention; this returns
// them as stored.
func (h *Header) PasswordString() string { return cString(h.Password[:]) }

// Time returns the packet creation time from the header, interpreted as
// UTC (the header has no time zone). ok is false for type 2.2 headers,
// which have no date, and for out-of-range values.
func (h *Header) Time() (t time.Time, ok bool) {
	if h.Format == Format22 || h.Month > 11 || h.Day < 1 || h.Day > 31 || h.Hour > 23 || h.Minute > 59 || h.Second > 59 {
		return time.Time{}, false
	}
	return time.Date(int(h.Year), time.Month(h.Month+1), int(h.Day), int(h.Hour), int(h.Minute), int(h.Second), 0, time.UTC), true
}

// NewHeader returns a type 2+ header for a packet from orig to dest,
// created at t, with the given password (at most 8 bytes). Points use the
// FSC-0039 convention: the real net in the net field.
func NewHeader(orig, dest ftn.Addr, t time.Time, password string, productCode uint16, revMajor, revMinor uint8) (Header, error) {
	if len(password) > 8 {
		return Header{}, fmt.Errorf("pkt: password longer than 8 bytes")
	}
	t = t.UTC()
	h := Header{
		Format:   Format2Plus,
		OrigNode: orig.Node, DestNode: dest.Node,
		OrigNet: orig.Net, DestNet: dest.Net,
		OrigZone: orig.Zone, DestZone: dest.Zone,
		OrigZone2: orig.Zone, DestZone2: dest.Zone,
		OrigPoint: orig.Point, DestPoint: dest.Point,
		Year: uint16(t.Year()), Month: uint16(t.Month() - 1), Day: uint16(t.Day()),
		Hour: uint16(t.Hour()), Minute: uint16(t.Minute()), Second: uint16(t.Second()),
		ProductCode: productCode, RevMajor: revMajor, RevMinor: revMinor,
		CapWord: 1,
	}
	copy(h.Password[:], password)
	return h, nil
}

func cString(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}
