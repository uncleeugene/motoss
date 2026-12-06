// Command motoss is an FTN tosser that keeps mail in a SQLite message base.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/urfave/cli/v2"

	"github.com/uncleeugene/motoss/config"
	"github.com/uncleeugene/motoss/hptimport"
)

// Version of motoss.
const Version = "0.4.2"

func main() {
	if err := newApp().Run(os.Args); err != nil {
		fmt.Fprintln(os.Stderr, "motoss:", err)
		os.Exit(1)
	}
}

func newApp() *cli.App {
	return &cli.App{
		Name:    "motoss",
		Usage:   "FTN tosser with a SQLite message base",
		Version: Version,
		Flags:   []cli.Flag{configFlag()},
		Commands: append(stepCommands(),
			postCommand(),
			hatchCommand(),
			nodeCommand(),
			importSquishCommand(),
			nodeConfigCommand(),
			&cli.Command{
				Name:  "reindex",
				Usage: "build the message base's search index again (search_index must be on)",
				Flags: []cli.Flag{configFlag(), waitFlag()},
				Action: func(c *cli.Context) error {
					r, err := startRun(configPath(c), c.Duration("wait"), c.App.Writer)
					if err != nil {
						return err
					}
					defer r.close()
					if !r.cfg.SearchIndex {
						return errors.New("search_index is off in the configuration")
					}
					start := time.Now()
					if err := r.base.RebuildFTS(); err != nil {
						return err
					}
					r.log.Printf("search index built again in %s", time.Since(start).Round(time.Millisecond))
					return nil
				},
			},
			&cli.Command{
				Name:  "check",
				Usage: "check a configuration file",
				Flags: []cli.Flag{configFlag()},
				Action: func(c *cli.Context) error {
					cfg, err := config.Load(configPath(c))
					if err != nil {
						return err
					}
					tc, _ := cfg.Toss()
					fmt.Fprintf(c.App.Writer, "%s is valid: %s, %d links, %d areas, %d file areas, %d routes\n",
						configPath(c), strings.Join(cfg.System.Addresses, ", "), len(tc.Links), len(tc.Areas), len(tc.FileAreas), len(tc.Routes))
					return nil
				},
			},
			&cli.Command{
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
		),
	}
}

func configFlag() cli.Flag {
	return &cli.StringFlag{Name: "config", Aliases: []string{"c"},
		Usage: "configuration file (default: $MOTOSS_CONFIG, $FTN_CONFIG, ./motoss.yaml, ~/.config/ftn/node.yaml, /etc/ftn/node.yaml)"}
}

// configPath is the -c flag given to the command, or else to motoss
// itself ("motoss -c x.yaml toss scan").
func configPath(c *cli.Context) string {
	for _, ctx := range c.Lineage() {
		if ctx.IsSet("config") {
			return ctx.String("config")
		}
	}
	p, err := config.Find()
	if err != nil {
		return "motoss.yaml" // reading it says it is not there
	}
	return p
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
