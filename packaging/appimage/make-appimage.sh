#!/bin/sh
# Turns the binary built by get-dependencies.sh into an anylinux AppImage:
# quick-sharun bundles every library the app needs (GTK4, libadwaita, glib, the
# dynamic linker and libc) so the result runs on any distro, including musl ones.
set -eu

cd "$(dirname "$0")/../.."

ARCH=$(uname -m)
VERSION="${VERSION:-3.4}"
export ARCH VERSION

export OUTPATH=./dist
export OUTNAME="WiiUDownloader-Linux-$ARCH.AppImage"
export ICON=./data/WiiUDownloader.png
export DESKTOP=./packaging/appimage/WiiUDownloader.desktop

# Ships the optional self-updater and the zsync info it checks against.
export ADD_HOOKS="self-updater.hook"
export UPINFO="gh-releases-zsync|Xpl0itU|WiiUDownloader|latest|WiiUDownloader-Linux-$ARCH.AppImage.zsync"

# Sets WM_CLASS so the launcher picks up the bundled icon.
export GTK_CLASS_FIX=1

# Load host GPU drivers at runtime instead of bundling Mesa.
export USE_HOST_DRIVERS=1

quick-sharun /usr/bin/wiiudownloader

# quick-sharun writes a SquashFS metadata sidecar by default, so SquashFS-only
# tooling can read the DwarFS AppImage while keeping uruntime's no-FUSE
# fallback. See https://github.com/pkgforge-dev/Anylinux-AppImages/pull/1066
# A .zsync left over from an earlier run must never satisfy the checks below;
# only a file produced by this run counts.
rm -f "./$OUTNAME.zsync" "$OUTPATH/$OUTNAME.zsync"
quick-sharun --make-appimage

# The self-updater can only update from the .zsync, so a release without it is
# a broken release. quick-sharun normally emits it from UPINFO; make it anyway
# if it did not, then fail rather than publish an AppImage that cannot update.
appimage=$(echo ./dist/*.AppImage)
if [ ! -f "$appimage.zsync" ]; then
	echo "quick-sharun produced no .zsync, generating one with zsyncmake..."
	zsyncmake -u "${appimage##*/}" "$appimage"
fi
if [ ! -f "$appimage.zsync" ]; then
	echo "ERROR: $appimage.zsync is missing; the self-updater would never find an update" >&2
	exit 1
fi
# Existence is not enough: the .zsync must describe the image just packed.
# Its control file records the target's SHA-1; a stale or foreign .zsync
# would break self-update for every user of the release.
zsync_sha=$(grep -a '^SHA-1:' "$appimage.zsync" | head -1 | awk '{print $2}')
image_sha=$(sha1sum "$appimage" | awk '{print $1}')
if [ -z "$zsync_sha" ] || [ "$zsync_sha" != "$image_sha" ]; then
	echo "ERROR: $appimage.zsync does not describe the produced AppImage (SHA-1 mismatch)" >&2
	exit 1
fi

# Actually run the AppImage; the container has xvfb from the anylinux setup.
quick-sharun --test ./dist/*.AppImage
