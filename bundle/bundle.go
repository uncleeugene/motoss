// Package bundle handles ArcMail bundles: archives of packets exchanged
// between FTN systems, named "<base>.<day><n>" (0000ffac.fr0).
//
// ZIP bundles are read and written natively. Other archivers (ARJ, RAR,
// LHA, ...) are recognised by their signature and can be unpacked with an
// external command, as in hpt's configuration.
package bundle

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Archive formats recognised by their signature.
const (
	FormatUnknown = "unknown"
	FormatZIP     = "zip"
	FormatARJ     = "arj"
	FormatRAR     = "rar"
	FormatLHA     = "lha"
	Format7Z      = "7z"
	FormatGZIP    = "gzip"
)

var days = []string{"su", "mo", "tu", "we", "th", "fr", "sa"} // index = time.Weekday

// Counters are the last character of a bundle extension, in order of use.
const Counters = "0123456789abcdefghijklmnopqrstuvwxyz"

// IsBundleName reports whether name looks like an ArcMail bundle: any base
// name and an extension of a day abbreviation (mo, tu, we, th, fr, sa, su)
// and one digit or letter, in any case.
func IsBundleName(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	base := strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
	if len(ext) != 4 || base == "" {
		return false
	}
	day, c := ext[1:3], ext[3]
	ok := false
	for _, d := range days {
		ok = ok || d == day
	}
	return ok && strings.IndexByte(Counters, c) >= 0
}

// Detect identifies the archive format from the first bytes of a file.
func Detect(r io.Reader) (string, error) {
	var b [8]byte
	n, err := io.ReadFull(r, b[:])
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return "", err
	}
	h := b[:n]
	switch {
	case bytes.HasPrefix(h, []byte("PK\x03\x04")), bytes.HasPrefix(h, []byte("PK\x05\x06")):
		return FormatZIP, nil
	case bytes.HasPrefix(h, []byte{0x60, 0xEA}):
		return FormatARJ, nil
	case bytes.HasPrefix(h, []byte("Rar!")):
		return FormatRAR, nil
	case n >= 7 && h[2] == '-' && h[3] == 'l' && (h[4] == 'h' || h[4] == 'z') && h[6] == '-':
		return FormatLHA, nil
	case bytes.HasPrefix(h, []byte("7z\xBC\xAF\x27\x1C")):
		return Format7Z, nil
	case bytes.HasPrefix(h, []byte{0x1F, 0x8B}):
		return FormatGZIP, nil
	}
	return FormatUnknown, nil
}

// DetectFile identifies the archive format of a file.
func DetectFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return Detect(f)
}

// UnsupportedError is returned for an archive format no unpacker handles.
type UnsupportedError struct{ Format string }

func (e *UnsupportedError) Error() string {
	return fmt.Sprintf("bundle: no unpacker for %s archives", e.Format)
}
