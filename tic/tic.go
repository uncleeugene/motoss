// Package tic reads and writes TIC files, the control files that travel
// with the files of a file echo (FSC-0087).
//
// A TIC is a list of "Keyword value" lines. Text is kept as the bytes it
// was written in (usually CP866): descriptions go into files.bbs and on to
// links unchanged.
package tic

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Tic is the content of a TIC file.
type Tic struct {
	Area     string
	AreaDesc string
	File     string
	// LFN is the long file name (Lfn or Fullname), if any.
	LFN      string
	Replaces string
	Desc     []string
	LDesc    []string
	// Size is the size of the file, -1 if the TIC does not give it.
	Size int64
	// CRC is the CRC-32 of the file; HasCRC tells whether the TIC gives it.
	CRC    uint32
	HasCRC bool
	Origin string
	From   string
	To     string
	// Created names the program that wrote the TIC.
	Created string
	Magic   string
	Pw      string
	// Path lists the systems the file passed through, oldest first: an
	// address, then a time ("2:5020/1 1764504000 Sun Nov 30 12:00:00 2026 UTC").
	Path []string
	// SeenBy lists the systems that have the file, one address each.
	SeenBy []string
	// Other holds the lines this package does not know ("Date ...",
	// "App ..."), kept as they are.
	Other []string
}

// Parse reads a TIC. It needs Area and File.
func Parse(data []byte) (*Tic, error) {
	t := &Tic{Size: -1}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r\n\x1a")
		trimmed := strings.TrimLeft(line, " \t")
		if trimmed == "" {
			continue
		}
		kw, val, _ := strings.Cut(trimmed, " ")
		if i := strings.IndexByte(kw, '\t'); i >= 0 {
			kw, val = kw[:i], kw[i+1:]+" "+val
		}
		val = strings.TrimSpace(val)
		switch strings.ToLower(kw) {
		case "area":
			t.Area = val
		case "areadesc":
			t.AreaDesc = val
		case "file":
			t.File = val
		case "lfn", "fullname":
			t.LFN = val
		case "replaces":
			t.Replaces = val
		case "desc":
			t.Desc = append(t.Desc, val)
		case "ldesc":
			t.LDesc = append(t.LDesc, val)
		case "size":
			n, err := strconv.ParseInt(val, 10, 64)
			if err != nil || n < 0 {
				return nil, fmt.Errorf("tic: bad Size %q", val)
			}
			t.Size = n
		case "crc":
			n, err := strconv.ParseUint(val, 16, 32)
			if err != nil {
				return nil, fmt.Errorf("tic: bad Crc %q", val)
			}
			t.CRC, t.HasCRC = uint32(n), true
		case "origin":
			t.Origin = val
		case "from":
			t.From = val
		case "to":
			t.To = val
		case "created":
			t.Created = val
		case "magic":
			t.Magic = val
		case "pw":
			t.Pw = val
		case "path":
			t.Path = append(t.Path, val)
		case "seenby":
			t.SeenBy = append(t.SeenBy, val)
		default:
			t.Other = append(t.Other, trimmed)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("tic: %w", err)
	}
	switch {
	case t.Area == "":
		return nil, errors.New("tic: no Area")
	case t.File == "":
		return nil, errors.New("tic: no File")
	case strings.ContainsAny(t.File, `/\:`) || t.File == "." || t.File == "..":
		return nil, fmt.Errorf("tic: File %q is not a plain file name", t.File)
	}
	return t, nil
}

// Bytes writes the TIC with CR LF line ends.
func (t *Tic) Bytes() []byte {
	var b bytes.Buffer
	put := func(kw, v string) {
		if v != "" {
			b.WriteString(kw + " " + v + "\r\n")
		}
	}
	put("Created", t.Created)
	put("Area", t.Area)
	put("Areadesc", t.AreaDesc)
	put("File", t.File)
	put("Lfn", t.LFN)
	put("Replaces", t.Replaces)
	for _, d := range t.Desc {
		put("Desc", d)
	}
	for _, d := range t.LDesc {
		b.WriteString("LDesc " + d + "\r\n") // empty lines keep paragraphs
	}
	if t.Size >= 0 {
		put("Size", strconv.FormatInt(t.Size, 10))
	}
	if t.HasCRC {
		put("Crc", fmt.Sprintf("%08X", t.CRC))
	}
	put("Magic", t.Magic)
	for _, o := range t.Other {
		b.WriteString(o + "\r\n")
	}
	put("Origin", t.Origin)
	put("From", t.From)
	put("To", t.To)
	for _, p := range t.Path {
		put("Path", p)
	}
	for _, s := range t.SeenBy {
		put("Seenby", s)
	}
	put("Pw", t.Pw)
	return b.Bytes()
}

// Description is the file's description: LDesc if the TIC has it, else
// Desc.
func (t *Tic) Description() []string {
	if len(t.LDesc) > 0 {
		return t.LDesc
	}
	return t.Desc
}

// PathAddr is the address at the start of a Path line.
func PathAddr(line string) string {
	a, _, _ := strings.Cut(strings.TrimSpace(line), " ")
	return a
}

// ToAddr is the address in a To line, which may carry a name before it
// ("Eugene Erokhin, 2:5083/85" or "2:5083/85").
func ToAddr(to string) string {
	f := strings.FieldsFunc(to, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' })
	if len(f) == 0 {
		return ""
	}
	return f[len(f)-1]
}
