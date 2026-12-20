#!/bin/sh
# Runs inside the pkgforge Arch container (see .github/workflows/linux.yml).
# The binary is built here on purpose: quick-sharun bundles the libraries this
# container ships, so the binary has to be linked against them.
set -eu

echo "Installing build dependencies..."
echo "---------------------------------------------------------------"
pacman -Syu --noconfirm --needed \
    base-devel \
    curl \
    git \
    pkgconf \
    gtk4 \
    libadwaita \
    librsvg \
    gdk-pixbuf2 \
    glib2 \
    adwaita-icon-theme \
    hicolor-icon-theme \
    gobject-introspection \
    zsync

echo "Installing pinned Go 1.27.5..."
echo "---------------------------------------------------------------"
# Every other channel pins Go 1.27.5; Arch's rolling go package made this
# the one build whose toolchain drifted on its own.
case "$(uname -m)" in
    x86_64)  GO_ARCH=amd64; GO_SHA256=174b28eaedab04ef98bf14ee72d24122d14f66fcde618c76028b61d9f88fff91 ;;
    aarch64) GO_ARCH=arm64; GO_SHA256=6646f0fca41f88090aef3ebbfc2b93a80b33c329f16f8a140302809eea0ebbdb ;;
    *) echo "unsupported arch: $(uname -m)" >&2; exit 1 ;;
esac
curl -fsSLO "https://go.dev/dl/go1.27.5.linux-${GO_ARCH}.tar.gz"
echo "${GO_SHA256}  go1.27.5.linux-${GO_ARCH}.tar.gz" | sha256sum -c -
tar -C /usr/local -xzf "go1.27.5.linux-${GO_ARCH}.tar.gz"
rm "go1.27.5.linux-${GO_ARCH}.tar.gz"
export PATH="/usr/local/go/bin:$PATH"

echo "Installing debloated packages..."
echo "---------------------------------------------------------------"
get-debloated-pkgs --add-common --prefer-nano

echo "Building WiiUDownloader..."
echo "---------------------------------------------------------------"
cd "$(dirname "$0")/../.."

sh scripts/fetch-db.sh
if grep -q 'var titleEntry =' db.go; then
    if grep -q 'type TitleEntry struct' db.go; then
        sed -i '/type TitleEntry struct/,/}/d' db.go
    fi
    sed -i 's/var titleEntry =/func init() { TitleDatabase =/' db.go
    echo '}' >> db.go
fi

go build -C cmd/WiiUDownloader -o /usr/bin/wiiudownloader .