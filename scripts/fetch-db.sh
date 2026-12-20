#!/bin/sh
# Ensure a valid title database (db.go) sits in the current directory.
#
# The database comes from napi.v10lator.de, a small community host that
# intermittently answers with empty replies or broken HTTP/2 streams, so
# the fetch forces HTTP/1.1, retries each curl binary several times with
# a pause, then falls back to the other curl. Downloads land in a temp
# file and only move into place once they verify, so a failed run can
# never leave a partial database behind to be cached or built with.
#
# If a usable db.go is already present (restored from the CI cache, or
# transformed by an earlier build step in the same job) the fetch is
# skipped: the Wii U title catalog has been frozen since the eShop
# closed, so a recent copy is as good as a fresh one. Fails loudly if no
# copy can be obtained: a build without the title database must never
# slip through silently.
#
# Usage: scripts/fetch-db.sh [preferred-curl-binary]
set -u

URL="https://napi.v10lator.de/db?t=go"
UA="NUSspliBuilder/2.2"

# Raw downloads carry "var titleEntry ="; the build steps transform that
# in place into "TitleDatabase =", which is just as usable. The size floor
# rejects truncated copies that still contain the marker: the frozen
# catalog is ~328 KB, so anything under 300 KB is not the whole database.
MIN_DB_BYTES=300000
usable_db() {
    f=$1
    [ -s "$f" ] || return 1
    [ "$(wc -c < "$f" | tr -d ' ')" -ge $MIN_DB_BYTES ] || return 1
    grep -q 'var titleEntry =' "$f" || grep -q 'TitleDatabase =' "$f"
}

if usable_db db.go; then
    echo "fetch-db: usable db.go already present, skipping fetch"
    exit 0
fi

try_bin() {
    bin=$1
    command -v "$bin" >/dev/null 2>&1 || return 1
    attempt=1
    while [ $attempt -le 4 ]; do
        if "$bin" -4 --http1.1 --compressed --retry 3 --retry-delay 3 --retry-all-errors -Lo db.go.tmp -H "User-Agent: $UA" "$URL" && usable_db db.go.tmp; then
            mv db.go.tmp db.go
            return 0
        fi
        rm -f db.go.tmp
        echo "fetch-db: $bin attempt $attempt failed" >&2
        attempt=$((attempt + 1))
        sleep 15
    done
    return 1
}

first=${1:-curl}
second=curl
if [ "$first" = curl ]; then
    second=/usr/bin/curl
fi

try_bin "$first" || try_bin "$second" || {
    echo "fetch-db: all attempts failed" >&2
    exit 1
}
