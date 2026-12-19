#!/bin/sh
# Fetch the title database (db.go) from napi.v10lator.de into the current
# directory. The host is a small community server that intermittently
# answers with empty replies or broken HTTP/2 streams, so force HTTP/1.1,
# retry each curl binary several times with a pause, then fall back to
# the other curl. Fails loudly if every attempt fails: a build without
# the title database must never slip through silently.
#
# Usage: scripts/fetch-db.sh [preferred-curl-binary]
set -u

URL="https://napi.v10lator.de/db?t=go"
UA="NUSspliBuilder/2.2"

try_bin() {
    bin=$1
    command -v "$bin" >/dev/null 2>&1 || return 1
    attempt=1
    while [ $attempt -le 4 ]; do
        if "$bin" -4 --http1.1 --compressed --retry 3 --retry-delay 3 --retry-all-errors -Lo db.go -H "User-Agent: $UA" "$URL" && [ -s db.go ]; then
            return 0
        fi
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
