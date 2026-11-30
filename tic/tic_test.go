package tic

import (
	"reflect"
	"strings"
	"testing"
)

// As sent by htick for a NODEDIFF.
const sample = "Area NODEDIFF\r\n" +
	"Areadesc Nodelist differences\r\n" +
	"Origin 2:2/0\r\n" +
	"From 2:5020/1042\r\n" +
	"To Eugene Erokhin, 2:5083/85\r\n" +
	"File nodediff.z48\r\n" +
	"Fullname nodediff.z48\r\n" +
	"Replaces nodediff.z*\r\n" +
	"Desc Nodediff for day 48\r\n" +
	"LDesc Weekly nodediff\r\n" +
	"LDesc   for zone 2\r\n" +
	"Size 12345\r\n" +
	"Crc 0a1B2c3D\r\n" +
	"Date 1764504000\r\n" +
	"Created by htick/lnx 1.9.0-cur 2026-01-01\r\n" +
	"Path 2:2/0 1764500000 Sun Nov 30 10:53:20 2026 UTC\r\n" +
	"Path 2:5020/1042 1764504000 Sun Nov 30 12:00:00 2026 UTC\r\n" +
	"Seenby 2:5020/1042\r\n" +
	"Seenby 2:5083/85\r\n" +
	"Pw SECRET\r\n"

func TestParse(t *testing.T) {
	tk, err := Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	want := &Tic{
		Area: "NODEDIFF", AreaDesc: "Nodelist differences", File: "nodediff.z48", LFN: "nodediff.z48",
		Replaces: "nodediff.z*", Desc: []string{"Nodediff for day 48"}, LDesc: []string{"Weekly nodediff", "for zone 2"},
		Size: 12345, CRC: 0x0A1B2C3D, HasCRC: true, Origin: "2:2/0", From: "2:5020/1042", To: "Eugene Erokhin, 2:5083/85",
		Created: "by htick/lnx 1.9.0-cur 2026-01-01",
		Path:    []string{"2:2/0 1764500000 Sun Nov 30 10:53:20 2026 UTC", "2:5020/1042 1764504000 Sun Nov 30 12:00:00 2026 UTC"},
		SeenBy:  []string{"2:5020/1042", "2:5083/85"}, Pw: "SECRET", Other: []string{"Date 1764504000"},
	}
	if !reflect.DeepEqual(tk, want) {
		t.Errorf("got  %+v\nwant %+v", tk, want)
	}
	if ToAddr(tk.To) != "2:5083/85" || PathAddr(tk.Path[1]) != "2:5020/1042" {
		t.Errorf("ToAddr %q, PathAddr %q", ToAddr(tk.To), PathAddr(tk.Path[1]))
	}
	if d := tk.Description(); len(d) != 2 {
		t.Errorf("Description = %q, want the LDesc lines", d)
	}
}

func TestRoundTrip(t *testing.T) {
	tk, err := Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	again, err := Parse(tk.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(tk, again) {
		t.Errorf("round trip changed the TIC:\n%+v\n%+v", tk, again)
	}
	if !strings.Contains(string(tk.Bytes()), "Crc 0A1B2C3D\r\n") {
		t.Errorf("Crc not written as 8 upper-case hex digits:\n%s", tk.Bytes())
	}
}

func TestParseRejects(t *testing.T) {
	for name, text := range map[string]string{
		"no area":   "File a.zip\r\n",
		"no file":   "Area X\r\n",
		"path":      "Area X\r\nFile ../etc/passwd\r\n",
		"backslash": "Area X\r\nFile ..\\boot.ini\r\n",
		"bad crc":   "Area X\r\nFile a.zip\r\nCrc zz\r\n",
		"bad size":  "Area X\r\nFile a.zip\r\nSize -1\r\n",
	} {
		if _, err := Parse([]byte(text)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestMinimal(t *testing.T) {
	tk, err := Parse([]byte("area x\nfile A.ZIP\n"))
	if err != nil {
		t.Fatal(err)
	}
	if tk.Size != -1 || tk.HasCRC {
		t.Errorf("Size %d, HasCRC %v; want -1, false", tk.Size, tk.HasCRC)
	}
}
