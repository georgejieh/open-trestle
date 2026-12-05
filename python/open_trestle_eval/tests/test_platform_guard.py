import unittest
from unittest.mock import patch

from open_trestle_eval import model_adjudication, model_corpus, model_runs, model_score, platform_guard


class PlatformGuardTest(unittest.TestCase):
    def test_refuses_windows_with_one_line(self) -> None:
        with self.assertRaises(SystemExit) as context:
            platform_guard.require_supported_platform("win32")
        self.assertEqual(context.exception.code, platform_guard.UNSUPPORTED_REASON)
        self.assertNotIn("\n", platform_guard.UNSUPPORTED_REASON)

    def test_accepts_linux_and_macos(self) -> None:
        for name in ("linux", "darwin"):
            with self.subTest(platform=name):
                platform_guard.require_supported_platform(name)

    @unittest.skipUnless(platform_guard.is_supported(), "the model evaluation commands need Linux or macOS")
    def test_accepts_the_current_platform(self) -> None:
        platform_guard.require_supported_platform()

    def test_every_command_refuses_before_reading_arguments(self) -> None:
        for module in (model_adjudication, model_corpus, model_runs, model_score):
            with self.subTest(module=module.__name__), patch.object(platform_guard.sys, "platform", "win32"):
                with self.assertRaises(SystemExit) as context:
                    module.main([])
                self.assertEqual(context.exception.code, platform_guard.UNSUPPORTED_REASON)


if __name__ == "__main__":
    unittest.main()
