#!/bin/sh
# Turns the binary built by get-dependencies.sh into an anylinux AppImage:
# quick-sharun bundles every library the app needs (GTK4, libadwaita, glib, the
# dynamic linker and libc) so the result runs on any distro, including musl ones.
set -eu

cd "$(dirname "$0")/../.."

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
#
# Both downloads are checksum-pinned: appimagetool comes from AppImageKit's
# rolling "continuous" release, so the hash is the pin (a republished tool
# fails here loudly instead of running unverified in a job that can publish
# releases), and the runtime is the static type2 runtime from the dated
# 20251108 release. The static runtime also removes the libfuse.so.2
# dependency the classic runtime has, which kept the image from starting
# at all on stock Ubuntu 24.04 / Debian 13 installs without FUSE 2.
case "$ARCH" in
x86_64)
	APPIMAGETOOL_SHA256=b90f4a8b18967545fda78a445b27680a1642f1ef9488ced28b65398f2be7add2
	RUNTIME_SHA256=2fca8b443c92510f1483a883f60061ad09b46b978b2631c807cd873a47ec260d
	;;
aarch64)
	APPIMAGETOOL_SHA256=a48972e5ae91c944c5a7c80214e7e0a42dd6aa3ae979d8756203512a74ff574d
	RUNTIME_SHA256=00cbdfcf917cc6c0ff6d3347d59e0ca1f7f45a6df1a428a0d6d8a78664d87444
	;;
*)
	echo "ERROR: no pinned appimagetool/runtime for arch $ARCH" >&2
	exit 1
	;;
esac

TOOLS_TMP=$(mktemp -d)
curl -fsSL -o "$TOOLS_TMP/appimagetool.AppImage" \
	"https://github.com/AppImage/AppImageKit/releases/download/continuous/appimagetool-$ARCH.AppImage"
curl -fsSL -o "$TOOLS_TMP/runtime" \
	"https://github.com/AppImage/type2-runtime/releases/download/20251108/runtime-$ARCH"
echo "$APPIMAGETOOL_SHA256  $TOOLS_TMP/appimagetool.AppImage" | sha256sum -c - >/dev/null
echo "$RUNTIME_SHA256  $TOOLS_TMP/runtime" | sha256sum -c - >/dev/null
chmod +x "$TOOLS_TMP/appimagetool.AppImage"
if ! (cd "$TOOLS_TMP" && ./appimagetool.AppImage --appimage-extract) >"$TOOLS_TMP/extract.log" 2>&1; then
	cat "$TOOLS_TMP/extract.log" >&2
	echo "ERROR: could not extract the pinned appimagetool" >&2
	exit 1
fi
mkdir -p "$OUTPATH"
# A .zsync left over from an earlier run must never satisfy the checks
# below; only a file produced by this run counts.
rm -f "./$OUTNAME.zsync" "$OUTPATH/$OUTNAME.zsync"
"$TOOLS_TMP/squashfs-root/AppRun" \
	--runtime-file "$TOOLS_TMP/runtime" \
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
