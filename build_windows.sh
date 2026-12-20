#!/bin/bash
# Build WiiUDownloader for Windows inside MSYS2 (UCRT64).
# Mirrors .github/workflows/windows.yml so local builds and CI stay in sync.
#
#   ./build_windows.sh         build main.exe
#   ./build_windows.sh --run   build, then launch the executable
#   ./build_windows.sh --dist  build, then assemble dist/ and WiiUDownloader-Windows.zip
set -e

MODE="${1:-}"

GOPATH=$(go env GOPATH)
if command -v cygpath &> /dev/null; then
    GOPATH=$(cygpath -u "$GOPATH")
fi
export PATH=$PATH:$GOPATH/bin

if [ -z "$MSYSTEM_PREFIX" ]; then
    export MSYSTEM_PREFIX="/ucrt64"
fi

echo "Installing tools..."
go install github.com/josephspurrier/goversioninfo/cmd/goversioninfo@v1.7.0

if [ ! -f db.go ]; then
    echo "Fetching title database..."
    curl --compressed -Lo db.go -H "User-Agent: NUSspliBuilder/2.2" "https://napi.v10lator.de/db?t=go"
    if grep -q "var titleEntry =" db.go; then
        if grep -q "type TitleEntry struct" db.go; then
            sed -i '/type TitleEntry struct/,/}/d' db.go
        fi
        sed -i 's/var titleEntry =/func init() { TitleDatabase =/' db.go
        echo "}" >> db.go
    fi
fi

echo "Generating icon..."
if command -v magick &> /dev/null; then
    magick data/WiiUDownloader.png -define icon:auto-resize=256,128,64,48,32,16 cmd/WiiUDownloader/WiiUDownloader.ico
else
    echo "Warning: ImageMagick (magick) not found, icon generation skipped."
fi

echo "Building WiiUDownloader..."
# go generate feeds goversioninfo the .ico that the ImageMagick step above
# may have skipped; without the icon there is nothing to generate.
if [ -f cmd/WiiUDownloader/WiiUDownloader.ico ]; then
    (cd cmd/WiiUDownloader && go generate)
fi
(cd cmd/WiiUDownloader && GOARCH=amd64 go build -ldflags="-H=windowsgui" -o ../../main.exe .)

if [ "$MODE" = "--run" ]; then
    exec ./main.exe
fi

if [ "$MODE" != "--dist" ]; then
    echo "Build complete: main.exe"
    exit 0
fi

echo "Preparing distribution directory..."
rm -rf dist
mkdir -p dist/lib dist/share/icons dist/share/glib-2.0/schemas

echo "Copying dependencies..."
${MSYSTEM_PREFIX}/bin/ntldd -R main.exe | tr '\\' '/' | grep -io "$(cygpath -m ${MSYSTEM_PREFIX}).\+\.dll" | sort -u | cygpath -f - -u | xargs -I {} cp "{}" dist/

cp -r "${MSYSTEM_PREFIX}/lib/gdk-pixbuf-2.0" ./dist/lib/gdk-pixbuf-2.0

find dist/lib/gdk-pixbuf-2.0/2.10.0/loaders/ -name "*.dll" -print0 | xargs -0 -I {} ${MSYSTEM_PREFIX}/bin/ntldd -R "{}" | tr '\\' '/' | grep -io "$(cygpath -m ${MSYSTEM_PREFIX}).\+\.dll" | sort -u | cygpath -f - -u | xargs -I {} cp -n "{}" dist/ || true

cp -r "${MSYSTEM_PREFIX}/share/icons/"* ./dist/share/icons/
cp -r "${MSYSTEM_PREFIX}/share/glib-2.0/schemas/"* dist/share/glib-2.0/schemas/

echo "Compiling schemas and updating loaders..."
glib-compile-schemas.exe dist/share/glib-2.0/schemas/
gdk-pixbuf-query-loaders > dist/lib/gdk-pixbuf-2.0/2.10.0/loaders.cache
cp main.exe dist/WiiUDownloader.exe

echo "Verifying the bundle..."
# Mirror the CI verification: every DLL the exe and the pixbuf loaders
# need must be in dist/, and ntldd must not report any dependency as not
# found (those lines carry no path, so the copy greps above drop them).
missing=0
SYS32="$(cygpath -u "${WINDIR:-C:\\Windows}")/System32"
SYSWOW="$(cygpath -u "${WINDIR:-C:\\Windows}")/SysWOW64"
# Known Windows system components ntldd reaches through system
# libraries; they ship with Windows and are never bundle dependencies.
SYSTEM_DLLS=" azureattestmanager.dll azureattestnormal.dll hvsifiletrust.dll pdmutilities.dll wtdsensor.dll wpaxholder.dll wtdccm.dll "
for bin in main.exe dist/lib/gdk-pixbuf-2.0/2.10.0/loaders/*.dll; do
    while IFS= read -r dll; do
        if [ -f "$SYS32/$dll" ] || [ -f "$SYSWOW/$dll" ]; then
            continue
        fi
        case "$SYSTEM_DLLS" in
            *" $(echo "$dll" | tr '[:upper:]' '[:lower:]') "*) continue ;;
        esac
        echo "error: $dll was not found by ntldd (missing from the MSYS2 prefix)"
        missing=$((missing + 1))
    done < <(${MSYSTEM_PREFIX}/bin/ntldd -R "$bin" | awk '$2 == "=>" && $3 == "not" && tolower($1) !~ /^(api|ext)-ms-/ { print $1 }' | sort -u)
    while IFS= read -r dll; do
        base=$(basename "$dll")
        if [ ! -f "dist/$base" ]; then
            echo "error: $base is missing from the bundle"
            missing=$((missing + 1))
        fi
    done < <(${MSYSTEM_PREFIX}/bin/ntldd -R "$bin" | tr '\\' '/' | grep -io "$(cygpath -m ${MSYSTEM_PREFIX}).\+\.dll" | sort -u | cygpath -f - -u)
done
if [ "$missing" -ne 0 ]; then
    echo "Bundle verification failed: $missing missing DLL(s)"
    exit 1
fi

echo "Creating zip archive..."
cd dist
zip -9 -r ../WiiUDownloader-Windows.zip .
cd ..

echo "Package complete: WiiUDownloader-Windows.zip"