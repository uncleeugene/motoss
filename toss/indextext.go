package toss

import (
	"bytes"
	"strings"
	"unicode"

	"github.com/uncleeugene/motoss/msgbase"
	"github.com/uncleeugene/motoss/msgtext"
)

// IndexTextVersion names the way IndexText makes text. Change it whenever
// that changes: bases indexed the old way are then indexed again, since a
// message can only be taken out of the index with its exact text.
const IndexTextVersion = "1"

// IndexText makes the text of the full-text index (message base spec,
// Section 5.6) for the message base: subject, names and body decoded to
// UTF-8 with the message's charset, else the area's, else defaultCharset;
// the body without kludge, SEEN-BY and PATH lines, with its tearline and
// origin. In words with Cyrillic letters the Latin look-alikes H and p
// become Н and р, so that a word is found however it was typed.
func IndexText(defaultCharset string) msgbase.IndexText {
	return func(m *msgbase.Message, areaCharset string) (subject, from, to, body string) {
		cs := m.Charset
		if cs == "" {
			cs = areaCharset
		}
		if cs == "" {
			cs = defaultCharset
		}
		dec := decoder(cs)
		var b strings.Builder
		for _, l := range msgtext.Parse(m.Text).Lines {
			if l.Kind != msgtext.Body && l.Kind != msgtext.Tearline && l.Kind != msgtext.Origin {
				continue
			}
			b.WriteString(dec(string(bytes.TrimPrefix(l.Raw, []byte{'\n'}))))
			b.WriteByte('\n')
		}
		return lookAlikes(dec(string(m.Subject))), lookAlikes(dec(string(m.From))),
			lookAlikes(dec(string(m.To))), lookAlikes(b.String())
	}
}

// lookAlikes turns the Latin H and p into Cyrillic Н and р in words that
// contain Cyrillic letters (spec Section 2).
func lookAlikes(s string) string {
	if !strings.ContainsAny(s, "Hp") {
		return s
	}
	r := []rune(s)
	start := -1
	fix := func(end int) {
		cyr := false
		for _, c := range r[start:end] {
			if unicode.Is(unicode.Cyrillic, c) {
				cyr = true
				break
			}
		}
		if !cyr {
			return
		}
		for i := start; i < end; i++ {
			switch r[i] {
			case 'H':
				r[i] = 'Н'
			case 'p':
				r[i] = 'р'
			}
		}
	}
	for i, c := range r {
		if unicode.IsLetter(c) {
			if start < 0 {
				start = i
			}
		} else if start >= 0 {
			fix(i)
			start = -1
		}
	}
	if start >= 0 {
		fix(len(r))
	}
	return string(r)
}
