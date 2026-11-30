"""Tests that the desktop app starts trestle ui the way the command expects."""

import re
import unittest
from pathlib import Path

REPOSITORY = Path(__file__).resolve().parent.parent


class DesktopCommandTest(unittest.TestCase):
    def setUp(self):
        self.app = (REPOSITORY / "desktop/src/trestle.rs").read_text(encoding="utf-8")
        self.command = (REPOSITORY / "cmd/trestle/ui.go").read_text(encoding="utf-8")

    def test_the_app_reads_the_line_the_command_prints(self):
        ready = re.search(r'const READY: &str = "(.*)";', self.app).group(1)
        self.assertIn(f'fmt.Fprintln(stdout, "{ready}"+address)', self.command)

    def test_the_command_knows_every_flag_the_app_passes(self):
        arguments = re.findall(r'"([^"]+)"', re.search(r"\.args\(\[(.*?)\]\)", self.app, re.DOTALL).group(1))
        self.assertEqual(arguments[0], "ui")
        flags = [argument[2:] for argument in arguments if argument.startswith("--")]
        self.assertIn("stop-on-eof", flags)
        for flag in flags:
            self.assertRegex(self.command, rf'flags\.\w+\("{flag}"')

    def test_the_app_knows_the_exit_code_for_a_bad_flag(self):
        code = re.search(r"const USAGE: i32 = (\d+);", self.app).group(1)
        self.assertIn(f"writeUIUsage(stderr)\n\t\treturn {code}\n", self.command)


if __name__ == "__main__":
    unittest.main()
