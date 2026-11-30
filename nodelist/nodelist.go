// Package nodelist reads FidoNet nodelists and pointlists (FTS-0005),
// applies NODEDIFFs to them, finds new ones among received files, and
// keeps an index of their entries in SQLite.
package nodelist

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Header is what the first line of a nodelist says:
// ";A Friday, November 27, 2026 -- Day number 331 : 12345".
type Header struct {
	Line string
	// Year and Day (of the year) the list is for; 0 if the line does not
	// say.
	Year, Day int
	// CRC is the CRC-16 of the rest of the file, -1 if the line gives none.
	CRC int
}

var (
	yearRe = regexp.MustCompile(`\b(19|20)\d\d\b`)
	dayRe  = regexp.MustCompile(`(?i)day\s+number\s+(\d{1,3})`)
	crcRe  = regexp.MustCompile(`:\s*(\d{1,5})\s*$`)
)

// ParseHeader reads a nodelist's first line.
func ParseHeader(line string) Header {
	h := Header{Line: line, CRC: -1}
	if m := yearRe.FindString(line); m != "" {
		h.Year, _ = strconv.Atoi(m)
	}
	if m := dayRe.FindStringSubmatch(line); m != nil {
		h.Day, _ = strconv.Atoi(m[1])
	}
	if m := crcRe.FindStringSubmatch(line); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil && n <= 0xFFFF {
			h.CRC = n
		}
	}
	return h
}

// Newer reports whether h is for a later day than o.
func (h Header) Newer(o Header) bool {
	if h.Year != o.Year {
		return h.Year > o.Year
	}
	return h.Day > o.Day
}

// lines splits a file into lines, without line ends and without the EOF
// character (^Z) and what follows it.
func lines(data []byte) []string {
	if i := bytes.IndexByte(data, 0x1A); i >= 0 {
		data = data[:i]
	}
	s := strings.ReplaceAll(string(data), "\r\n", "\n")
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// FirstLine is the first line of a file.
func FirstLine(data []byte) string {
	if l := lines(firstChunk(data)); len(l) > 0 {
		return strings.TrimRight(l[0], "\r")
	}
	return ""
}

func firstChunk(data []byte) []byte {
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		return data[:i+1]
	}
	return data
}

// CRC16 is the CRC-16 of FTS-0005 (polynomial 0x1021, starting at 0),
// which a nodelist's first line gives for the rest of the file.
func CRC16(data []byte) uint16 {
	var crc uint16
	for _, b := range data {
		crc ^= uint16(b) << 8
		for i := 0; i < 8; i++ {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

// ErrCRC is returned for a nodelist whose CRC does not match its header.
var ErrCRC = errors.New("nodelist: CRC does not match the header")

// CheckCRC checks a nodelist against the CRC in its first line: the
// CRC-16 of every line after it, each ended with CR LF, without the EOF
// character. A list whose header gives no CRC passes.
func CheckCRC(data []byte) error {
	ls := lines(data)
	if len(ls) == 0 {
		return errors.New("nodelist: empty file")
	}
	h := ParseHeader(ls[0])
	if h.CRC < 0 {
		return nil
	}
	var b bytes.Buffer
	for _, l := range ls[1:] {
		b.WriteString(strings.TrimRight(l, "\r"))
		b.WriteString("\r\n")
	}
	if got := CRC16(b.Bytes()); int(got) != h.CRC {
		return fmt.Errorf("%w (%05d, the header says %05d)", ErrCRC, got, h.CRC)
	}
	return nil
}

// ApplyDiff makes the next nodelist from a nodelist and a NODEDIFF
// (FTS-0005). The diff's first line must be the nodelist's first line;
// the rest are commands: "Ann" adds the next nn lines of the diff, "Cnn"
// copies nn lines of the old list, "Dnn" skips nn of them. The result,
// with CR LF line ends and an EOF character, is checked against its CRC.
func ApplyDiff(old, diff []byte) ([]byte, error) {
	ol, dl := lines(old), lines(diff)
	if len(ol) == 0 || len(dl) == 0 {
		return nil, errors.New("nodelist: empty nodelist or diff")
	}
	if strings.TrimRight(ol[0], "\r") != strings.TrimRight(dl[0], "\r") {
		return nil, errors.New("nodelist: the diff is not for this nodelist (first lines differ)")
	}
	var out bytes.Buffer
	pos := 0 // in old
	for i := 1; i < len(dl); i++ {
		cmd := strings.TrimSpace(dl[i])
		if cmd == "" {
			continue
		}
		n, err := strconv.Atoi(cmd[1:])
		if err != nil || n < 0 {
			return nil, fmt.Errorf("nodelist: diff line %d: bad command %q", i+1, cmd)
		}
		switch cmd[0] {
		case 'A', 'a':
			if i+n > len(dl)-1 {
				return nil, fmt.Errorf("nodelist: diff line %d: adds %d lines, has %d", i+1, n, len(dl)-1-i)
			}
			for j := 1; j <= n; j++ {
				out.WriteString(strings.TrimRight(dl[i+j], "\r") + "\r\n")
			}
			i += n
		case 'C', 'c':
			if pos+n > len(ol) {
				return nil, fmt.Errorf("nodelist: diff line %d: copies past the end of the nodelist", i+1)
			}
			for _, l := range ol[pos : pos+n] {
				out.WriteString(strings.TrimRight(l, "\r") + "\r\n")
			}
			pos += n
		case 'D', 'd':
			if pos+n > len(ol) {
				return nil, fmt.Errorf("nodelist: diff line %d: deletes past the end of the nodelist", i+1)
			}
			pos += n
		default:
			return nil, fmt.Errorf("nodelist: diff line %d: bad command %q", i+1, cmd)
		}
	}
	out.WriteByte(0x1A)
	if err := CheckCRC(out.Bytes()); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
