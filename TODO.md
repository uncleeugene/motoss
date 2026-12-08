# TODO: motoss

Open ends, then what is done. Other programs of the suite keep their own
TODO; trying things on the live node: monode's TODO.

## Open

- **The first search index build is silent and blocks a toss.**
  With `search_index: true` (on in monode's examples), the
  first run on an unindexed base indexes every message in one go, inside
  the toss and holding the base lock, and logs nothing: on an 840 MB base
  it sat for minutes after "configuration: ..." (2026-12-02). momail's
  tosser job waits meanwhile. Decided: keep building it automatically
  (the setting is the opt-in), but
  - give each run a time budget (about 30 s), then carry on with the toss;
    the next run continues (the build already picks unindexed messages, so
    it resumes for free);
  - log progress: "search index: 120,000 of 412,000 messages indexed;
    continuing next run", then "search index: complete (412,000
    messages)";
  - `motoss reindex` runs to the end, with progress lines.
  Until it is complete moread keeps using its own index, as now.
- **Purging mail and purging files as two steps.** `purge` does
  both: `PurgeFiles` (old files of file areas, by their `purge_days`) and
  then the messages (areas' `purge_days`, `max_messages`). They should run
  separately, e.g. `motoss purge` for messages and `motoss purge-files`
  (names to settle) for files, each with its own report line and its own
  `--json` step. Decide whether `purge` alone keeps doing both for
  existing schedules, or warns once and does messages only. Update the
  docs that mention it (monode's `node.reference.yaml` and examples, which
  schedule `motoss purge` nightly, and motoss's README).
- **Releases are built by hand** (the zips) while GitHub Actions is locked
  by a billing issue on the account; the release workflow fails on every
  tag until it is sorted out in GitHub's settings.

## Done

- **Local netmail to this system** (branch fix/local-netmail-to-self, not
  released): netmail written here to one of `node.addresses` is no longer
  routed (a catch-all route sent it to the uplink); scan marks it
  exported and counts it as `delivered`. Spec 8.3 says so.
### The `bbs` section (node configuration 1.1, motoss 0.4.2)

avocado's `bbs` section is in the spec (3.4) and motoss accepts it and
leaves it alone. Released in momail 0.8.3-alpha, motoss 0.4.2 and moread
0.6.4; monode builds them.

### Message base format 1.1 (motoss 0.4.1)

- Indexes on `reply_to_id` and `copy_of_id` (deleting was a full table
  scan per message: 100 deletes took 49 s, now 1000 take 0.15 s). Opening
  a 1.0 base upgrades it, keeping indexes made by hand. moread 0.6.2 uses
  it.
