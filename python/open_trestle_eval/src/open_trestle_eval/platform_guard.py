"""Refuses platforms without the POSIX file semantics the evaluation commands rely on."""

from __future__ import annotations

import sys

SUPPORTED_PLATFORMS = ("linux", "darwin")
UNSUPPORTED_REASON = "open-trestle-eval: this command needs Linux or macOS; on Windows run it inside WSL."


def is_supported(platform: str | None = None) -> bool:
    return (sys.platform if platform is None else platform).startswith(SUPPORTED_PLATFORMS)


def require_supported_platform(platform: str | None = None) -> None:
    """Exits with status 1 and a one-line message on an unsupported platform."""
    if not is_supported(platform):
        raise SystemExit(UNSUPPORTED_REASON)
