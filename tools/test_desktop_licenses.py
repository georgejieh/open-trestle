"""Tests for the desktop app's licence collection."""

import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import desktop_licenses

REPOSITORY = Path(__file__).resolve().parent.parent


def _package(root: Path, name: str, files: dict[str, str] | None = None, license: str = "MIT") -> dict:
    folder = root / f"{name}-1.0.0"
    folder.mkdir()
    (folder / "Cargo.toml").write_text("")
    for file, text in (files if files is not None else {"LICENSE": f"{name} licence\r\n"}).items():
        (folder / file).parent.mkdir(parents=True, exist_ok=True)
        (folder / file).write_text(text)
    return {
        "id": name, "name": name, "version": "1.0.0", "license": license, "license_file": None,
        "manifest_path": str(folder / "Cargo.toml"),
    }


class DesktopLicensesTest(unittest.TestCase):
    def test_reads_the_crates_from_cargo_tree(self):
        output = "open-trestle-desktop v0.1.0 (/src/desktop)\nserde v1.0.228\nlibc v0.2.177\n\nserde v1.0.228 (*)\n"
        self.assertEqual(desktop_licenses.parse_tree(output), {("serde", "1.0.228"), ("libc", "0.2.177")})
        with self.assertRaisesRegex(ValueError, "unexpected cargo tree line"):
            desktop_licenses.parse_tree(output + "forked v1.0.0 (https://example.com/forked)\n")

    def test_a_crate_without_licence_files_uses_the_supplied_texts(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            package = _package(root, "bare", files={})
            supplied = root / "supplied"
            (supplied / "bare-1.0.0").mkdir(parents=True)
            (supplied / "bare-1.0.0" / "LICENSE").write_text("from upstream\n")
            with patch.object(desktop_licenses, "SUPPLIED", supplied):
                text = desktop_licenses.render([package])
            self.assertIn("--- LICENSE (supplied) ---\n\nfrom upstream\n", text)

    def test_renders_every_crate_and_shares_identical_texts(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            shared = {"LICENSE-MIT": "same text\n", "LICENSE-APACHE": "apache\n"}
            packages = [
                _package(root, "zeta", files=shared, license="MIT OR Apache-2.0"),
                _package(root, "alpha", files=shared, license="MIT OR Apache-2.0"),
                _package(root, "beta", files={"COPYING": "beta\r\n", "README.md": "not a licence", "LICENSES/Zlib.txt": "zlib\n"}),
            ]

            text = desktop_licenses.render(packages)

            self.assertEqual(text, desktop_licenses.render(list(reversed(packages))))
            self.assertIn("  alpha 1.0.0  (MIT OR Apache-2.0)\n  beta 1.0.0  (MIT)\n  zeta 1.0.0", text)
            self.assertEqual(text.count("same text"), 1)
            self.assertIn("alpha 1.0.0\nzeta 1.0.0\n", text)
            self.assertIn("--- COPYING ---\n\nbeta\n", text)
            self.assertIn("--- LICENSES/Zlib.txt ---", text)
            self.assertNotIn("not a licence", text)
            self.assertNotIn("\r", text)

    def test_a_crate_without_a_licence_file_is_an_error(self):
        with tempfile.TemporaryDirectory() as directory:
            package = _package(Path(directory), "bare", files={})
            with patch.object(desktop_licenses, "SUPPLIED", Path(directory) / "supplied"):
                with self.assertRaisesRegex(ValueError, "bare 1.0.0"):
                    desktop_licenses.render([package])

    def test_the_committed_file_and_notice_name_the_desktop_crates(self):
        text = (REPOSITORY / "THIRD_PARTY_LICENSES/desktop/LICENSES.txt").read_text(encoding="utf-8")
        self.assertTrue(text.startswith(desktop_licenses.HEADER))
        lock = (REPOSITORY / "desktop/Cargo.lock").read_text(encoding="utf-8")
        for name in ("tauri", "wry", "rfd", "serde_json"):
            version = lock.split(f'name = "{name}"\nversion = "', 1)[1].split('"', 1)[0]
            self.assertIn(f"\n  {name} {version}  (", text)
        notice = (REPOSITORY / "NOTICE").read_text()
        for path, installed in json.loads((REPOSITORY / "desktop/tauri.conf.json").read_text())["bundle"]["resources"].items():
            if path.startswith("../THIRD_PARTY_LICENSES"):
                self.assertIn(f"{path[3:]}. Only the desktop app's packages include that file, as {installed}.", notice)


if __name__ == "__main__":
    unittest.main()
