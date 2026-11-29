"""Write the desktop app's icons: the diamond mark on a slate tile.

Run from the repository root: python3 tools/desktop_icons.py
The output depends only on this script, so running it again gives the same files.
"""

from __future__ import annotations

import struct
import zlib
from pathlib import Path

ICONS = Path(__file__).resolve().parent.parent / "desktop" / "icons"
SLATE = (0x22, 0x34, 0x3B)
BRAND = (0x77, 0xB7, 0xFF)
PNG_SIZES = {"32x32.png": 32, "128x128.png": 128, "128x128@2x.png": 256, "icon.png": 512}
ICO_SIZES = (16, 24, 32, 48, 64, 256)
SAMPLES = 4  # per axis, for smooth edges


def _inside_tile(x: float, y: float) -> bool:
    """A square from 0 to 1 with corners rounded by a radius of 0.2."""
    radius = 0.2
    dx = max(radius - x, 0.0, x - (1 - radius))
    dy = max(radius - y, 0.0, y - (1 - radius))
    return 0 <= x <= 1 and 0 <= y <= 1 and dx * dx + dy * dy <= radius * radius


def _inside_diamond(x: float, y: float) -> bool:
    return abs(x - 0.5) + abs(y - 0.5) <= 0.32


def pixels(size: int) -> bytes:
    """RGBA rows, each with the PNG filter byte in front."""
    rows = bytearray()
    total = SAMPLES * SAMPLES
    for row in range(size):
        rows.append(0)
        for column in range(size):
            tile = diamond = 0
            for sy in range(SAMPLES):
                for sx in range(SAMPLES):
                    x = (column + (sx + 0.5) / SAMPLES) / size
                    y = (row + (sy + 0.5) / SAMPLES) / size
                    if _inside_tile(x, y):
                        tile += 1
                        diamond += _inside_diamond(x, y)
            if tile == 0:
                rows += b"\0\0\0\0"
                continue
            share = diamond / tile
            rows += bytes(round(s + (b - s) * share) for s, b in zip(SLATE, BRAND))
            rows.append(round(255 * tile / total))
    return bytes(rows)


def png(size: int) -> bytes:
    def chunk(kind: bytes, data: bytes) -> bytes:
        return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data))

    header = struct.pack(">IIBBBBB", size, size, 8, 6, 0, 0, 0)
    return (
        b"\x89PNG\r\n\x1a\n"
        + chunk(b"IHDR", header)
        + chunk(b"IDAT", zlib.compress(pixels(size), 9))
        + chunk(b"IEND", b"")
    )


def ico(images: list[tuple[int, bytes]]) -> bytes:
    """An ICO file holding PNG images, which Windows reads since Vista."""
    head = struct.pack("<HHH", 0, 1, len(images))
    offset = len(head) + 16 * len(images)
    entries = b""
    for size, data in images:
        side = 0 if size >= 256 else size
        entries += struct.pack("<BBBBHHII", side, side, 0, 0, 1, 32, len(data), offset)
        offset += len(data)
    return head + entries + b"".join(data for _, data in images)


def main() -> None:
    ICONS.mkdir(parents=True, exist_ok=True)
    cache: dict[int, bytes] = {}
    for name, size in PNG_SIZES.items():
        cache[size] = png(size)
        (ICONS / name).write_bytes(cache[size])
    images = [(size, cache.get(size) or png(size)) for size in ICO_SIZES]
    (ICONS / "icon.ico").write_bytes(ico(images))


if __name__ == "__main__":
    main()
