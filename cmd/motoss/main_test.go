package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uncleeugene/motoss/squish/squishtest"

	"github.com/uncleeugene/motoss/msgbase/sqlitebase"
)

// setup writes a configuration whose paths are all under a temporary
// directory and returns its path and the directory.
func setup(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	cfg := strings.ReplaceAll(`
system:
  name: Test Station
  addresses: ["2:5083/85"]
paths:
  secure_inbound: DIR/in
  insecure_inbound: DIR/in/unprotected
  temp_inbound: DIR/in/temp
  outbound: DIR/out/outbound
  temp_outbound: DIR/out/temp
  message_base: DIR/msgbase.sqlite
special_areas: {netmail: NETMAIL, bad: BAD, dupe: DUPE}
links:
  - address: 2:5083/444
    password: secret
areas:
  - tag: RU.HOME
    links: [2:5083/444]
`, "DIR", dir)
	path := filepath.Join(dir, "motoss.yaml")
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	return path, dir
}

func runCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	app := newApp()
	var out bytes.Buffer
	app.Writer, app.ErrWriter = &out, &out
	err := app.Run(append([]string{"motoss"}, args...))
	return out.String(), err
}

// stepLines returns the step names in the order their summary lines were
// logged.
func stepLines(out string) []string {
	var got []string
	for _, l := range strings.Split(out, "\n") {
		for _, s := range []string{"toss:", "scan:", "purge:"} {
			if strings.Contains(l, " "+s+" ") {
				got = append(got, strings.TrimSuffix(s, ":"))
			}
		}
	}
	return got
}

func TestStepsRunInGivenOrder(t *testing.T) {
	cfg, _ := setup(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"toss", "-c", cfg}, "toss"},
		{[]string{"toss", "-c", cfg, "scan"}, "toss scan"},
		{[]string{"scan", "-c", cfg, "purge", "toss"}, "scan purge toss"},
		{[]string{"-c", cfg, "purge", "SCAN"}, "purge scan"}, // -c given to motoss itself
		{[]string{"pack", "-c", cfg}, ""},
	} {
		out, err := runCLI(t, tc.args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", tc.args, err, out)
		}
		if got := strings.Join(stepLines(out), " "); got != tc.want {
			t.Errorf("%v ran %q, want %q\n%s", tc.args, got, tc.want, out)
		}
	}
}

func TestUnknownStepRunsNothing(t *testing.T) {
	cfg, dir := setup(t)
	_, err := runCLI(t, "toss", "-c", cfg, "scna")
	if err == nil || !strings.Contains(err.Error(), `unknown step "scna"`) {
		t.Fatalf("err = %v", err)
	}
	if _, err := runCLI(t, "toss", "scan", "-c", cfg); err == nil || !strings.Contains(err.Error(), "give flags first") {
		t.Errorf("a flag after the steps: err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "msgbase.sqlite")); !os.IsNotExist(err) {
		t.Errorf("the message base was opened before the steps were checked")
	}
}

func TestEveryRunEndsWithPack(t *testing.T) {
	cfg, dir := setup(t)
	temp := filepath.Join(dir, "out", "temp")
	if err := os.MkdirAll(temp, 0o755); err != nil {
		t.Fatal(err)
	}
	// A packet a previous run left for a link that was busy.
	queued := filepath.Join(temp, "2.5083.444.0_e_normal_0123456789abcdef.pkt")
	if err := os.WriteFile(queued, make([]byte, 60), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := runCLI(t, "purge", "-c", cfg); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(queued); !os.IsNotExist(err) {
		t.Errorf("the queued packet was not packed: %v", err)
	}
	flo, err := filepath.Glob(filepath.Join(dir, "out", "outbound", "*.flo"))
	if err != nil || len(flo) != 1 {
		t.Errorf("flow files: %v, %v", flo, err)
	}
}

func TestSecondRunWaitsForTheFirst(t *testing.T) {
	cfg, dir := setup(t)
	lockPath := filepath.Join(dir, "msgbase.sqlite.lock")
	held, err := acquireLock(lockPath, 0, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Gives up when the first run does not finish in time.
	out, err := runCLI(t, "toss", "-c", cfg, "--wait", "300ms")
	if err == nil || !strings.Contains(err.Error(), "another motoss run (pid ") {
		t.Fatalf("err = %v\n%s", err, out)
	}

	// Goes ahead once it does.
	go func() {
		time.Sleep(300 * time.Millisecond)
		held.release()
	}()
	out, err = runCLI(t, "toss", "-c", cfg, "--wait", "10s")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "is working; waiting up to 10s") || !strings.Contains(out, " toss: ") {
		t.Errorf("output:\n%s", out)
	}

	// And releases the lock when done.
	again, err := acquireLock(lockPath, 0, nil)
	if err != nil {
		t.Fatalf("the lock was kept: %v", err)
	}
	again.release()
}

func TestImportSquish(t *testing.T) {
	cfg, dir := setup(t)
	day := time.Date(2026, 11, 1, 12, 0, 0, 0, time.Local)
	sq := squishtest.Write(t, []squishtest.Msg{
		{UID: 1, From: "Alice", MsgID: "2:5020/1 1", Arrived: day},
		{UID: 2, From: "Bob", MsgID: "2:5020/1 2", Arrived: day.Add(time.Hour)},
	}, 1)
	out, err := runCLI(t, "import-squish", "-c", cfg, "--area", "RU.HOME="+sq, "--area", "NO.SUCH="+sq, "--reader", "Sysop")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{"RU.HOME: imported 2 messages, 1 read by Sysop", "NO.SUCH: skipped: not an area of", "import-squish: 2 messages imported"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "msgbase.sqlite")); err != nil {
		t.Error(err)
	}
	if _, err := runCLI(t, "import-squish", "-c", cfg, "--area", "RU.HOME"); err == nil {
		t.Error("--area without a path was accepted")
	}
}

func TestPostAndStatsFile(t *testing.T) {
	cfg, dir := setup(t)
	data, _ := os.ReadFile(cfg)
	conf := strings.Replace(string(data), "  message_base:", "  stats_file: "+filepath.Join(dir, "stats.jsonl")+"\n  message_base:", 1)
	conf = strings.Replace(conf, "  name: Test Station", "  name: Test Station\n  sysop: Test Sysop", 1)
	os.WriteFile(cfg, []byte(conf), 0o600)
	text := filepath.Join(dir, "report.txt")
	os.WriteFile(text, []byte("Traffic report\n"), 0o644)

	out, err := runCLI(t, "post", "-c", cfg, "-a", "ru.home", "-s", "Tosser statistics", text)
	if err != nil || !strings.Contains(out, `posted "Tosser statistics" to RU.HOME from Test Sysop`) {
		t.Fatalf("%v\n%s", err, out)
	}
	if out, err := runCLI(t, "scan", "-c", cfg); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	lines, _ := os.ReadFile(filepath.Join(dir, "stats.jsonl"))
	var steps []string
	for _, l := range strings.Split(strings.TrimSpace(string(lines)), "\n") {
		var rec struct {
			Step     string `json:"step"`
			Exported int    `json:"exported"`
			Areas    map[string]struct {
				Local int `json:"local"`
			} `json:"areas"`
		}
		if err := json.Unmarshal([]byte(l), &rec); err != nil {
			t.Fatalf("%q: %v", l, err)
		}
		steps = append(steps, rec.Step)
		if rec.Step == "scan" && (rec.Exported != 1 || rec.Areas["RU.HOME"].Local+rec.Areas["ru.home"].Local != 1) {
			t.Errorf("scan record %s", l)
		}
	}
	// Steps that did nothing (the post itself is not a step) leave no record.
	if got := strings.Join(steps, " "); got != "scan pack" {
		t.Errorf("records for %q\n%s", got, lines)
	}
	if _, err := runCLI(t, "post", "-c", cfg, "-a", "ru.home", filepath.Join(dir, "missing.txt")); err == nil {
		t.Error("a missing file was posted")
	}
}

func TestSearchIndexSetting(t *testing.T) {
	path, dir := setup(t)
	base := filepath.Join(dir, "msgbase.sqlite")
	hasFTS := func() bool {
		b, err := sqlitebase.Open(base, sqlitebase.Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer b.Close()
		return b.HasFTS()
	}
	if _, err := runCLI(t, "scan", "-c", path); err != nil {
		t.Fatal(err)
	}
	if hasFTS() {
		t.Fatal("index without search_index")
	}
	if _, err := runCLI(t, "reindex", "-c", path); err == nil || !strings.Contains(err.Error(), "search_index is off") {
		t.Errorf("reindex with the index off: %v", err)
	}

	cfg, _ := os.ReadFile(path)
	os.WriteFile(path, append(cfg, []byte("search_index: true\n")...), 0o600)
	if _, err := runCLI(t, "scan", "-c", path); err != nil {
		t.Fatal(err)
	}
	if !hasFTS() {
		t.Fatal("search_index: true built no index")
	}
	if out, err := runCLI(t, "reindex", "-c", path); err != nil || !strings.Contains(out, "search index built again") {
		t.Errorf("reindex: %v\n%s", err, out)
	}

	os.WriteFile(path, cfg, 0o600)
	out, err := runCLI(t, "scan", "-c", path)
	if err != nil {
		t.Fatal(err)
	}
	if hasFTS() || !strings.Contains(out, "search index removed") {
		t.Errorf("index left after turning it off:\n%s", out)
	}
}

// runJSON runs motoss with --json and returns the report (standard
// output) and the log (standard error) apart.
func runJSON(t *testing.T, args ...string) (runReport, string, error) {
	t.Helper()
	app := newApp()
	var out, logs bytes.Buffer
	app.Writer, app.ErrWriter = &out, &logs
	err := app.Run(append([]string{"motoss"}, args...))
	var rep runReport
	if jerr := json.Unmarshal(out.Bytes(), &rep); jerr != nil {
		t.Fatalf("standard output is not a report: %v\n%s", jerr, out.String())
	}
	return rep, logs.String(), err
}

func TestJSONReport(t *testing.T) {
	cfg, dir := setup(t)
	data, _ := os.ReadFile(cfg)
	os.WriteFile(cfg, []byte(strings.Replace(string(data), "  name: Test Station", "  name: Test Station\n  sysop: Test Sysop", 1)), 0o600)
	text := filepath.Join(dir, "note.txt")
	os.WriteFile(text, []byte("Hello\n"), 0o644)
	if _, err := runCLI(t, "post", "-c", cfg, "-a", "ru.home", "-s", "Note", text); err != nil {
		t.Fatal(err)
	}

	rep, logs, err := runJSON(t, "scan", "--json", "-c", cfg)
	if err != nil {
		t.Fatalf("%v\n%s", err, logs)
	}
	if !rep.OK || rep.Error != "" || rep.Version != Version || rep.Finished.Before(rep.Started) {
		t.Errorf("report: %+v", rep)
	}
	if len(rep.Steps) != 2 || rep.Steps[0].Step != "scan" || rep.Steps[1].Step != "pack" {
		t.Fatalf("steps: %+v", rep.Steps)
	}
	if rep.Steps[0].Exported != 1 || rep.Steps[0].Areas["RU.HOME"] == nil {
		t.Errorf("scan step: %+v", rep.Steps[0].Stats)
	}
	if !strings.Contains(logs, "scan: exported 1 ") {
		t.Errorf("the log did not go to standard error:\n%s", logs)
	}

	// A run that fails still reports, with ok false.
	rep, _, err = runJSON(t, "toss", "--json", "-c", filepath.Join(dir, "missing.yaml"))
	if err == nil || rep.OK || rep.Error == "" || len(rep.Steps) != 0 {
		t.Errorf("failed run: %v %+v", err, rep)
	}
}
