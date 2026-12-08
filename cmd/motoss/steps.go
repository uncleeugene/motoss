package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/urfave/cli/v2"

	"github.com/uncleeugene/motoss/config"
	"github.com/uncleeugene/motoss/msgbase/sqlitebase"
	"github.com/uncleeugene/motoss/toss"
)

// A step is one stage of mail processing. Steps are commands of their
// own, and further step names after one run in the order given:
// "motoss toss scan" tosses the inbound, then exports local messages.
type step struct {
	name  string
	usage string
	run   func(t *toss.Tosser, st *toss.Stats) error
	// report logs what the step did.
	report func(l *log.Logger, st *toss.Stats, took time.Duration)
}

var steps = []step{
	{
		name:  "toss",
		usage: "toss the inbound: store, forward and route mail, answer areafix and filefix",
		run: func(t *toss.Tosser, st *toss.Stats) error {
			if err := t.ExpireDupes(); err != nil {
				return err
			}
			return t.TossInbound(st)
		},
		report: func(l *log.Logger, st *toss.Stats, took time.Duration) {
			l.Printf("toss: %d packets: %d echomail, %d netmail; stored %d, passthrough %d, dupes %d, bad %d; forwarded %d, routed %d, areafix %d, filefix %d (%s)",
				st.Packets, st.Echomail, st.Netmail, st.Stored, st.Passthrough, st.Dupes, st.Bad, st.Forwarded, st.Routed, st.Areafix, st.Filefix, took)
		},
	},
	{
		name:  "tic",
		usage: "process file echoes: check incoming TICs, store the files and send them on to links",
		run:   func(t *toss.Tosser, st *toss.Stats) error { return t.TossTics(st) },
		report: func(l *log.Logger, st *toss.Stats, took time.Duration) {
			l.Printf("tic: %d files received (%d bytes), %d dupes; %d copies sent to links (%s)",
				st.Tics, st.FileBytes, st.FileDupes, st.FilesForwarded, took)
		},
	},
	{
		name:  "nodelist",
		usage: "bring the nodelists up to date from received full lists and NODEDIFFs, and index them",
		run:   func(t *toss.Tosser, st *toss.Stats) error { return t.UpdateNodelists(st) },
		report: func(l *log.Logger, st *toss.Stats, took time.Duration) {
			l.Printf("nodelist: %d lists updated (%s)", st.NodelistsUpdated, took)
		},
	},
	{
		name:  "announce",
		usage: "post the new files of file echoes to file_announce.area (the next scan sends the post)",
		run:   func(t *toss.Tosser, st *toss.Stats) error { return t.Announce(st) },
		report: func(l *log.Logger, st *toss.Stats, took time.Duration) {
			l.Printf("announce: %d files announced (%s)", st.Announced, took)
		},
	},
	{
		name:  "scan",
		usage: "export messages written locally (by editors and areafix) to links",
		run:   func(t *toss.Tosser, st *toss.Stats) error { return t.Export(st) },
		report: func(l *log.Logger, st *toss.Stats, took time.Duration) {
			kept := ""
			if st.Delivered > 0 {
				kept = fmt.Sprintf("; %d netmail to this system kept here", st.Delivered)
			}
			l.Printf("scan: exported %d messages; %d echomail copies, %d netmail routed%s (%s)", st.Exported, st.Forwarded, st.Routed, kept, took)
		},
	},
	{
		name:  "pack",
		usage: "move packets waiting in the temporary outbound into the outbound",
		run:   func(t *toss.Tosser, st *toss.Stats) error { return t.Pack(st) },
		// Pack has nothing to count; busy links are reported below.
		report: func(*log.Logger, *toss.Stats, time.Duration) {},
	},
	{
		name:  "purge",
		usage: "remove old messages by the areas' purge_days and max_messages, and old files of file areas",
		run:   func(t *toss.Tosser, st *toss.Stats) error { return t.Purge(st) },
		report: func(l *log.Logger, st *toss.Stats, took time.Duration) {
			l.Printf("purge: removed %d messages, %d files (%s)", st.Purged, st.FilesPurged, took)
		},
	},
}

func findStep(name string) *step {
	for i := range steps {
		if steps[i].name == strings.ToLower(name) {
			return &steps[i]
		}
	}
	return nil
}

func stepNames() string {
	names := make([]string, len(steps))
	for i, s := range steps {
		names[i] = s.name
	}
	return strings.Join(names, ", ")
}

// stepCommands makes a command of each step.
func stepCommands() []*cli.Command {
	var cmds []*cli.Command
	for _, s := range steps {
		cmds = append(cmds, &cli.Command{
			Name:      s.name,
			Usage:     s.usage,
			ArgsUsage: "[more steps: " + stepNames() + "]",
			Description: "Further steps given after the command run in order, in one run: \"motoss toss scan\".\n" +
				"Every run ends by packing the outbound. Flags go before the further steps.",
			Flags: []cli.Flag{configFlag(), waitFlag(), jsonFlag()},
			Action: func(c *cli.Context) error {
				names := append([]string{c.Command.Name}, c.Args().Slice()...)
				if !c.Bool("json") {
					return runSteps(configPath(c), names, c.Duration("wait"), c.App.Writer, nil)
				}
				// The report on standard output, the log on standard error.
				rep := &runReport{Version: Version, Started: time.Now()}
				err := runSteps(configPath(c), names, c.Duration("wait"), c.App.ErrWriter, rep)
				rep.finish(err)
				enc := json.NewEncoder(c.App.Writer)
				enc.SetIndent("", "  ")
				if encErr := enc.Encode(rep); encErr != nil && err == nil {
					err = encErr
				}
				return err
			},
		})
	}
	return cmds
}

func jsonFlag() cli.Flag {
	return &cli.BoolFlag{Name: "json",
		Usage: "print a report of the run as JSON on standard output (the log goes to standard error)"}
}

// runReport is what --json prints: the run and each step, for programs
// that run motoss (a mailer showing what a toss did).
type runReport struct {
	Version  string       `json:"version"`
	Started  time.Time    `json:"started"`
	Finished time.Time    `json:"finished"`
	OK       bool         `json:"ok"`
	Error    string       `json:"error,omitempty"`
	Steps    []stepReport `json:"steps"`
}

// stepReport is one step: its counts (as in the statistics file) and the
// lists that otherwise only go to the log.
type stepReport struct {
	Step       string `json:"step"`
	DurationMS int64  `json:"duration_ms"`
	Error      string `json:"error,omitempty"`
	*toss.Stats
	Rejected    []string `json:"rejected,omitempty"`     // packets set aside, with why
	AutoCreated []string `json:"auto_created,omitempty"` // areas created from incoming echomail
	Waiting     []string `json:"waiting,omitempty"`      // links whose outbound was busy
	Warnings    []string `json:"warnings,omitempty"`
}

func (r *runReport) finish(err error) {
	r.Finished = time.Now()
	r.OK = err == nil
	if err != nil {
		r.Error = err.Error()
	}
	if r.Steps == nil {
		r.Steps = []stepReport{}
	}
}

func waitFlag() cli.Flag {
	return &cli.DurationFlag{Name: "wait", Aliases: []string{"w"}, Value: 10 * time.Minute,
		Usage: "how long to wait for another motoss run to finish"}
}

// runSteps runs the named steps in order, then packs the outbound unless
// the last step did.
func runSteps(path string, names []string, wait time.Duration, out io.Writer, rep *runReport) error {
	var todo []*step
	for _, n := range names {
		s := findStep(n)
		if s == nil && strings.HasPrefix(n, "-") {
			return fmt.Errorf("flag %s comes after the steps; give flags first: \"motoss toss %s ... scan\"", n, n)
		}
		if s == nil {
			return fmt.Errorf("unknown step %q; steps are %s", n, stepNames())
		}
		todo = append(todo, s)
	}
	if len(todo) == 0 {
		return fmt.Errorf("no steps given; steps are %s", stepNames())
	}
	if todo[len(todo)-1].name != "pack" {
		todo = append(todo, findStep("pack"))
	}

	r, err := startRun(path, wait, out)
	if err != nil {
		return err
	}
	defer r.close()
	cfg, logger := r.cfg, r.log

	t, err := toss.New(r.tc, r.base)
	if err != nil {
		return err
	}
	defer t.Close()
	t.Log = logger
	// Areafix subscriptions and areas created from echomail are saved in
	// the configuration file, keeping its comments.
	t.OnChange = func(changes []toss.Change) error {
		return config.Apply(path, cfg.EditsFor(changes))
	}

	// After a failed step only the final pack runs, so mail the run has
	// already queued is not held back by the failure.
	var failed error
	for i, s := range todo {
		if failed != nil && !(i == len(todo)-1 && s.name == "pack") {
			continue
		}
		st := &toss.Stats{}
		start := time.Now()
		err := s.run(t, st)
		s.report(logger, st, time.Since(start).Round(time.Millisecond))
		for _, r := range st.Rejected {
			logger.Printf("set aside: %s", r)
		}
		for _, a := range st.AutoCreated {
			logger.Printf("area %s was created and added to %s", a, path)
		}
		for _, w := range st.Waiting {
			logger.Printf("%s is busy; its mail waits for the next run", w)
		}
		for _, w := range st.Warnings {
			logger.Printf("warning: %s", w)
		}
		if !st.Empty() && cfg.Paths.StatsFile != "" {
			if err := writeStats(cfg.Paths.StatsFile, s.name, start, st); err != nil {
				logger.Printf("warning: statistics not written: %v", err)
			}
		}
		if err != nil {
			err = fmt.Errorf("%s: %w", s.name, err)
			logger.Print(err)
			if failed == nil {
				failed = err
			}
		}
		if rep != nil {
			sr := stepReport{Step: s.name, DurationMS: time.Since(start).Milliseconds(), Stats: st,
				Rejected: st.Rejected, AutoCreated: st.AutoCreated, Waiting: st.Waiting, Warnings: st.Warnings}
			if err != nil {
				sr.Error = err.Error()
			}
			rep.Steps = append(rep.Steps, sr)
		}
	}
	return failed
}

// run is what a command working on the mail has open: the configuration,
// the log, the lock against other runs and the message base.
type run struct {
	cfg     *config.Config
	tc      toss.Config
	log     *log.Logger
	base    *sqlitebase.Base
	closers []func()
}

func (r *run) close() {
	for i := len(r.closers) - 1; i >= 0; i-- {
		r.closers[i]()
	}
}

// startRun loads the configuration, opens the log, takes the run lock
// (waiting up to wait for another run) and opens the message base.
func startRun(path string, wait time.Duration, out io.Writer) (_ *run, err error) {
	r := &run{}
	defer func() {
		if err != nil {
			r.close()
		}
	}()
	if r.cfg, err = config.Load(path); err != nil {
		return nil, err
	}
	nodeFile := false
	if data, err := os.ReadFile(path); err == nil {
		nodeFile = config.IsNode(data)
	}
	r.tc, _ = r.cfg.Toss()
	r.tc.ProductName = "motoss " + Version

	logw := io.Writer(out)
	if r.cfg.Paths.LogFile != "" {
		if err := os.MkdirAll(filepath.Dir(r.cfg.Paths.LogFile), 0o755); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(r.cfg.Paths.LogFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return nil, err
		}
		r.closers = append(r.closers, func() { f.Close() })
		logw = io.MultiWriter(out, f)
	}
	r.log = log.New(logw, "", log.LstdFlags)
	if nodeFile {
		r.log.Printf("configuration: %s (node configuration)", path)
	}

	if err := os.MkdirAll(filepath.Dir(r.cfg.Paths.MessageBase), 0o755); err != nil {
		return nil, err
	}
	lock, err := acquireLock(r.cfg.Paths.MessageBase+".lock", wait, func(holder string) {
		r.log.Printf("another motoss run%s is working; waiting up to %s", holder, wait)
	})
	if err != nil {
		r.log.Print(err)
		return nil, err
	}
	r.closers = append(r.closers, lock.release)

	opts := sqlitebase.Options{
		Create: true, SystemAddress: r.cfg.System.Addresses[0], CreatedBy: "motoss " + Version,
	}
	if r.cfg.SearchIndex {
		cs := r.cfg.AreaDefaults.Charset
		if cs == "" {
			cs = "CP866"
		}
		opts.FTS = toss.IndexText(cs)
		opts.FTSVersion = toss.IndexTextVersion + " " + strings.ToUpper(cs)
	}
	r.base, err = sqlitebase.Open(r.cfg.Paths.MessageBase, opts)
	if err != nil {
		return nil, err
	}
	r.closers = append(r.closers, func() { r.base.Close() })
	// Turned off: remove it, or editors would trust an index nobody keeps.
	if !r.cfg.SearchIndex && r.base.FTSPresent() {
		if err := r.base.DropFTS(); err != nil {
			return nil, err
		}
		r.log.Printf("search index removed (search_index is off)")
	}
	return r, nil
}

// statsRecord is one line of the statistics file.
type statsRecord struct {
	Time    string `json:"time"`
	Step    string `json:"step"`
	Version string `json:"version"`
	*toss.Stats
}

// writeStats appends what a step did to the statistics file, as one line
// of JSON.
func writeStats(path, step string, at time.Time, st *toss.Stats) error {
	line, err := json.Marshal(statsRecord{Time: at.Format(time.RFC3339), Step: step, Version: Version, Stats: st})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
