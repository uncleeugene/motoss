package nodelist

import (
	"archive/zip"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uncleeugene/motoss/ftn"
)

// makeList builds a nodelist for a day with a correct CRC.
func makeList(day int, body ...string) []byte {
	var b strings.Builder
	for _, l := range body {
		b.WriteString(l + "\r\n")
	}
	crc := CRC16([]byte(b.String()))
	return []byte(fmt.Sprintf(";A FidoNet Nodelist for Friday, November 27, 2026 -- Day number %d : %05d\r\n", day, crc) + b.String() + "\x1a")
}

var body331 = []string{
	";S This is a test",
	"Zone,2,Europe,Somewhere,Zone_Coordinator,-Unpublished-,300,CM",
	"Region,50,Russia,Moscow,R50_Coordinator,-Unpublished-,300,CM",
	"Host,5020,Moscow_Net,Moscow,Net_Host,-Unpublished-,300,CM,IBN",
	",1042,Some_Station,Moscow,Sysop_One,-Unpublished-,300,CM,IBN:f1042.example.org",
	"Hub,100,The_Hub,Moscow,Hub_Sysop,-Unpublished-,300,CM",
	"Pvt,200,Private,Moscow,Private_Sysop,-Unpublished-,300",
	"Point,1,Points_Station,Moscow,Point_One,-Unpublished-,300",
	"Point,2,Second_Point,Moscow,Point_Two,-Unpublished-,300",
	"Down,300,Down_Station,Moscow,Down_Sysop,-Unpublished-,300",
	"Host,5083,Almaty,Almaty,Almaty_Host,-Unpublished-,300,CM",
	",85,Jazz_Station,Almaty,Eugene_Erokhin,-Unpublished-,300,CM,IBN",
}

func TestHeaderAndCRC(t *testing.T) {
	list := makeList(331, body331...)
	h := ParseHeader(FirstLine(list))
	if h.Year != 2026 || h.Day != 331 || h.CRC < 0 {
		t.Errorf("header %+v", h)
	}
	if err := CheckCRC(list); err != nil {
		t.Fatal(err)
	}
	broken := []byte(strings.Replace(string(list), "Jazz_Station", "Jazz_Statiom", 1))
	if err := CheckCRC(broken); !errors.Is(err, ErrCRC) {
		t.Errorf("damaged list: %v", err)
	}
	// LF line ends read the same.
	if err := CheckCRC([]byte(strings.ReplaceAll(string(list), "\r\n", "\n"))); err != nil {
		t.Errorf("LF line ends: %v", err)
	}
	if !ParseHeader(";A ... 2027 -- Day number 5").Newer(h) || h.Newer(ParseHeader(";A ... 2026 -- Day number 338")) {
		t.Error("Newer")
	}
}

func TestApplyDiff(t *testing.T) {
	old := makeList(331, body331...)
	newBody := append(append([]string(nil), body331[:4]...), body331[5:]...) // 5020/1042 is gone
	newBody = append(newBody, ",86,New_Station,Almaty,New_Sysop,-Unpublished-,300,CM")
	want := makeList(338, newBody...)

	diff := FirstLine(old) + "\r\n" +
		"D1\r\nA1\r\n" + FirstLine(want) + "\r\n" + // the header
		"C4\r\nD1\r\nC7\r\nA1\r\n" + newBody[len(newBody)-1] + "\r\n"
	got, err := ApplyDiff(old, []byte(diff))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("result:\n%q\nwant\n%q", got, want)
	}
	if _, err := ApplyDiff(want, []byte(diff)); err == nil {
		t.Error("a diff for another day applied")
	}
	bad := strings.Replace(diff, "C7", "C6", 1)
	if _, err := ApplyDiff(old, []byte(bad)); !errors.Is(err, ErrCRC) {
		t.Errorf("a wrong result passed: %v", err)
	}
	if _, err := ApplyDiff(old, []byte(FirstLine(old)+"\r\nC99\r\n")); err == nil {
		t.Error("copying past the end passed")
	}
}

func addrOf(s string) ftn.Addr {
	a, err := ftn.ParseAddr(s)
	if err != nil {
		panic(err)
	}
	return a
}

func TestParse(t *testing.T) {
	entries, bad := Parse(makeList(331, append(body331, "garbage line", ",x,bad,number,,,")...), ParseOptions{})
	if bad != 2 {
		t.Errorf("bad lines %d, want 2", bad)
	}
	got := map[string]Entry{}
	for _, e := range entries {
		got[e.Addr.String()] = e
	}
	check := func(addr, kind, status, hub string, region int) {
		t.Helper()
		e, ok := got[addr]
		if !ok {
			t.Errorf("%s missing", addr)
			return
		}
		h := ""
		if e.Hub.Zone != 0 {
			h = e.Hub.String()
		}
		if e.Kind != kind || e.Status != status || h != hub || e.Region != region {
			t.Errorf("%s: %s/%s hub %q region %d; want %s/%s hub %q region %d", addr, e.Kind, e.Status, h, e.Region, kind, status, hub, region)
		}
	}
	check("2:2/0", "zone", "", "", 0)
	check("2:50/0", "region", "", "", 50)
	check("2:5020/0", "host", "", "", 50)
	check("2:5020/1042", "node", "", "2:5020/0", 50)
	check("2:5020/100", "hub", "", "2:5020/0", 50)
	check("2:5020/200", "node", "pvt", "2:5020/100", 50)
	check("2:5020/200.1", "point", "", "2:5020/100", 50)
	check("2:5020/200.2", "point", "", "2:5020/100", 50)
	check("2:5020/300", "node", "down", "2:5020/100", 50)
	check("2:5083/85", "node", "", "2:5083/0", 50)
	if e := got["2:5083/85"]; e.Name != "Jazz Station" || e.Sysop != "Eugene Erokhin" || e.Speed != 300 || e.Flags != "CM,IBN" {
		t.Errorf("fields: %+v", e)
	}
	if e := got["2:5020/1042"]; e.Flags != "CM,IBN:f1042.example.org" {
		t.Errorf("flags %q", e.Flags)
	}
}

// A regional pointlist in the Boss format, without a Zone line.
func TestParseBossPointlist(t *testing.T) {
	list := makeList(331,
		";A R50 pointlist",
		"Boss,2:5020/1042",
		",1,Point_One,Moscow,\x8f\xa5\xe2\xe0,-Unpublished-,300,MO",
		"Point,2,Point_Two,Moscow,Ivan,-Unpublished-,300",
		"Boss,2:5083/85",
		",100,Laptop,Almaty,Uncle_Eugene,-Unpublished-,300")
	decode := func(s string) string { return strings.ReplaceAll(s, "\x8f\xa5\xe2\xe0", "Петр") }
	entries, bad := Parse(list, ParseOptions{Decode: decode})
	if bad != 0 || len(entries) != 3 {
		t.Fatalf("%d entries, %d bad", len(entries), bad)
	}
	if e := entries[0]; e.Addr.String() != "2:5020/1042.1" || e.Kind != "point" || e.Sysop != "Петр" || e.Hub.Zone != 0 {
		t.Errorf("first point: %+v", e)
	}
	if e := entries[2]; e.Addr.String() != "2:5083/85.100" || e.Sysop != "Uncle Eugene" {
		t.Errorf("last point: %+v", e)
	}
}

func TestParseSegmentNeedsZone(t *testing.T) {
	seg := makeList(331, "Host,5083,Almaty,Almaty,Host,-Unpublished-,300", ",85,Jazz,Almaty,Eugene,-Unpublished-,300")
	if entries, bad := Parse(seg, ParseOptions{}); len(entries) != 0 || bad != 2 {
		t.Errorf("without a zone: %d entries, %d bad", len(entries), bad)
	}
	if entries, _ := Parse(seg, ParseOptions{Zone: 2}); len(entries) != 2 || entries[1].Addr.String() != "2:5083/85" {
		t.Errorf("with zone 2: %+v", entries)
	}
}

func writeZip(t *testing.T, path string, files map[string][]byte) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, data := range files {
		w, _ := zw.Create(name)
		w.Write(data)
	}
	zw.Close()
	f.Close()
}

func TestFind(t *testing.T) {
	dir := t.TempDir()
	writeZip(t, filepath.Join(dir, "NODELIST.Z31"), map[string][]byte{"NODELIST.331": makeList(331, body331...)})
	writeZip(t, filepath.Join(dir, "weekly.zip"), map[string][]byte{"nodelist.338": makeList(338, body331...), "readme.txt": []byte("x")})
	os.WriteFile(filepath.Join(dir, "nodelist.324"), makeList(324, body331...), 0o644)
	os.WriteFile(filepath.Join(dir, "NODELIST.A45"), []byte("ARC archive"), 0o644)
	os.WriteFile(filepath.Join(dir, "other.txt"), []byte("x"), 0o644)

	found, warnings, err := Find(dir, "nodelist")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range found {
		got = append(got, fmt.Sprintf("%s=%d", c, c.Header.Day))
	}
	if strings.Join(got, " ") != "NODELIST.Z31:NODELIST.331=331 nodelist.324=324 weekly.zip:nodelist.338=338" {
		t.Errorf("found %q", got)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "NODELIST.A45") {
		t.Errorf("warnings %q", warnings)
	}
	data, err := found[2].Read()
	if err != nil || CheckCRC(data) != nil {
		t.Errorf("reading from the archive: %v", err)
	}

	// A prefix: only the files named like it, and an archive's single
	// numbered member whatever its name.
	writeZip(t, filepath.Join(dir, "nodelisz.z45"), map[string][]byte{"NODELIST.345": makeList(345, body331...)})
	found, _, _ = Find(filepath.Join(dir, "nodelisz"), "nodelist")
	if len(found) != 1 || found[0].Header.Day != 345 {
		t.Errorf("prefix: %+v", found)
	}
	if found, _, err := Find(filepath.Join(dir, "missing", "x"), "nodelist"); err != nil || len(found) != 0 {
		t.Errorf("missing directory: %v %v", found, err)
	}
}

func TestIndex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nodelist.sqlite")
	x, err := OpenIndex(path)
	if err != nil {
		t.Fatal(err)
	}
	nl := makeList(331, body331...)
	pl := makeList(331, ";A points", "Boss,2:5020/1042", ",7,P,City,Point_Seven,-Unpublished-,300")
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	bad, err := x.Replace([]List{
		{ListInfo: ListInfo{Name: "NODELIST", File: "NODELIST.331", Header: ParseHeader(FirstLine(nl))}, Data: nl},
		{ListInfo: ListInfo{Name: "R50PNT", File: "R50PNT.331", Header: ParseHeader(FirstLine(pl))}, Data: pl},
	}, now)
	if err != nil || bad["NODELIST"] != 0 {
		t.Fatal(bad, err)
	}
	x.Close()

	x, err = OpenIndex(path)
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	lists, _ := x.Lists()
	if len(lists) != 2 || lists[0].Name != "NODELIST" || lists[0].Header.Day != 331 || lists[0].Entries != 12-1 || !lists[0].UpdatedAt.Equal(now) {
		t.Errorf("lists %+v", lists)
	}
	e, err := x.Lookup(addrOf("2:5083/85"))
	if err != nil || e == nil || e.Sysop != "Eugene Erokhin" || e.Hub.String() != "2:5083/0" {
		t.Fatalf("lookup: %+v %v", e, err)
	}
	if e, _ := x.Lookup(addrOf("2:5083/99")); e != nil {
		t.Error("an address not in the list was found")
	}
	if found, _ := x.FindSysop("erokh", 10); len(found) != 1 || found[0].Addr.String() != "2:5083/85" {
		t.Errorf("sysop search: %+v", found)
	}
	for addr, want := range map[string]string{
		"2:5020/200":    "2:5020/100", // a node behind a hub
		"2:5020/1042":   "2:5020/0",   // a node without a hub: its host
		"2:5020/100":    "2:5020/100", // a hub itself
		"2:5020/200.1":  "2:5020/100", // a point: its boss's hub
		"2:5020/1042.7": "2:5020/0",   // a point from the pointlist
	} {
		h, ok, err := x.RouteHub(addrOf(addr))
		if err != nil || !ok || h.String() != want {
			t.Errorf("hub of %s: %s %v %v, want %s", addr, h, ok, err, want)
		}
	}
	if _, ok, _ := x.RouteHub(addrOf("1:229/426")); ok {
		t.Error("hub of a node not in the list")
	}

	// Another kind of SQLite file is refused.
	other := filepath.Join(t.TempDir(), "other.sqlite")
	o, _ := OpenIndex(other)
	o.db.Exec("PRAGMA application_id = 1")
	o.Close()
	if _, err := OpenIndex(other); err == nil {
		t.Error("a file of another program was opened")
	}
}

// diffFor makes a NODEDIFF from old to a list that adds one node at the
// end.
func diffFor(old []byte, day int, add string) (diff, result []byte) {
	ls := lines(old)
	body := append([]string(nil), ls[1:]...)
	body = append(body, add)
	result = makeList(day, body...)
	diff = []byte(FirstLine(old) + "\r\nD1\r\nA1\r\n" + FirstLine(result) + fmt.Sprintf("\r\nC%d\r\nA1\r\n%s\r\n", len(ls)-1, add))
	return diff, result
}

func TestUpdate(t *testing.T) {
	root := t.TempDir()
	full := filepath.Join(root, "fechoes", "nodelist")
	diffs := filepath.Join(root, "fechoes", "nodediff")
	nl := filepath.Join(root, "nodelist")
	os.MkdirAll(full, 0o755)
	os.MkdirAll(diffs, 0o755)
	os.MkdirAll(nl, 0o755)
	os.WriteFile(filepath.Join(nl, "NODELIST.324"), makeList(324, body331...), 0o644)

	l331 := makeList(331, body331...)
	writeZip(t, filepath.Join(full, "NODELIST.Z31"), map[string][]byte{"NODELIST.331": l331})
	d338, l338 := diffFor(l331, 338, ",87,Third,Almaty,Third_Sysop,-Unpublished-,300")
	d345, l345 := diffFor(l338, 345, ",88,Fourth,Almaty,Fourth_Sysop,-Unpublished-,300")
	os.WriteFile(filepath.Join(diffs, "NODEDIFF.338"), d338, 0o644)
	writeZip(t, filepath.Join(diffs, "NODEDIFF.Z45"), map[string][]byte{"NODEDIFF.345": d345})
	// A damaged diff for day 345: skipped, the good one is used.
	os.WriteFile(filepath.Join(diffs, "BROKEN.345"), []byte(strings.Replace(string(d345), "Fourth_Sysop", "Wrong", 1)), 0o644)

	src := Source{Name: "NODELIST", FullUpdate: full, DiffUpdate: diffs}
	cur, changed, warnings, err := Update(nl, src)
	if err != nil {
		t.Fatal(err)
	}
	if !changed || cur.Header.Day != 345 || filepath.Base(cur.Path) != "NODELIST.345" {
		t.Fatalf("current %+v, changed %v", cur, changed)
	}
	if data, _ := os.ReadFile(cur.Path); string(data) != string(l345) {
		t.Error("the result is not the day 345 list")
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "BROKEN.345") {
		t.Errorf("warnings %q", warnings)
	}
	if left, _ := os.ReadDir(nl); len(left) != 1 {
		t.Errorf("older copies kept: %d files", len(left))
	}

	// Nothing new: no change.
	if _, changed, _, err := Update(nl, src); err != nil || changed {
		t.Errorf("second run: changed %v, %v", changed, err)
	}
	// An older full list does not replace a newer current one.
	os.WriteFile(filepath.Join(full, "NODELIST.338"), l338, 0o644)
	if cur, changed, _, _ := Update(nl, src); changed || cur.Header.Day != 345 {
		t.Errorf("older full list used: day %d", cur.Header.Day)
	}
}

// A pointlist whose header gives no day is updated by the time of its
// files.
func TestUpdateWithoutDayNumbers(t *testing.T) {
	root := t.TempDir()
	full := filepath.Join(root, "r50pnt")
	nl := filepath.Join(root, "nodelist")
	os.MkdirAll(full, 0o755)
	mk := func(point string) []byte {
		return []byte(";A Region 50 pointlist\r\nBoss,2:5020/1042\r\n," + point + ",P,City,S,-Unpublished-,300\r\n")
	}
	week1 := filepath.Join(full, "r50pnt.001")
	os.WriteFile(week1, mk("1"), 0o644)
	old := time.Now().Add(-7 * 24 * time.Hour)
	os.Chtimes(week1, old, old)
	src := Source{Name: "r50pnt", FullUpdate: full}
	if _, changed, _, err := Update(nl, src); err != nil || !changed {
		t.Fatalf("first: %v %v", changed, err)
	}
	if _, changed, _, _ := Update(nl, src); changed {
		t.Error("the same list taken again")
	}
	week2 := filepath.Join(full, "r50pnt.002")
	os.WriteFile(week2, mk("2"), 0o644)
	os.Chtimes(week2, time.Now().Add(time.Hour), time.Now().Add(time.Hour))
	cur, changed, _, err := Update(nl, src)
	if err != nil || !changed {
		t.Fatalf("newer file not taken: %v", err)
	}
	if data, _ := cur.Read(); !strings.Contains(string(data), ",2,P") {
		t.Errorf("current: %q", data)
	}
}
