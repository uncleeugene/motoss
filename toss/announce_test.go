package toss

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newAnnounceEnv(t *testing.T) *env {
	e := newFileEnv(t)
	e.cfg.FileAnnounce = &FileAnnounce{Area: "85.talks", Exclude: []string{"pass.*"}, From: "Filefix Robot",
		ShowFrom: true, ShowOrigin: true, Spool: filepath.Join(e.dir, "announce.jsonl")}
	e.cfg.Areas[2].Charset = "CP866" // 85.talks
	e.rebuild()
	return e
}

func TestAnnounce(t *testing.T) {
	e := newAnnounceEnv(t)
	cp866 := "\x8d\xae\xa4\xab\xa8\xe1\xe2" // Нодлист
	e.dropFile("NODEDIFF", "nodediff.z48", "diff 48", "2:5083/444", "TICPW", "LDesc "+cp866+"\r\nLDesc zone 2\r\n")
	e.dropFile("PASS.FILES", "tool.zip", "tool", "2:5083/444", "TICPW")
	// The full pass announces right after tossing.
	if st := e.run(); st.Announced != 1 {
		t.Errorf("announced %d files, want 1", st.Announced)
	}
	msgs := e.messages("85.talks")
	if len(msgs) != 1 {
		t.Fatalf("%d announcements", len(msgs))
	}
	m := msgs[0]
	if string(m.Subject) != "New files" || string(m.From) != "Filefix Robot" || string(m.To) != "All" {
		t.Errorf("header: %q from %q to %q", m.Subject, m.From, m.To)
	}
	text := string(m.Text)
	for _, want := range []string{"New files at 2:5083/85", "NODEDIFF", "nodediff.z48", "7  " + cp866, "zone 2", "From 2:5083/444", "Origin 2:5020/1", "1 file, 7 bytes"} {
		if !strings.Contains(text, want) {
			t.Errorf("announcement lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "tool.zip") {
		t.Error("a file of an excluded area was announced")
	}
	if _, err := os.Stat(e.cfg.FileAnnounce.Spool); !os.IsNotExist(err) {
		t.Error("the spool was not emptied")
	}

	// A hatched file; nothing new posts nothing.
	src := filepath.Join(e.dir, "mine.zip")
	os.WriteFile(src, []byte("mine"), 0o644)
	if err := e.ts.Hatch(Hatch{File: src, Area: "NODEDIFF", Desc: []string{"My file"}}, &Stats{}); err != nil {
		t.Fatal(err)
	}
	st := &Stats{}
	if err := e.ts.Announce(st); err != nil || st.Announced != 1 {
		t.Fatalf("announce: %d, %v", st.Announced, err)
	}
	if err := e.ts.Announce(st); err != nil || st.Announced != 1 {
		t.Fatalf("announce with an empty spool: %d, %v", st.Announced, err)
	}
	msgs = e.messages("85.talks")
	if len(msgs) != 2 || !strings.Contains(string(msgs[1].Text), "Hatched here") || !strings.Contains(string(msgs[1].Text), "My file") {
		t.Errorf("hatched announcement:\n%s", msgs[len(msgs)-1].Text)
	}
}

func TestAnnouncementParts(t *testing.T) {
	e := newAnnounceEnv(t)
	var files []announced
	for i := 0; i < 300; i++ {
		files = append(files, announced{Area: "NODEDIFF", File: fmt.Sprintf("file%03d.zip", i), Size: 100,
			Desc: []string{strings.Repeat("x", 60)}})
	}
	files = append(files, announced{Area: "A.FIRST", File: "a_very_long_file_name.tar.gz", Size: 1})
	parts := e.ts.announcement(files)
	if len(parts) < 2 {
		t.Fatalf("%d parts", len(parts))
	}
	all := strings.Join(parts, "")
	for i, p := range parts {
		if len(p) > maxAnnounce+200 {
			t.Errorf("part %d has %d bytes", i, len(p))
		}
		if !strings.HasPrefix(p, "New files at") || (i > 0 && !strings.Contains(p, "\n NODEDIFF\n")) {
			t.Errorf("part %d does not start with the header and its area:\n%.200s", i, p)
		}
	}
	if !strings.Contains(all, " a_very_long_file_name.tar.gz\n") || !strings.Contains(all, "file299.zip") ||
		strings.Index(all, "A.FIRST") > strings.Index(all, "NODEDIFF") || !strings.HasSuffix(all, "301 files, 30001 bytes.\n") {
		t.Errorf("content wrong")
	}
}
