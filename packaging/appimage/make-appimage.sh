#!/bin/sh
# Turns the binary built by get-dependencies.sh into an anylinux AppImage:
# quick-sharun bundles every library the app needs (GTK4, libadwaita, glib, the
# dynamic linker and libc) so the result runs on any distro, including musl ones.
set -eu

ARCH=$(uname -m)
VERSION="${VERSION:-3.2}"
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

quick-sharun /usr/bin/wiiudownloader

# quick-sharun's bundled appimagetool only writes DwarFS images, which
# SquashFS-only tooling (e.g. the AppImageHub catalog) cannot read, so pack
# the AppDir built above with the classic AppImageKit appimagetool instead:
# same payload, plain SquashFS image. The AppDir already has the desktop
# entry and icon at its root from the quick-sharun run. No FUSE inside the
# container, so appimagetool itself is extracted before use.
APPIMAGETOOL_TMP=$(mktemp -d)
curl -fsSL -o "$APPIMAGETOOL_TMP/appimagetool.AppImage" \
	"https://github.com/AppImage/AppImageKit/releases/download/continuous/appimagetool-$ARCH.AppImage"
chmod +x "$APPIMAGETOOL_TMP/appimagetool.AppImage"
(cd "$APPIMAGETOOL_TMP" && ./appimagetool.AppImage --appimage-extract >/dev/null 2>&1)
mkdir -p "$OUTPATH"
"$APPIMAGETOOL_TMP/squashfs-root/AppRun" \
	--updateinformation "$UPINFO" ./AppDir "$OUTPATH/$OUTNAME"

# The self-updater can only update from the .zsync, so a release without it is
# a broken release. appimagetool normally emits it from UPINFO; make it anyway
# if it did not, then fail rather than publish an AppImage that cannot update.
appimage=$(echo ./dist/*.AppImage)
# Both appimagetool and zsyncmake write the .zsync into the working
# directory instead of next to the AppImage; move it where it belongs.
if [ ! -f "$appimage.zsync" ] && [ -f "./$OUTNAME.zsync" ]; then
	mv "./$OUTNAME.zsync" "$appimage.zsync"
fi
if [ ! -f "$appimage.zsync" ]; then
	echo "appimagetool produced no .zsync, generating one with zsyncmake..."
	zsyncmake -u "${appimage##*/}" "$appimage"
	if [ ! -f "$appimage.zsync" ] && [ -f "./$OUTNAME.zsync" ]; then
		mv "./$OUTNAME.zsync" "$appimage.zsync"
	fi
fi
if [ ! -f "$appimage.zsync" ]; then
	echo "ERROR: $appimage.zsync is missing; the self-updater would never find an update" >&2
	exit 1
fi

# Actually run the AppImage; the container has xvfb from the anylinux setup.
quick-sharun --test ./dist/*.AppImage
