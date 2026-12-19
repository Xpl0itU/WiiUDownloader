#!/bin/env python3
"""Generate vcplatforms_data.go: Wii U title ID -> Virtual Console platform.

Source of truth: the WiiUBrew title database (CC BY-SA community data),
https://wiiubrew.org/wiki/Title_database -- each 00050000 row carries a
product code (WUP-N-XXXX) and, for VC releases, a note of the form
"Virtual Console (<platform>)".

Cross-check (defence in depth): the first letter of the product code's
game code encodes the platform (N = N64, F = NES, ...). The letter map is
*derived* from the rows that carry an explicit note (majority vote per
letter), then every noted row is checked against it. Rows whose note and
letter disagree are printed and the explicit note wins. Rows with no note
but a product code letter that votes VC are classified by letter and
counted separately, so the generated file states exactly how each entry
was decided.

Run from the repo root:  python3 scripts/grab_vc_platforms.py [--json]
Emits vcplatforms_data.go (optional built-in table; the app compiles
and runs without it) and, with --json, vcplatforms.json in the same
format users can supply via --import-vc.
"""

import json
import re
import sys
import urllib.request
from collections import Counter, defaultdict

SOURCE_URL = "https://wiiubrew.org/w/index.php?title=Title_database&action=raw"
OUT_PATH = "vcplatforms_data.go"

# WiiUBrew note label -> canonical platform name used by the app.
NORMALIZE = {
    "NES": "NES",
    "Famicom": "NES",
    "SNES": "SNES",
    "Super Famicom": "SNES",
    "N64": "N64",
    "GBA": "GBA",
    "NDS": "Nintendo DS",
    "Wii": "Wii",
    "PC Engine": "PC Engine",
    "MSX": "MSX",
}

# Canonical platform name -> Go identifier suffix in vcplatforms.go.
GO_NAME = {
    "NES": "VCPlatformNES",
    "SNES": "VCPlatformSNES",
    "N64": "VCPlatformN64",
    "GBA": "VCPlatformGBA",
    "Nintendo DS": "VCPlatformDS",
    "Wii": "VCPlatformWii",
    "PC Engine": "VCPlatformPCEngine",
    "MSX": "VCPlatformMSX",
}


def fetch(url):
    req = urllib.request.Request(url, headers={"User-Agent": "WiiUDownloader-vc-generator"})
    with urllib.request.urlopen(req, timeout=60) as resp:
        return resp.read().decode("utf-8", "replace")


def parse_rows(text):
    """Yield field lists for wikitext table rows (| a | b | ... split by |-)."""
    row = []
    for line in text.splitlines():
        line = line.strip()
        if line == "|-":
            if row:
                yield row
            row = []
        elif line.startswith("|") and not line.startswith("|+") and not line.startswith("|-"):
            row.append(line[1:].strip())
    if row:
        yield row


def main():
    text = fetch(SOURCE_URL)
    noted = {}   # tid -> (platform, product_code)
    coded = {}   # tid -> product_code for every 00050000 row
    for fields in parse_rows(text):
        if len(fields) < 3:
            continue
        m = re.fullmatch(r"00050000-([0-9A-Fa-f]{8})", fields[0])
        if not m:
            continue
        tid = 0x00050000_00000000 | int(m.group(1), 16)
        code = fields[2] if len(fields) > 2 else ""
        if not re.fullmatch(r"WUP-[NP]-[A-Z0-9]{4}", code or ""):
            code = ""
        if code:
            coded[tid] = code
        note = next((f for f in fields if f.startswith("Virtual Console (")), "")
        vm = re.fullmatch(r"Virtual Console \(([^)]+)\)", note)
        if vm and vm.group(1) in NORMALIZE:
            noted[tid] = (NORMALIZE[vm.group(1)], code)

    # Derive code-prefix -> platform by majority vote over noted rows.
    # Two letters are needed: on Wii U both GBA and PC Engine codes start
    # with P, split by the second letter (PN/PP = PC Engine).
    votes2 = defaultdict(Counter)
    votes1 = defaultdict(Counter)
    for platform, code in noted.values():
        if code:
            votes2[code[6:8]][platform] += 1
            votes1[code[6]][platform] += 1
    prefix_map = {p: c.most_common(1)[0][0] for p, c in votes2.items()}
    letter_map = {p: c.most_common(1)[0][0] for p, c in votes1.items()}

    def classify(code):
        if not code:
            return None
        return prefix_map.get(code[6:8]) or letter_map.get(code[6])

    result = {}
    conflicts = []
    for tid, (platform, code) in noted.items():
        result[tid] = platform
        if code and classify(code) != platform:
            conflicts.append((tid, code, platform, classify(code)))

    letter_only = 0
    for tid, code in coded.items():
        if tid not in result and classify(code) is not None:
            result[tid] = classify(code)
            letter_only += 1

    counts = Counter(result.values())
    print(f"noted rows: {len(noted)}, letter-only rows: {letter_only}, total VC: {len(result)}")
    print("by platform:", dict(counts))
    print("prefix map derived:", prefix_map)
    if conflicts:
        print(f"WARNING: {len(conflicts)} rows where note and product-code letter disagree (note wins):")
        for tid, code, platform, letter_platform in conflicts:
            print(f"  {tid:016X} {code}: note={platform} letter={letter_platform}")

    lines = [
        "package wiiudownloader",
        "",
        "// Code generated by scripts/grab_vc_platforms.py. DO NOT EDIT.",
        "//",
        f"// Source: WiiUBrew title database ({SOURCE_URL})",
        f"// Entries: {len(result)} Virtual Console titles "
        f"({len(noted)} from explicit 'Virtual Console (...)' notes, "
        f"{letter_only} from product-code letter cross-check, "
        f"{len(conflicts)} note/letter conflicts resolved in favour of the note).",
        "",
        "var vcPlatformByTitleID = map[uint64]VCPlatform{",
    ]
    # (replaced below: the table is assigned in init() so the file is
    # optional at build time)
    lines = lines[:-1] + [
        "func init() {",
        "\tvcPlatformByTitleID = map[uint64]VCPlatform{",
    ]
    for tid in sorted(result):
        lines.append(f"\t\t0x{tid:016X}: {GO_NAME[result[tid]]},")
    lines.append("\t}")
    lines.append("}")
    with open(OUT_PATH, "w", encoding="utf-8") as f:
        f.write("\n".join(lines) + "\n")
    print(f"wrote {OUT_PATH}")
    if "--json" in sys.argv:
        data = {f"{tid:016X}": result[tid] for tid in sorted(result)}
        with open("vcplatforms.json", "w", encoding="utf-8") as f:
            json.dump(data, f, indent=1, sort_keys=True)
            f.write("\n")
        print("wrote vcplatforms.json")
    return 0


if __name__ == "__main__":
    sys.exit(main())
