#!/usr/bin/env bash
# Set the release version, and the Flatpak release date.
#
#   scripts/set-version.sh 3.1              # date defaults to today
#   scripts/set-version.sh 3.1 2026-10-01
#
# The version is written to every declaration, because the app has no single
# source for it: the Windows version resource, the macOS Info.plist, the Flatpak
# metainfo, the APP_VERSION constant in main.go and the VERSION default in both
# build scripts. The date goes to the Flatpak <release> only.
set -euo pipefail

usage() {
    echo "usage: $(basename "$0") <version> [date]" >&2
    exit 2
}

[ $# -ge 1 ] && [ $# -le 2 ] || usage

version=$1
date=${2:-$(date +%F)}

# The Windows resource needs an X.Y[.Z[.W]] core; a suffix like -Beta1 is kept in
# the app's own version string but cannot be part of the numeric tuple.
if ! [[ $version =~ ^[0-9]+(\.[0-9]+)*([-+][0-9A-Za-z.]+)?$ ]]; then
    echo "not a version: ${version}" >&2
    exit 2
fi
if ! [[ $date =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}$ ]]; then
    echo "not a date (want YYYY-MM-DD): ${date}" >&2
    exit 2
fi

cd "$(cd "$(dirname "$0")/.." && pwd)"

python3 - "$version" "$date" <<'PY'
import json
import plistlib
import re
import sys
import xml.etree.ElementTree as ET

version, date = sys.argv[1], sys.argv[2]

# Every change is staged in memory first and written only once all of
# them are known to apply: a pattern that has drifted used to abort the
# bump halfway, leaving the tree half on the old version and half on the
# new one.
staged = {}


def stage_text(path):
    if path not in staged:
        with open(path) as f:
            staged[path] = f.read()
    return staged[path]


def patch(path, pattern, replacement, count=1, last=False):
    text = stage_text(path)
    if last:
        matches = list(re.finditer(pattern, text))
        if len(matches) < count:
            raise SystemExit(f"{path}: expected {count} match(es), found {len(matches)}")
        match = matches[-count]
        text = text[: match.start()] + match.expand(replacement) + text[match.end() :]
    else:
        text, done = re.subn(pattern, replacement, text, count=count)
        if done != count:
            raise SystemExit(f"{path}: expected {count} match(es), found {done}")
    staged[path] = text


# Windows version resource.
numeric = [int(p) for p in re.split(r"[-+]", version)[0].split(".")]
padded = numeric + [0] * (4 - len(numeric))
display = ".".join(str(p) for p in padded[:3])
path = "cmd/WiiUDownloader/versioninfo.json"
info = json.loads(stage_text(path))
fixed = dict(zip(("Major", "Minor", "Patch", "Build"), padded[:4]))
info["FixedFileInfo"]["FileVersion"] = fixed
info["FixedFileInfo"]["ProductVersion"] = fixed
info["StringFileInfo"]["FileVersion"] = display
info["StringFileInfo"]["ProductVersion"] = display
staged[path] = json.dumps(info, indent=4) + "\n"

patch("cmd/WiiUDownloader/main.go", r'(APP_VERSION\s*=\s*")[^"]*(")', rf"\g<1>{version}\g<2>")

# macOS bundle: key-scoped so the copyright string and the two version strings
# cannot be confused with each other.
path = "data/Info.plist"
patch(path, r"(<key>CFBundleGetInfoString</key>\s*<string>)[^<]+(</string>)",
      rf"\g<1>{version}, Copyright 2022-2026 Xpl0itU\g<2>")
patch(path, r"(<key>CFBundleShortVersionString</key>\s*<string>)[^<]+(</string>)", rf"\g<1>{version}\g<2>")
patch(path, r"(<key>CFBundleVersion</key>\s*<string>)[^<]+(</string>)", rf"\g<1>{version}\g<2>")

# Flatpak release: version and date.
patch("packaging/flatpak/io.github.xpl0itu.wiiudownloader.metainfo.xml",
      r'(<release version=")[^"]*(" date=")[^"]*(")', rf"\g<1>{version}\g<2>{date}\g<3>")

# Build-script defaults; a tag or an exported VERSION still wins at build time.
# Only the last default is rewritten: build-flatpak.sh starts with an empty
# VERSION="${VERSION:-}" that has to stay empty so the CI tag can fill it.
for path in ("scripts/build-flatpak.sh", "packaging/appimage/make-appimage.sh"):
    patch(path, r'VERSION="\$\{VERSION:-[^}]*\}"', f'VERSION="${{VERSION:-{version}}}"', last=True)

for path, text in staged.items():
    with open(path, "w") as f:
        f.write(text)

# Re-read every declaration and check the VALUE, not just that the file
# still parses: a half-bumped tree used to pass this step.
problems = []

with open("cmd/WiiUDownloader/versioninfo.json") as f:
    info = json.load(f)
if info["FixedFileInfo"]["FileVersion"] != fixed:
    problems.append("versioninfo.json FixedFileInfo.FileVersion disagrees")

with open("cmd/WiiUDownloader/main.go") as f:
    if not re.search(rf'APP_VERSION\s*=\s*"{re.escape(version)}"', f.read()):
        problems.append("main.go APP_VERSION disagrees")

with open("data/Info.plist", "rb") as f:
    plist = plistlib.load(f)
for key in ("CFBundleShortVersionString", "CFBundleVersion"):
    if plist.get(key) != version:
        problems.append(f"Info.plist {key} disagrees")

release = ET.parse("packaging/flatpak/io.github.xpl0itu.wiiudownloader.metainfo.xml").getroot().find(".//release")
if release is None or release.get("version") != version or release.get("date") != date:
    problems.append("metainfo release disagrees")

for path in ("scripts/build-flatpak.sh", "packaging/appimage/make-appimage.sh"):
    with open(path) as f:
        if f'VERSION="${{VERSION:-{version}}}"' not in f.read():
            problems.append(f"{path} VERSION default disagrees")

if problems:
    raise SystemExit("version bump verification failed: " + "; ".join(problems))
PY

echo "version ${version}, flatpak release date ${date}"
