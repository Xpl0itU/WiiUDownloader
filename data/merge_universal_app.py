import os
import subprocess
import shutil
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from bundle_libs import verify_bundle
from bundle_paths import rewrite_binary
from theme_compat import install_adwaita_compat_aliases


def run_lipo(output_path, input_paths):
    """Runs lipo to create a universal binary."""
    cmd = ["lipo", "-create"] + input_paths + ["-output", output_path]
    print(f"Running: {' '.join(cmd)}")
    subprocess.check_call(cmd)


def parse_loaders_cache(cache_text):
    """Split a loaders.cache into {loader basename: entry block}.

    Each entry block starts with the quoted loader path; the header comment
    block does not, so it drops out naturally.
    """
    entries = {}
    for block in cache_text.split("\n\n"):
        block = block.strip("\n")
        if not block.strip():
            continue
        first_line = block.splitlines()[0].strip()
        if not first_line.startswith('"'):
            continue
        entries[os.path.basename(first_line.strip('"'))] = block
    return entries


def rewrite_output_loaders_cache(output_app, source_apps):
    """Write the union of both legs' loaders.cache into the universal app.

    The output starts as a copy of one leg, so its shipped cache describes
    only that leg's loaders. The legs do not ship identical sets (different
    providers name and include loaders differently), so entries from both
    caches are required for every bundled loader to work on both archs.
    Entry paths are already @executable_path-relative in both legs.
    """
    merged = {}
    for app in source_apps:
        cache_path = os.path.join(app, "Contents", "Resources", "loaders.cache")
        if not os.path.exists(cache_path):
            continue
        with open(cache_path, "r", encoding="utf-8") as f:
            for name, block in parse_loaders_cache(f.read()).items():
                merged.setdefault(name, block)

    out_cache = os.path.join(output_app, "Contents", "Resources", "loaders.cache")
    if not merged:
        if os.path.exists(out_cache):
            os.remove(out_cache)
        print("Warning: no loaders.cache in either leg; shipping none")
        return

    header = (
        "# GdkPixbuf Image Loader Modules file\n"
        "# Automatically generated file, do not edit\n"
        "# Merged from both architecture bundles by merge_universal_app.py\n"
        "#\n\n"
    )
    with open(out_cache, "w", encoding="utf-8") as f:
        f.write(header)
        for name in sorted(merged):
            f.write(merged[name] + "\n\n")
    print(f"Merged loaders.cache: {len(merged)} loaders from {len(source_apps)} bundles")


def install_output_theme_aliases(output_app):
    adwaita_dir = os.path.join(output_app, "Contents", "Resources", "share", "icons", "Adwaita")
    if os.path.isdir(adwaita_dir):
        install_adwaita_compat_aliases(adwaita_dir)


def merge_apps(intel_app, arm_app, output_app):
    """Merges an Intel .app and an ARM .app into a Universal .app."""

    if os.path.exists(output_app):
        shutil.rmtree(output_app)

    # Copy the ARM app as the base for the Universal app (arbitrary choice, mostly same resources)
    print(f"Copying {arm_app} to {output_app}...")
    shutil.copytree(arm_app, output_app, symlinks=True)

    # Walk through the bundle to find binaries to merge
    # We mainly care about the main executable and dylibs in Contents/MacOS and Contents/MacOS/lib

    # Path to the main executable setup
    executable_name = "WiiUDownloader"  # Known from create_bundle.py

    # 1. Merge the main executable
    intel_exe = os.path.join(intel_app, "Contents", "MacOS", executable_name)
    arm_exe = os.path.join(arm_app, "Contents", "MacOS", executable_name)
    out_exe = os.path.join(output_app, "Contents", "MacOS", executable_name)

    if os.path.exists(intel_exe) and os.path.exists(arm_exe):
        print(f"Merging main executable: {executable_name}")
        run_lipo(out_exe, [intel_exe, arm_exe])
        # Ensure executable permissions
        os.chmod(out_exe, 0o755)
    else:
        print(f"Error: Main executable not found in one of the bundles.")
        sys.exit(1)

    # 2. Merge dylibs in Contents/MacOS/lib
    # dylibbundler puts them there.
    intel_lib_dir = os.path.join(intel_app, "Contents", "MacOS", "lib")
    arm_lib_dir = os.path.join(arm_app, "Contents", "MacOS", "lib")
    out_lib_dir = os.path.join(output_app, "Contents", "MacOS", "lib")

    if os.path.exists(intel_lib_dir) and os.path.exists(arm_lib_dir):
        # We assume both have roughly the same libs. We iterate over the output dir (copied from ARM)
        for root, dirs, files in os.walk(out_lib_dir):
            for file in files:
                if file.endswith(".dylib") or file.endswith(".so"):
                    rel_path = os.path.relpath(os.path.join(root, file), out_lib_dir)
                    intel_dylib = os.path.join(intel_lib_dir, rel_path)
                    arm_dylib = os.path.join(arm_lib_dir, rel_path)

                    if os.path.exists(intel_dylib) and os.path.exists(arm_dylib):
                        print(f"Merging binary: {rel_path}")
                        # Overwrite the one in output_app (which is currently just the ARM one)
                        out_dylib = os.path.join(root, file)
                        try:
                            run_lipo(out_dylib, [intel_dylib, arm_dylib])
                        except subprocess.CalledProcessError:
                            # Shipping the surviving single-arch copy would
                            # pass every name-based bundle check and only
                            # fail on the other architecture's machines.
                            print(
                                f"ERROR: lipo failed for {rel_path}; refusing to ship a single-arch binary in the universal bundle",
                                file=sys.stderr,
                            )
                            sys.exit(1)
                    else:
                        print(f"Warning: {rel_path} missing in one architecture.")
        # The walk above only sees files the ARM bundle has. A dylib that
        # only the Intel bundle carries (the two legs' dependency sets are
        # not identical: different providers, different backends) would
        # never reach the output, and the Intel slice would point at a
        # library the bundle does not have. Copy those in as-is: the file
        # stays single-arch, but only the Intel slice references it.
        for root, dirs, files in os.walk(intel_lib_dir):
            for file in files:
                if file.endswith(".dylib") or file.endswith(".so"):
                    rel_path = os.path.relpath(os.path.join(root, file), intel_lib_dir)
                    out_dylib = os.path.join(out_lib_dir, rel_path)
                    if not os.path.exists(out_dylib):
                        print(f"Copying Intel-only binary: {rel_path}")
                        os.makedirs(os.path.dirname(out_dylib), exist_ok=True)
                        shutil.copy2(os.path.join(root, file), out_dylib, follow_symlinks=False)
    else:
        print("No lib directory found, skipping dylib merge.")

    rewrite_output_loaders_cache(output_app, [intel_app, arm_app])
    install_output_theme_aliases(output_app)

    out_macos = os.path.join(output_app, "Contents", "MacOS")
    print("Defensively rewriting universal load commands...")
    rewrite_binary(out_exe, is_main_exe=True, run_fn=print)
    for root, _dirs, files in os.walk(out_macos):
        for f in files:
            if f.endswith(".dylib") or f.endswith(".so"):
                rewrite_binary(os.path.join(root, f), is_main_exe=False, run_fn=print)

    # A dylib present in only one slice is kept as-is above, so the merged app can
    # end up loading something the bundle does not have. Fail before the DMG.
    verify_bundle(out_exe, out_macos)

    # Ad-hoc code signing (lipo strips signatures, macOS SIP requires signed dlopen'd code)
    print("Signing universal app...")
    sign_failures = []
    for root, dirs, files in os.walk(out_macos):
        for f in sorted(files):
            if f.endswith(".so") or f.endswith(".dylib"):
                p = os.path.join(root, f)
                res = subprocess.run(["codesign", "--sign", "-", "--force", "--timestamp=none", p],
                                     capture_output=True, text=True)
                if res.returncode != 0:
                    sign_failures.append(f"{p}: {res.stderr.strip()}")
    res = subprocess.run(["codesign", "--sign", "-", "--force", "--timestamp=none", out_exe],
                         capture_output=True, text=True)
    if res.returncode != 0:
        sign_failures.append(f"main exe: {res.stderr.strip()}")
    res = subprocess.run(["codesign", "--sign", "-", "--force", "--deep", "--timestamp=none", output_app],
                         capture_output=True, text=True)
    if res.returncode != 0:
        sign_failures.append(f"bundle: {res.stderr.strip()}")
    if sign_failures:
        print("=== Code signing FAILED ===", file=sys.stderr)
        for failure in sign_failures:
            print(f"  could not sign: {failure}", file=sys.stderr)
        sys.exit(1)
    print("Code signing complete")

    print(f"Universal app created at {output_app}")


if __name__ == "__main__":
    if len(sys.argv) != 4:
        print(
            "Usage: python3 merge_universal_app.py <intel_app_path> <arm_app_path> <output_app_path>"
        )
        sys.exit(1)

    intel_path = sys.argv[1]
    arm_path = sys.argv[2]
    out_path = sys.argv[3]

    merge_apps(intel_path, arm_path, out_path)
