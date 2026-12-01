# motoss

motoss is a FidoNet (FTN) tosser written in Go. It stores mail in a single
SQLite file instead of Squish or JAM, and processes file echoes. It follows
the habits of hpt and htick, imports an existing Husky configuration and
moves Squish areas over, so a node can switch without starting from
scratch.

motoss is early work: it runs on a test point, but has not yet replaced hpt
on a busy node. Keep backups of your hpt setup while you try it.

## What it does

- Tosses packets and ArcMail bundles from the secure and insecure inbounds,
  and packs outgoing mail into a Binkley-style outbound.
- Echomail: duplicate checking compatible with hpt (MSGID, or a CRC for
  messages without one), SEEN-BY and PATH handling, zone gating, passthrough
  areas, and areas created automatically from incoming mail.
- Netmail: routing, crash and hold flavours, and carbon copies to a local
  area. Routes can go via a link, or via the destination's host, hub or
  boss, as hpt's can.
- An areafix robot with hpt's commands, including `%RESCAN`. Subscription
  changes are written back to the configuration file without losing its
  comments.
- File echoes, as htick does them: checks incoming TICs (password, size,
  CRC, loops), stores the files with their descriptions in `files.bbs`,
  replaces older files, sends new ones on to subscribed links, and supports
  passthrough file areas and creating file areas from incoming files.
- A FileFix robot with htick's commands, including `%RESEND`,
  `motoss hatch` to send files of your own, announcements of new files,
  and purging of old ones.
- Nodelists, as Husky's nltools: full lists and NODEDIFFs taken from file
  echoes, checked and applied, and indexed in SQLite for routing and for
  looking up nodes (`motoss node`).
- Purges old messages using each area's age and size limits.
- Keeps a full-text index of the message base if asked (`search_index`),
  so that editors such as moread search all areas with it.
- Runs safely alongside other runs: a second motoss waits for the first one
  to finish.
- Posts messages from files or scripts, and keeps statistics for traffic
  reports.

The message base layout is documented in
[docs/msgbase-spec.md](docs/msgbase-spec.md), so editors and other tools can
read and write it directly. A fork of the gossipEd editor that works with it
is in the `sqlite-base` branch of
[uncleeugene/gossiped](https://github.com/uncleeugene/gossiped).

## Install

You need Go 1.25.6 or newer. motoss is pure Go, so it builds without a C
compiler and cross-compiles to Linux, the BSDs, macOS and Windows.

```
go install github.com/uncleeugene/motoss/cmd/motoss@latest
```

Or build it from a clone:

```
git clone https://github.com/uncleeugene/motoss
cd motoss
go build ./cmd/motoss
```

## Moving from hpt

1. Convert your hpt configuration:

   ```
   motoss import-hpt --charset CP866 -o motoss.yaml /etc/ftn/husky.cfg
   ```

   It prints notes on anything it could not convert. Read
   [motoss.example.yaml](motoss.example.yaml), which explains every
   option, and adjust the result. The file contains link passwords and is
   written readable by its owner only.

2. Check it:

   ```
   motoss check -c motoss.yaml
   ```

3. Move your mail from the Squish areas:

   ```
   motoss import-squish -c motoss.yaml /etc/ftn/husky.cfg
   ```

   Run this before the first toss: areas that already hold messages are
   skipped (unless you add `--force`), so the import can be run again
   safely. The Squish files are only read, never changed. The import:

   - keeps your read marks and last-read position, for the sysop name or
     the one given with `--reader`;
   - marks mail hpt already sent as sent, so it is not sent again;
   - leaves your own messages that hpt had not sent yet for the next scan
     (`--no-send` marks them sent instead);
   - records imported echomail for duplicate checking.

   Squish bases are often damaged after years of use: the import finds
   messages Squish itself has lost track of, imports them without sending
   them, and lists them so you can check them.

## Running

Mail is processed in steps. Each step is a command, and you can list more
steps after it to run them in order in a single run:

| Step    | What it does |
|---------|--------------|
| `toss`  | Toss the inbound: store, forward and route mail, answer areafix and filefix. |
| `tic`   | Process file echoes: check incoming TICs, store the files and send them on. |
| `nodelist` | Bring the nodelists up to date from received full lists and NODEDIFFs, and index them. |
| `announce` | Post the new files of file echoes to the area in `file_announce`. |
| `scan`  | Send messages written on this system, including areafix replies. |
| `pack`  | Move packets waiting in the temporary outbound into the outbound. |
| `purge` | Remove old messages by the areas' `purge_days` and `max_messages`, and old files by the file areas' `purge_days`. |

Every run ends by packing the outbound. Typical calls:

```
motoss -c motoss.yaml toss scan    # after a mailer session
motoss -c motoss.yaml toss tic nodelist announce scan  # the same, with file echoes and nodelists
motoss -c motoss.yaml scan         # after writing mail in an editor
motoss -c motoss.yaml purge        # once a day, from cron
```

Flags go before the extra steps: `motoss toss -c motoss.yaml scan` works,
`motoss toss scan -c motoss.yaml` does not.

If another run is working, motoss waits for it to finish, by default for up
to 10 minutes (set this with `--wait`). motoss logs to the screen and,
if `log_file` is set, to that file as well.

For programs that run motoss, such as a mailer, `--json` prints a report of
the run on standard output when it ends, and sends the log to standard error:
whether it worked, and for each step what it did (messages stored and
exported per area, packets per link, packets set aside, busy links,
warnings), in the format of the statistics file:

```
motoss toss --json -c motoss.yaml scan
```

## One configuration for the node

A node that runs momail, motoss and moread can keep one file for all
three, `node.yaml`, instead of three that repeat each other (addresses,
directories, links and passwords): see
[docs/node-config-spec.md](docs/node-config-spec.md). Write it from the
files you have:

```
motoss node-config --mailer config.yaml --tosser motoss.yaml --reader moread.yaml -o node.yaml
```

It says where the files disagree, and each program then reads exactly what
it read before. [node.example.yaml](node.example.yaml) is a complete,
commented example, [node.reference.yaml](node.reference.yaml) explains every
setting of the three programs and how they work together, and [docker/](docker/) runs such a node in two
containers (momail with motoss, and moread) with one compose file. Without `-c`, motoss looks for `$MOTOSS_CONFIG`,
`$FTN_CONFIG`, `./motoss.yaml`, `~/.config/ftn/node.yaml` and
`/etc/ftn/node.yaml`, in that order. Areafix and new areas are written to
the file's `tosser` section.

## File echoes

File areas are set up under `file_areas` in the configuration, with
`paths.file_base` as their home; [motoss.example.yaml](motoss.example.yaml)
explains the options. `import-hpt` converts htick's `FileArea`,
`FileAreaBaseDir`, `PassFileAreaDir`, `-p`, the filefix robot block and each
link's `ticpwd`, `filefixpwd`, `fileEchoFlavour` and `fileFixAutoCreate`.

The `tic` step only accepts a TIC from a link subscribed to its area, with
that link's TIC password and a file of the right size and CRC. Rejected
TICs are renamed `.bad` or `.sec`, as rejected packets are, and their
files stay in the inbound. A TIC that comes before its file waits for it
for up to two days.

Links subscribe to file areas by netmail to FileFix, with their
`filefix_password` as the subject: `+AREA`, `-AREA`, `%LIST`, `%QUERY`,
`%UNLINKED`, `%HELP`, and `%RESEND FILE AREA` to get a file again. The
`toss` step answers them, as it answers areafix.

To send a file of your own into a file area, hatch it:

```
motoss -c motoss.yaml hatch -a NODEDIFF -r "nodediff.z*" -d "Nodediff for day 48" nodediff.z48
```

The file is copied into the area (the original stays) and sent to all the
area's links. `-r` names the files it replaces, here and at the links. The
description (`-d`, once per line) is converted from UTF-8 to `--charset`,
by default `area_defaults.charset`; without it, a ZIP file's FILE_ID.DIZ
is used.

New files, received or hatched, can be announced: with `file_announce` in
the configuration, the `announce` step posts them, grouped by file area,
to an echo or local area, and the next `scan` sends the post. `import-hpt`
converts htick's announcement settings (`AnnAreaTag`, `AnnInclude`,
`AnnSubj` and the rest). Files are removed `purge_days` after they arrived
by the `purge` step.

Files for links are queued like mail: a link that is in a session with the
mailer gets its files at the next run. Each link gets its own TIC, which
the mailer deletes once it is sent. Files of stored areas are sent from
the area; files of passthrough areas are deleted after sending.

## Nodelists

Nodelists and pointlists are listed under `nodelists` in the
configuration, each with the directory (or path prefix) where its full
lists arrive, its NODEDIFFs, or both; `import-hpt` converts fidoconfig's
`NodelistDir` and `Nodelist` blocks. The `nodelist` step takes a full list
newer than the one in `paths.nodelist_dir`, applies the NODEDIFFs that
follow it, checks the CRC of every result, and rebuilds the index,
`nodelist.sqlite`. Lists may be plain files or ZIP archives; other
archives have to be unpacked first. Pointlists in the Boss format are read
as well.

The index is described in [docs/nodelist-spec.md](docs/nodelist-spec.md),
so editors can use it too. To look something up:

```
motoss -c motoss.yaml node 2:5020/1042
motoss -c motoss.yaml node erokhin
```

Routes may go `via: hub` (the destination's hub in the nodelist), `host`,
`boss` or `noroute`, besides a link's address.

## Posting messages and statistics

`motoss post` posts a text file, or standard input, as a message from this
system, like `hpt post`. The text is read as UTF-8 and converted to the
area's character set; the next `scan` sends it:

```
motoss post -c motoss.yaml -a 85.talks -s "Weekly news" news.txt
motoss -c motoss.yaml scan
```

The author defaults to `system.sysop`, the recipient to All, and the
origin line to `system.name`. For netmail, give the netmail area with
`--to` and `--to-addr`.

With `stats_file` set in the configuration, every step that did something
appends a line of JSON with its counts per area and per link.
[contrib/motoss-stats.py](contrib/motoss-stats.py) makes a traffic report
from it, in the layout of hpt's `hptlogstat.pl`. It needs only Python 3.
For a daily report, run it from cron just after midnight:

```
0 0 * * *  motoss-stats.py -c /etc/ftn/motoss.yaml 1 | motoss post -c /etc/ftn/motoss.yaml -a 85.talks -s "Tosser statistics" && motoss -c /etc/ftn/motoss.yaml scan
```

`motoss-stats.py --help` lists its options: a number of days, an area
mask such as `ru.*`, `--traffic` to sort by traffic and `--links` for the
traffic per link.

## License

MIT; see [LICENSE](LICENSE).
