# One configuration for the node — specification (draft)

Status: version 1.1: version 1 and the `bbs` section (3.4).

## 1. Scope

A node that runs momail (mailer), motoss (tosser) and moread (reader)
describes itself three times today: addresses, sysop, inbound and outbound
directories, nodelists and links with their passwords are repeated in
`config.yaml`, `motoss.yaml` and `moread.yaml`. This document defines one
file, the **node configuration**, that all of them read, and where they
find it without `-c`.

Each program's own file keeps working unchanged. The node configuration is
for nodes that run the suite; a program used alone does not need it.
avocado, the BBS, reads it too (from version 1.1).

## 2. Finding the configuration

Each program looks, in this order, and takes the first it finds:

1. the file given with `-c FILE`;
2. the file named by the program's variable: `MOMAIL_CONFIG`,
   `MOTOSS_CONFIG`, `MOREAD_CONFIG`, `AVOCADO_CONFIG`;
3. the file named by `FTN_CONFIG` (a node configuration);
4. the program's own file in the current directory: `config.yaml`,
   `motoss.yaml`, `moread.yaml`, `avocado.yaml` (as today);
5. `node.yaml` in `$XDG_CONFIG_HOME/ftn/` (default `~/.config/ftn/`);
6. `/etc/ftn/node.yaml`. On Windows instead of 5 and 6:
   `%APPDATA%\ftn\node.yaml`.

A file is a node configuration if its top level has a `node` key;
otherwise it is the program's own file. So `-c /etc/ftn/node.yaml` works
for all of them. Each program logs which file it uses.

## 3. Layout

Commented examples for a node and a point, and every setting of the three
programs, each explained, with how they work together
(`node.reference.yaml`): [monode](https://github.com/uncleeugene/monode),
which also runs such a node in Docker.

```yaml
node:            # who this node is: everyone reads it
  name: Jazz Station
  sysop: Eugene Erokhin
  location: Almaty, Kazakhstan
  addresses: [2:5083/85, 2:5083/85.1]   # the first is the main one

paths:           # directories more than one program uses
  secure_inbound: /home/ftn/inbound
  insecure_inbound: /home/ftn/inbound/unprotected
  outbound: /home/ftn/outbound            # the root: see 3.2
  message_base: /home/ftn/mail/msgbase.sqlite
  nodelist_dir: /home/ftn/nodelist
  flags: /home/ftn/flags                  # semaphore files

links:
  - address: 2:5083/444
    name: Peter Khanin
    password: secret                      # see 3.3
    mailer:                               # momail's settings of the link
      host: fido.example.org:24554
    tosser:                               # motoss's settings of the link
      areafix_password: afixpw
      groups: [A, B]

mailer: { ... }  # momail's own settings
tosser: { ... }  # motoss's own settings
reader: { ... }  # moread's own settings
bbs: { ... }     # avocado's own settings (version 1.1)
```

Any other top-level key is an error, in every program, so that a typo is
caught. Each program checks its own section strictly and ignores the
others.

### 3.1 node

| Key | Meaning | momail | motoss | moread |
|---|---|---|---|---|
| `name` | the system's name | `system_name` | `system.name` | |
| `sysop` | the sysop | `sysop` | `system.sysop` | `name` (default) |
| `location` | where it is | `location` | `system.location` | |
| `addresses` | the node's addresses, main first | `address` (the first) | `system.addresses` | `address` (the first) |

### 3.2 paths

| Key | Meaning | momail | motoss | moread |
|---|---|---|---|---|
| `secure_inbound` | files from password-protected sessions | `secure_inbound` | `paths.secure_inbound` | |
| `insecure_inbound` | files from other sessions | `insecure_inbound` | `paths.insecure_inbound` | |
| `outbound` | **the outbound root**: it holds the default zone's directory `outbound` and the other zones' `outbound.ZZZ` | `outbound` | `paths.outbound` = `<root>/outbound` | |
| `message_base` | the SQLite message base | | `paths.message_base` | `message_base` |
| `nodelist_dir` | the current nodelists, and motoss's index of them | `nodelist_dir` | `paths.nodelist_dir` | `nodelist_index` = `<dir>/nodelist.sqlite` |
| `flags` | semaphore files | see 4 | | see 4 |

Not shared, because the programs mean different things by them: momail's
`temp_inbound` holds files being received (to resume them), motoss's
`temp_inbound` is where bundles are unpacked. Each stays in its own
section (`mailer.temp_inbound`, `tosser.paths.temp_inbound`), as do
`temp_outbound`, log files and the rest.

A program's own section may set a shared key again; its value wins for
that program.

Paths should be absolute. Relative paths in `paths` are taken from the
node configuration's folder; in a program's own section, as that program
takes them in its own file.

### 3.3 links

Each link has `address`, optional `name`, and `password`, then a `mailer`
and a `tosser` block with each program's settings for it (the keys of that
program's own file).

`password` is both the session password (momail) and the packet password
(motoss: at most 8 characters, also the areafix and TIC password unless
set apart). When they differ, set `mailer.password` or `tosser.password`;
those win. A shared password longer than 8 characters without
`tosser.password` is an error, said as such.

momail reads the links that have a `mailer` block, motoss those that have
a `tosser` block; an empty block (`tosser: {}`) is enough. So a link that
only one program knows (a node you only call, a link that only sends you
packets through another mailer) is written once, with one block.

### 3.4 bbs

avocado's own settings: those of its `avocado.yaml`, in a section of
their own like the others. It takes `node.name`, `node.sysop`,
`node.location` and the first of `node.addresses` as its defaults, the
message base and the nodelist folder from `paths`, and momail's API as
moread does (section 4). `bbs.name` may name the BBS apart from the node.

```yaml
bbs:
  name: Jazz Station BBS      # default: node.name
  telnet_listen: ":2323"
  web_listen: ":8070"
  data_dir: /home/ftn/data/bbs
```

Programs released before version 1.1 refuse the `bbs` key as unknown, so
a node configuration with it needs momail 0.8.3-alpha, motoss 0.4.2 and
moread 0.6.4 or newer. A node that has not added `bbs` reads as before.

## 4. What the programs derive

So that a node configuration needs little beyond the shared facts:

- motoss's `outbound` is `<paths.outbound>/outbound`.
- moread's `nodelist_index` is `<paths.nodelist_dir>/nodelist.sqlite`.
- moread's `flags.poke` is `<paths.flags>/moread.poke` unless set;
  momail, unless its `semaphores` say otherwise, watches that file with
  `run: toss` when a tosser is configured.
- momail's `tosser.command` defaults to motoss with this same file:
  `motoss toss --json -c <this file> scan`. The tosser is momail's job
  named `toss`: `mailer.jobs.toss` without a command gets the same
  default.
- moread's `mailer.url` defaults to `http://127.0.0.1:<mailer.api_port>`
  and its token to `mailer.api_token`. In Docker the reader usually needs
  `reader.mailer.url` set to the mailer's service name. avocado takes
  its `mailer.url` and token the same way (`bbs.mailer.url`).

## 5. Writing

motoss rewrites its configuration (areafix subscriptions, areas created
from incoming echomail), keeping comments. In a node configuration it
edits only `tosser` and the links' `tosser` blocks.

momail reloads its configuration when the file changes (`-w`). In a node
configuration it reloads only when what it reads (`node`, `paths`,
`links`, `mailer`) changed, so motoss's edits do not restart the mailer.

## 6. Permissions

The file holds every password and token. Keep it readable by its owner
only (`chmod 600`). In Docker, motoss needs it writable; momail, moread
and avocado can mount it read-only.

## 7. Converting

`motoss node-config` writes a node configuration from the three files a
node has today:

```
motoss node-config --mailer config.yaml --tosser motoss.yaml --reader moread.yaml -o node.yaml
```

It moves the shared facts to `node`, `paths` and `links`, and leaves each
program's other settings in its section. Every program must read exactly
what it read before:

- where the files disagree (two spellings of the station's name, an
  outbound that is not the other's root), the shared value is the tosser's
  (the mailer's for the outbound), the other program keeps its own in its
  section, and a note says so;
- a setting only one program had stays in that program's section rather
  than becoming shared, so that no program gains a setting;
- relative paths are made absolute from their file's folder;
- values the programs derive (section 4) are left out when they match.

Comments are not carried over: they describe the old files' layouts.
