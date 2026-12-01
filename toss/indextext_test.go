package toss

import (
	"testing"

	"golang.org/x/text/encoding/charmap"

	"github.com/uncleeugene/motoss/msgbase"
)

func TestIndexText(t *testing.T) {
	enc := func(s string) []byte {
		b, err := charmap.CodePage866.NewEncoder().Bytes([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	var text []byte
	for _, l := range [][]byte{
		[]byte("\x01MSGID: 2:5020/1 0badf00d"),
		enc("Пpивет, All!"),
		enc(" ИП> цитата"),
		[]byte("--- GoldED+"),
		enc(" * Origin: Где-то (2:5020/1)"),
		[]byte("SEEN-BY: 5020/1"),
		[]byte("\x01PATH: 5020/1"),
	} {
		text = append(append(text, l...), '\r')
	}
	m := &msgbase.Message{From: enc("Иван Петров"), To: []byte("All"), Subject: enc("HОВОСТИ"), Text: text}
	subject, from, to, body := IndexText("CP866")(m, "")
	if subject != "НОВОСТИ" || from != "Иван Петров" || to != "All" {
		t.Errorf("header: %q %q %q", subject, from, to)
	}
	want := "Привет, All!\n ИП> цитата\n--- GoldED+\n * Origin: Где-то (2:5020/1)\n"
	if body != want {
		t.Errorf("body:\n%q\nwant\n%q", body, want)
	}
	// The message's charset wins over the area's and the default.
	m2 := &msgbase.Message{Text: []byte("plain\r"), Charset: "LATIN-1", Subject: []byte{0xE9}}
	if s, _, _, _ := IndexText("CP866")(m2, "KOI8-R"); s != "é" {
		t.Errorf("charset precedence: %q", s)
	}
}
