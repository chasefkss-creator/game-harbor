"""No browser or images needed. Each fixture is a minimal encoded PNG."""
import base64
import binascii
import struct
import unittest
from unittest.mock import patch
import zlib

import story_photos as photos


def chunk(name, body=b""):
    return struct.pack(">I", len(body)) + name + body + struct.pack(">I", binascii.crc32(name + body))


def header(width=1, height=1, depth=8, color=6, method=0, filters=0, interlace=0):
    return chunk(b"IHDR", struct.pack(">IIBBBBB", width, height, depth, color, method, filters, interlace))


def url(png):
    return "data:image/png;base64," + base64.b64encode(png).decode("ascii")


SIG = b"\x89PNG\r\n\x1a\n"
ROWS = b"\x00\x05\x91\x12\xff"
START = SIG + header()
DATA = chunk(b"IDAT", zlib.compress(ROWS))
END = chunk(b"IEND")
GOOD = START + DATA + END


class StoryPhotos(unittest.TestCase):
    def invalid(self, *values):
        for i, value in enumerate(values):
            with self.subTest(case=i), self.assertRaisesRegex(ValueError, "screenshot"):
                photos.clean(value)

    def test_rgb_rgba_all_filters_and_split_chunks_preserve_scanlines(self):
        for color, channels in ((2, 3), (6, 4)):
            rows = b"".join(bytes([f]) + bytes(range(channels * 7)) for f in range(5))
            start = SIG + header(width=7, height=5, color=color)
            stream = zlib.compress(rows, 0)
            supplied = start + chunk(b"IDAT", stream[:1]) + chunk(b"IDAT", stream[1:]) + END
            cleaned = photos.clean(url(supplied))
            self.assertEqual(cleaned, start + chunk(b"IDAT", zlib.compress(rows)) + END)
            self.assertEqual(photos.clean(url(cleaned)), cleaned)

    def test_removes_metadata_without_inflating_it(self):
        extras = (chunk(b"tEXt", b"title\0hidden") + chunk(b"eXIf", b"hidden")
                  + chunk(b"iCCP", b"not a profile") + chunk(b"PLTE", b"rgb"))
        supplied = START + extras + DATA + chunk(b"iTXt", b"other") + END
        self.assertEqual(photos.clean(url(supplied)), GOOD)

    def test_size_and_transport_limits_precede_decoding(self):
        oversized = photos.PREFIX + "A" * (photos.MAX_URL + 1 - len(photos.PREFIX))
        with patch.object(photos.base64, "b64decode", side_effect=AssertionError):
            self.invalid(oversized)
        good = url(GOOD)
        self.invalid(None, [], {}, 0, b"", "", good.encode(), "file.png", good.replace("png", "jpeg"),
                     good + "====", good + "\n", good[:-4] + "%%%!", good[:-4] + "é" * 4)

    def test_exact_max_dimensions(self):
        n = photos.MAX_SIDE
        rows = bytes((n * 4 + 1) * n)
        image = SIG + header(n, n) + chunk(b"IDAT", zlib.compress(rows)) + END
        self.assertEqual(photos.clean(url(image)), image)

    def test_bad_framing_and_crc(self):
        bad = bytes([DATA[-1] ^ 1])
        self.invalid(*(url(png) for png in (
            b"", GOOD[1:], SIG, START + END, SIG + DATA + END, GOOD[:-1],
            GOOD + b"tail", GOOD + END, START + DATA[:-1] + bad + END,
            START + DATA + chunk(b"IEND", b"extra"), START + DATA,
            START + header() + DATA + END, START + b"\xff" * 4 + DATA + END,
            START + chunk(b"tEXt") * 4096 + DATA + END,
        )))

    def test_only_truecolor_noninterlaced_and_safe_chunk_order(self):
        for invalid_header in (header(width=0), header(height=0), header(1281), header(height=1281),
                               header(color=3), header(depth=16), header(method=1),
                               header(filters=1), header(interlace=1), chunk(b"IHDR", b"x")):
            self.invalid(url(SIG + invalid_header + DATA + END))
        for kind in (b"abcz", b"12bC", b"ACME", b"tRNS", b"acTL", b"fcTL", b"fdAT"):
            self.invalid(url(START + chunk(kind) + DATA + END))
        palette = chunk(b"PLTE", b"rgb")
        self.invalid(url(START + chunk(b"PLTE", b"x") + DATA + END),
                     url(START + palette * 2 + DATA + END), url(START + DATA + palette + END),
                     url(START + DATA + chunk(b"tEXt") + chunk(b"IDAT") + END))

    def test_short_extra_corrupt_and_overlong_inflate_streams(self):
        data = zlib.compress(ROWS)
        for stream in (b"", b"invalid", data[:-1], data + b"extra", data + data,
                       zlib.compress(ROWS[:-1]), zlib.compress(b"\x05red!"),
                       zlib.compress(ROWS + bytes(1024 * 1024))):
            self.invalid(url(START + chunk(b"IDAT", stream) + END))
        bad_second_row = chunk(b"IDAT", zlib.compress(ROWS + b"\xffblue"))
        self.invalid(url(SIG + header(height=2) + bad_second_row + END))
