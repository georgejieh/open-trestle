"""Tests for the desktop app's bundled page."""

import re
import unittest
from pathlib import Path

REPOSITORY = Path(__file__).resolve().parent.parent
PAGE = REPOSITORY / "desktop/ui"


def _tokens(path: Path) -> tuple[dict[str, str], dict[str, str]]:
    """The light and the dark values of the tokens in a stylesheet."""
    blocks = re.findall(r":root \{(.*?)\}", path.read_text(encoding="utf-8"), re.DOTALL)
    light, dark = (
        {name: " ".join(value.split()) for name, value in re.findall(r"(--[a-z0-9-]+):(.*?);", block, re.DOTALL)}
        for block in blocks[:2]
    )
    return light, dark


class DesktopPageTest(unittest.TestCase):
    def test_tokens_agree_with_the_web_ui(self):
        page = _tokens(PAGE / "style.css")
        web = _tokens(REPOSITORY / "ui/src/styles.css")
        for used, defined in zip(page, web):
            self.assertTrue(used)
            self.assertEqual(used, {name: defined.get(name) for name in used})
        styles = (PAGE / "style.css").read_text(encoding="utf-8")
        self.assertEqual(set(re.findall(r"var\((--[a-z0-9-]+)\)", styles)), set(page[0]))

    def test_holds_nothing_inline_and_loads_nothing_from_the_network(self):
        html = (PAGE / "index.html").read_text(encoding="utf-8")
        self.assertNotRegex(html, r"\sstyle=|\son[a-z]+=|<style|<script>")
        self.assertEqual(re.findall(r'(?:src|href)="([^"]+)"', html), ["style.css", "main.js"])
        for path in PAGE.iterdir():
            self.assertNotRegex(path.read_text(encoding="utf-8"), r"https?://|@import|url\(|innerHTML")


if __name__ == "__main__":
    unittest.main()
