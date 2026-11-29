// Command motoss is an FTN tosser that keeps mail in a SQLite message base.
package main

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/urfave/cli/v2"

	"uncleeugene.kz/motoss/config"
	"uncleeugene.kz/motoss/hptimport"
	"uncleeugene.kz/motoss/msgbase/sqlitebase"
	"uncleeugene.kz/motoss/toss"
)

// Version of motoss.
const Version = "0.1.0-dev"

func main() {
	app := &cli.App{
		Name:    "motoss",
		Usage:   "FTN tosser with a SQLite message base",
		Version: Version,
		Commands: []*cli.Command{
			{
				Name:  "toss",
				Usage: "toss the inbound, export local messages and pack the outbound",
				Flags: []cli.Flag{configFlag()},
				Action: func(c *cli.Context) error {
					return runToss(c.String("config"), c.App.Writer)
				},
			},
			{
				Name:  "check",
				Usage: "check a configuration file",
				Flags: []cli.Flag{configFlag()},
				Action: func(c *cli.Context) error {
					cfg, err := config.Load(c.String("config"))
					if err != nil {
						return err
					}
					tc, _ := cfg.Toss()
					fmt.Fprintf(c.App.Writer, "%s is valid: %s, %d links, %d areas, %d routes\n",
						c.String("config"), strings.Join(cfg.System.Addresses, ", "), len(tc.Links), len(tc.Areas), len(tc.Routes))
					return nil
				},
			},
			{
				Name:      "import-hpt",
				Usage:     "convert an hpt (Husky fidoconfig) configuration to motoss YAML",
				ArgsUsage: "[path to husky.cfg, default $FIDOCONFIG]",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "output", Aliases: []string{"o"}, Value: "motoss.yaml", Usage: "file to write"},
					&cli.StringFlag{Name: "charset", Usage: "default character set of the areas, e.g. CP866"},
					&cli.BoolFlag{Name: "force", Usage: "overwrite the output file"},
				},
				Action: func(c *cli.Context) error {
					src := c.Args().First()
					if src == "" {
						src = os.Getenv("FIDOCONFIG")
					}
					if src == "" {
						return errors.New("give the path to husky.cfg or set FIDOCONFIG")
					}
					return importHPT(src, c.String("output"), c.String("charset"), c.Bool("force"), c.App.Writer)
				},
			},
		},
	}
	if err := app.Run(os.Args); err != nil {
		fmt.Fprintln(os.Stderr, "motoss:", err)
		os.Exit(1)
	}
}

func configFlag() cli.Flag {
	return &cli.StringFlag{Name: "config", Aliases: []string{"c"}, Value: "motoss.yaml", Usage: "configuration file"}
}

func runToss(path string, out io.Writer) error {
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	tc, _ := cfg.Toss()
	tc.ProductName = "motoss " + Version

	logw := io.Writer(out)
	if cfg.Paths.LogFile != "" {
		if err := os.MkdirAll(filepath.Dir(cfg.Paths.LogFile), 0o755); err != nil {
			return err
		}
		f, err := os.OpenFile(cfg.Paths.LogFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		defer f.Close()
		logw = io.MultiWriter(out, f)
	}
	logger := log.New(logw, "", log.LstdFlags)

	if err := os.MkdirAll(filepath.Dir(cfg.Paths.MessageBase), 0o755); err != nil {
		return err
	}
	base, err := sqlitebase.Open(cfg.Paths.MessageBase, sqlitebase.Options{
		Create: true, SystemAddress: cfg.System.Addresses[0], CreatedBy: "motoss " + Version,
	})
	if err != nil {
		return err
	}
	defer base.Close()

	t, err := toss.New(tc, base)
	if err != nil {
		return err
	}
	t.Log = logger
	// Areafix subscriptions and areas created from echomail are saved in
	// the configuration file, keeping its comments.
	t.OnChange = func(changes []toss.Change) error {
		return config.Apply(path, cfg.EditsFor(changes))
	}
	start := time.Now()
	st, err := t.Run()
	logger.Printf("tossed %d packets: %d echomail, %d netmail; stored %d, passthrough %d, dupes %d, bad %d; forwarded %d, routed %d, areafix %d, exported %d, purged %d (%s)",
		st.Packets, st.Echomail, st.Netmail, st.Stored, st.Passthrough, st.Dupes, st.Bad, st.Forwarded, st.Routed, st.Areafix, st.Exported, st.Purged,
		time.Since(start).Round(time.Millisecond))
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
	return err
}

func importHPT(src, dst, charset string, force bool, out io.Writer) error {
	if _, err := os.Stat(dst); err == nil && !force {
		return fmt.Errorf("%s exists; use --force to overwrite it", dst)
	}
	res, err := hptimport.Import(src, hptimport.Options{Charset: charset})
	if err != nil {
		return err
	}
	if _, err := res.Config.Toss(); err != nil {
		fmt.Fprintf(out, "The converted configuration needs attention before use:\n%v\n", err)
	}
	data, err := res.Config.Marshal()
	if err != nil {
		return err
	}
	header := fmt.Sprintf("# motoss configuration, converted from %s on %s.\n# It contains link passwords: keep it private.\n\n",
		src, time.Now().Format("2006-01-02"))
	// Owner-only: the file holds passwords.
	if err := os.WriteFile(dst, append([]byte(header), data...), 0o600); err != nil {
		return err
	}
	fmt.Fprintf(out, "Wrote %s from %d hpt files.\n", dst, len(res.Files))
	for _, n := range res.Notes {
		fmt.Fprintf(out, "  - %s\n", n)
	}
	return nil
}
