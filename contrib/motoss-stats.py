#!/usr/bin/env python3
"""Echomail traffic report from the motoss statistics file.

Reads the statistics file motoss writes (paths: stats_file, one JSON record
per processing step) and prints a traffic report like hptlogstat.pl does
for hpt, ready to post:

    motoss-stats.py -c /etc/ftn/motoss.yaml 1 | \\
        motoss post -c /etc/ftn/motoss.yaml -a 85.talks -s "Tosser statistics"

Usage:
    motoss-stats.py [-c CONFIG | -f STATSFILE] [days] [areamask] [--traffic] [--links]

days      report the last N days (N x 24 hours up to now); run at midnight,
          1 gives the day that just ended. Default: the whole file.
areamask  only areas matching it, case-insensitive, * as a wildcard
          (ru.*, *win*). Default: all areas.
--traffic sort areas by traffic instead of by name.
--links   add the traffic per link.

Only the Python standard library is used.
"""

import argparse
import datetime
import fnmatch
import json
import os
import re
import sys

WIDTH = 46  # the area column, as in hptlogstat.pl


def stats_file_from_config(path):
    """Find paths: stats_file in a motoss YAML configuration (no YAML parser needed)."""
    with open(path, encoding="utf-8") as f:
        for line in f:
            m = re.match(r"^\s+stats_file:\s*(.+?)\s*(#.*)?$", line)
            if m:
                return m.group(1).strip("'\"")
    sys.exit(f"{path} has no paths: stats_file")


def read_records(path, since):
    """Yield the records at or after since (all if since is None)."""
    with open(path, encoding="utf-8") as f:
        for n, line in enumerate(f, 1):
            line = line.strip()
            if not line:
                continue
            try:
                rec = json.loads(line)
                t = datetime.datetime.fromisoformat(rec["time"])
            except (ValueError, KeyError) as e:
                print(f"{path}:{n}: skipped: {e}", file=sys.stderr)
                continue
            if since is None or t >= since:
                rec["_time"] = t
                yield rec


def fmt_date(t):
    return t.strftime("%d %b %Y %H:%M")


def row(label, value):
    return f"{label:<{WIDTH}} {value}"


def main():
    ap = argparse.ArgumentParser(description="Echomail traffic report from the motoss statistics file.")
    ap.add_argument("-c", "--config", help="motoss configuration (to find stats_file)")
    ap.add_argument("-f", "--file", help="statistics file (instead of -c)")
    ap.add_argument("args", nargs="*", help="[days] [areamask], in any order")
    ap.add_argument("--traffic", action="store_true", help="sort areas by traffic")
    ap.add_argument("--links", action="store_true", help="add the traffic per link")
    opts = ap.parse_args()

    days, mask = None, None
    for a in opts.args:
        if re.fullmatch(r"\d{1,4}", a) and days is None:
            days = int(a)
        elif mask is None:
            mask = a
        else:
            ap.error(f"unexpected argument {a!r}")
    all_areas = mask is None or mask in ("*", "*.*")

    path = opts.file
    if not path:
        config = opts.config or os.environ.get("MOTOSS_CONFIG", "motoss.yaml")
        path = stats_file_from_config(config)

    now = datetime.datetime.now().astimezone()
    since = now - datetime.timedelta(days=days) if days else None

    areas, links = {}, {}
    packets = bundles = local = 0
    first = last = None
    for rec in read_records(path, since):
        first = first or rec["_time"]
        last = rec["_time"]
        packets += rec.get("packets", 0)
        bundles += rec.get("bundles", 0)
        for tag, a in (rec.get("areas") or {}).items():
            tag = tag.lower()
            if not all_areas and not fnmatch.fnmatchcase(tag, mask.lower()):
                continue
            posts = a.get("received", 0) + a.get("local", 0)
            local += a.get("local", 0)
            if posts:
                areas[tag] = areas.get(tag, 0) + posts
        for addr, l in (rec.get("links") or {}).items():
            acc = links.setdefault(addr, {})
            for k, v in l.items():
                acc[k] = acc.get(k, 0) + v

    if not areas:
        shown = mask or "*"
        print(f'No messages in "{shown}": no such area, or no traffic in the period.')
        return

    start = since or first
    end = now if days else last
    period = days or max(1, round((end - start).total_seconds() / 86400))
    out = []
    out.append(f'Echomail traffic from "{fmt_date(start)}" to "{fmt_date(end)}" '
               f'({period} day{"" if period == 1 else "s"}).')
    out.append("")
    rule = "-" * WIDTH + " -------"
    out.append("=" * 54)
    out.append(row("Echoarea", "Posts"))
    out.append(rule)
    order = sorted(areas, key=lambda k: (-areas[k], k)) if opts.traffic else sorted(areas)
    for tag in order:
        out.append(row(tag, areas[tag]))
    total = sum(areas.values())
    out.append(rule)
    out.append(row("Total messages:", total))
    if all_areas:
        out.append(row("Packets:", packets))
        out.append(row("Bundles:", bundles))
    if local:
        out.append(row("Posted here:", local))
    out.append(rule)
    out.append(row("Total echoes processed:", len(areas)))
    out.append(rule)
    out.append("Average through-put per day:")
    out.append(row("        messages:", f"{total / period:.2f}"))
    if all_areas:
        out.append(row("        packets:", f"{packets / period:.2f}"))
        out.append(row("        bundles:", f"{bundles / period:.2f}"))
    if local:
        out.append(row("        posted here:", f"{local / period:.2f}"))

    if opts.links and links:
        out.append("")
        out.append(f"{'Link':<24} {'Pkts in':>8} {'KB in':>8} {'Msgs in':>8} {'Msgs out':>9} {'Pkts out':>9}")
        out.append(f"{'-' * 24} {'-' * 8} {'-' * 8} {'-' * 8} {'-' * 9} {'-' * 9}")

        def addr_key(a):
            return [int(x) for x in re.split(r"[:/.]", a) if x.isdigit()]

        for addr in sorted(links, key=addr_key):
            l = links[addr]
            out.append(f"{addr:<24} {l.get('packets_in', 0):>8} {l.get('bytes_in', 0) / 1024:>8.1f} "
                       f"{l.get('messages_in', 0):>8} {l.get('messages_out', 0):>9} {l.get('packets_out', 0):>9}")
    out.append("=" * 54)
    print("\n".join(out))


if __name__ == "__main__":
    main()
