from __future__ import annotations

import os
import re
import subprocess
from typing import Callable, List, Optional

ABSOLUTE_PATH_PREFIXES = ("/opt/homebrew", "/usr/local", "/opt/local")


def _run(cmd: str, run_fn: Optional[Callable[[str], object]] = None) -> subprocess.CompletedProcess:
    if run_fn is not None:
        run_fn(cmd)
    return subprocess.run(cmd, shell=True, capture_output=True, text=True)


def _run_checked(cmd: str, run_fn: Optional[Callable[[str], object]] = None) -> None:
    res = _run(cmd, run_fn)
    if res.returncode != 0:
        raise RuntimeError(f"command failed ({res.returncode}): {cmd}\n{res.stderr.strip()}")


def get_absolute_deps(binary_path: str, run_fn: Optional[Callable[[str], object]] = None) -> List[str]:
    res = _run(f'otool -L "{binary_path}"', run_fn)
    if res.returncode != 0:
        return []
    deps: List[str] = []
    for line in res.stdout.split("\n"):
        line = line.strip()
        # otool prints a "<path> (architecture arch):" header per slice for a
        # universal binary; only real deps carry the compatibility version.
        match = re.match(r"^(.+?)\s+\(compatibility version", line)
        if not match:
            continue
        dep_path = match.group(1).strip()
        if any(dep_path.startswith(p) for p in ABSOLUTE_PATH_PREFIXES):
            deps.append(dep_path)
    return deps


def get_rpath_deps(binary_path: str, run_fn: Optional[Callable[[str], object]] = None) -> List[str]:
    res = _run(f'otool -L "{binary_path}"', run_fn)
    if res.returncode != 0:
        return []
    deps: List[str] = []
    own_name = os.path.basename(binary_path)
    for line in res.stdout.split("\n"):
        line = line.strip()
        match = re.match(r"^(.+?)\s+\(compatibility version", line)
        if not match:
            continue
        dep_path = match.group(1).strip()
        # otool -L lists a library's own install name first; that is the
        # binary itself, not a dependency it resolves.
        if dep_path.startswith("@rpath/") and os.path.basename(dep_path) != own_name:
            deps.append(dep_path)
    return deps


def get_existing_rpaths(
    binary_path: str,
    run_fn: Optional[Callable[[str], object]] = None,
) -> List[str]:
    cmd = f'otool -l "{binary_path}"'
    if run_fn is not None:
        run_fn(cmd)
    res = subprocess.run(cmd, shell=True, capture_output=True, text=True)
    rpaths: List[str] = []
    if res.returncode != 0:
        return rpaths
    lines = res.stdout.split("\n")
    for i, line in enumerate(lines):
        if "cmd LC_RPATH" in line:
            for j in range(1, 5):
                if i + j < len(lines):
                    match = re.search(r"^\s*path\s+(\S+)", lines[i + j])
                    if match:
                        rpaths.append(match.group(1))
                        break
    return rpaths


def add_rpath_if_missing(
    binary_path: str,
    new_rpath: str,
    run_fn: Optional[Callable[[str], object]] = None,
) -> bool:
    if new_rpath in get_existing_rpaths(binary_path, run_fn):
        return False
    cmd = f'install_name_tool -add_rpath "{new_rpath}" "{binary_path}"'
    res = _run(cmd, run_fn)
    if res.returncode != 0:
        # Some dylibs (MacPorts' libiconv is the known case) have no header
        # room for another load command, so the rpath physically cannot be
        # added and install_name_tool exits 1. That only breaks the bundle
        # if the binary resolves a dependency through @rpath and has no
        # rpath of its own yet; a leaf library, or one already carrying an
        # rpath, loses nothing. Anything else stays fatal, and bundle
        # verification remains the final arbiter of what ships.
        if not get_rpath_deps(binary_path, run_fn) or get_existing_rpaths(binary_path, run_fn):
            print(f"Warning: could not add rpath {new_rpath} to {binary_path} "
                  f"(no header room); continuing without it")
            return False
        raise RuntimeError(f"command failed ({res.returncode}): {cmd}\n{res.stderr.strip()}")
    if new_rpath not in get_existing_rpaths(binary_path, run_fn):
        raise RuntimeError(f"rpath {new_rpath} still missing after -add_rpath on {binary_path}")
    return True


def rewrite_binary(
    binary_path: str,
    is_main_exe: bool = False,
    run_fn: Optional[Callable[[str], object]] = None,
) -> None:
    for dep in get_absolute_deps(binary_path, run_fn):
        basename = os.path.basename(dep)
        _run_checked(
            f'install_name_tool -change "{dep}" "@rpath/{basename}" "{binary_path}"',
            run_fn,
        )

    if not is_main_exe:
        basename = os.path.basename(binary_path)
        _run_checked(f'install_name_tool -id "@rpath/{basename}" "{binary_path}"', run_fn)

    if is_main_exe:
        add_rpath_if_missing(binary_path, "@executable_path/lib", run_fn)
    else:
        add_rpath_if_missing(binary_path, "@loader_path", run_fn)
        add_rpath_if_missing(binary_path, "@loader_path/..", run_fn)
