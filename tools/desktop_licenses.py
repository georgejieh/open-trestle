"""Write the licence texts of the Rust crates linked into the desktop app.

Run from the repository root after the crates are downloaded, for example by
`cargo fetch` in desktop/:

    python3 tools/desktop_licenses.py          # writes THIRD_PARTY_LICENSES/desktop/LICENSES.txt
    python3 tools/desktop_licenses.py --check  # fails if that file is out of date

A crate counts as linked when the app reaches it through normal dependencies
on Linux or Windows, as `cargo tree` resolves them. Build scripts, procedural
macros and what only they use run while building, so they are left out. The
licence texts are the files each crate publishes, read from the cargo
registry through `cargo metadata`. For a crate that publishes none, the texts
come from THIRD_PARTY_LICENSES/desktop/supplied/<crate>-<version>/.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import re
import subprocess
import sys
from pathlib import Path

REPOSITORY = Path(__file__).resolve().parent.parent
MANIFEST = REPOSITORY / "desktop" / "Cargo.toml"
LICENSES = REPOSITORY / "THIRD_PARTY_LICENSES" / "desktop"
OUTPUT = LICENSES / "LICENSES.txt"
SUPPLIED = LICENSES / "supplied"
PLATFORMS = ("x86_64-unknown-linux-gnu", "x86_64-pc-windows-msvc")
LICENSE_NAME = re.compile(r"^(licen[cs]e|copying|copyright|notice|unlicense)([-_.].*)?$", re.IGNORECASE)
RULE = "=" * 78

HEADER = """\
Open Trestle desktop app: third-party Rust crates

The desktop app links the Rust crates listed below. Each section after the
list holds the licence and notice files of the named crates, as their
packages publish them. A text marked (supplied) is of a crate that publishes
none; THIRD_PARTY_LICENSES/desktop/supplied/SOURCES.txt in the source tree
says where it comes from.

Written by tools/desktop_licenses.py from desktop/Cargo.lock; do not edit.
"""


def _cargo(*arguments: str) -> str:
    return subprocess.run(
        ["cargo", *arguments, "--locked", "--manifest-path", str(MANIFEST)],
        check=True, capture_output=True, text=True,
    ).stdout


def parse_tree(output: str) -> set[tuple[str, str]]:
    """The registry crates in `cargo tree --prefix none -f {p}` output.

    The first line is the app itself. A crate already listed ends in "(*)".
    """
    crates = set()
    for line in output.splitlines()[1:]:
        fields = line.split()
        if not fields:
            continue
        if len(fields) < 2 or not fields[1].startswith("v") or any(field != "(*)" for field in fields[2:]):
            raise ValueError(f"unexpected cargo tree line: {line!r}")
        crates.add((fields[0], fields[1][1:]))
    return crates


def linked() -> set[tuple[str, str]]:
    crates: set[tuple[str, str]] = set()
    for platform in PLATFORMS:
        crates |= parse_tree(_cargo(
            "tree", "--edges", "normal,no-proc-macro", "--target", platform, "--prefix", "none", "--format", "{p}",
        ))
    return crates


def license_files(package: dict) -> list[tuple[str, Path]]:
    """The licence files of a package, each with the name it is shown under."""
    folder = Path(package["manifest_path"]).parent
    files = {path for path in folder.iterdir() if path.is_file() and LICENSE_NAME.match(path.name)}
    if (folder / "LICENSES").is_dir():
        files.update(path for path in (folder / "LICENSES").iterdir() if path.is_file())
    if package.get("license_file") and (folder / package["license_file"]).is_file():
        files.add(folder / package["license_file"])
    named = {(path.relative_to(folder).as_posix() if path.is_relative_to(folder) else path.name, path) for path in files}
    if not named:
        supplied = SUPPLIED / f"{package['name']}-{package['version']}"
        if supplied.is_dir():
            named = {(f"{path.name} (supplied)", path) for path in supplied.iterdir() if path.is_file()}
    return sorted(named)


def read_text(path: Path) -> str:
    """The text with Unix line ends and without trailing spaces."""
    text = path.read_bytes().decode("utf-8", errors="replace").lstrip("﻿")
    lines = text.replace("\r\n", "\n").split("\n")
    return "\n".join(line.rstrip(" \t\r") for line in lines).strip("\n") + "\n"


def render(packages: list[dict]) -> str:
    """The combined file. Crates whose files are the same share a section."""
    index = []
    sections: dict[str, tuple[list[str], list[tuple[str, str]]]] = {}
    missing = []
    for package in sorted(packages, key=lambda item: (item["name"], item["version"])):
        label = f"{package['name']} {package['version']}"
        index.append(f"  {label}  ({package.get('license') or 'see its files'})")
        files = [(name, read_text(path)) for name, path in license_files(package)]
        if not files:
            missing.append(label)
            continue
        key = hashlib.sha256(json.dumps(files).encode()).hexdigest()
        sections.setdefault(key, ([], files))[0].append(label)
    if missing:
        raise ValueError(
            "these crates publish no licence file; add their texts to "
            "THIRD_PARTY_LICENSES/desktop/supplied/<crate>-<version>/: " + ", ".join(missing)
        )
    parts = [HEADER, f"\nCrates ({len(index)})\n\n", "\n".join(index) + "\n"]
    for labels, files in sorted(sections.values(), key=lambda section: section[0]):
        parts.append(f"\n{RULE}\n" + "\n".join(labels) + f"\n{RULE}\n")
        for name, text in files:
            parts.append(f"\n--- {name} ---\n\n{text}")
    return "".join(parts)


def collect() -> list[dict]:
    crates = linked()
    packages = {
        (package["name"], package["version"]): package
        for package in json.loads(_cargo("metadata", "--format-version", "1"))["packages"]
    }
    unknown = sorted(crates - packages.keys())
    if unknown:
        raise ValueError(f"cargo tree names crates that cargo metadata does not: {unknown}")
    return [packages[crate] for crate in crates]


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--check", action="store_true", help="fail if the committed file is out of date")
    arguments = parser.parse_args(argv)
    text = render(collect())
    if arguments.check:
        if not OUTPUT.is_file() or OUTPUT.read_text(encoding="utf-8") != text:
            print(f"{OUTPUT.relative_to(REPOSITORY)} is out of date: run python3 tools/desktop_licenses.py", file=sys.stderr)
            return 1
        return 0
    OUTPUT.parent.mkdir(parents=True, exist_ok=True)
    OUTPUT.write_text(text, encoding="utf-8", newline="\n")
    return 0


if __name__ == "__main__":
    sys.exit(main())
