"""Accept a bounded, single-frame browser canvas PNG for a World Story."""
import base64
import binascii
import re
import struct
import zlib

PREFIX = "data:image/png;base64,"
MAX_URL = 11 * 1024 * 1024 // 2
MAX_SIDE = 1280
MAX_BYTES = (MAX_URL - len(PREFIX)) // 4 * 3
SIGNATURE = b"\x89PNG\r\n\x1a\n"
INVALID = "Choose the screenshot again. Harbor couldn’t read this image."
TOO_BIG = "Choose a smaller screenshot or crop it and try again."


def _parts(png):
    """Check framing and CRCs before interpreting any compressed data."""
    if not png.startswith(SIGNATURE):
        raise ValueError(INVALID)
    view = memoryview(png)
    pos = len(SIGNATURE)
    # Bound the work for pathological sequences of tiny chunks.
    for _ in range(4096):
        if len(png) - pos < 12:
            raise ValueError(INVALID)
        size, kind = struct.unpack_from(">I4s", view, pos)
        end = pos + 8 + size
        if end + 4 > len(png) or not re.fullmatch(b"[A-Za-z]{2}[A-Z][A-Za-z]", kind):
            raise ValueError(INVALID)
        if zlib.crc32(view[pos+4:end]) != struct.unpack_from(">I", view, end)[0]:
            raise ValueError(INVALID)
        if kind == b"IEND" and (size or end + 4 != len(png)):
            raise ValueError(INVALID)
        yield kind, view[pos+8:end]
        if kind == b"IEND":
            return
        pos = end + 4
    raise ValueError(INVALID)


def _read(png):
    parts = _parts(png)
    kind, data = next(parts)
    if kind != b"IHDR" or len(data) != 13:
        raise ValueError(INVALID)
    header = bytes(data)
    width, height, depth, color, compression, filters, interlace = struct.unpack(">IIBBBBB", header)
    if width > MAX_SIDE or height > MAX_SIDE:
        raise ValueError(TOO_BIG)
    if (not width or not height or depth != 8 or color not in (2, 6)
            or compression or filters or interlace):
        raise ValueError(INVALID)
    stride = width * (3 if color == 2 else 4) + 1
    stream = bytearray()
    palette = started = closed = False
    for kind, data in parts:
        if kind == b"IDAT":
            if closed:
                raise ValueError(INVALID)
            started = True
            stream.extend(data)
        elif kind == b"IEND":
            if not stream:
                raise ValueError(INVALID)
            return header, stride, height, stream
        elif kind == b"PLTE":
            # A suggested palette is optional for truecolor and unnecessary on output.
            if palette or started or not 3 <= len(data) <= 768 or len(data) % 3:
                raise ValueError(INVALID)
            palette = True
        elif kind[0] < 97 or kind in (b"acTL", b"fcTL", b"fdAT", b"tRNS"):
            raise ValueError(INVALID)
        elif started:
            closed = True
        # Drop all ancillary data including compressed metadata without decoding it.
    raise ValueError(INVALID)


def _chunk(kind, data):
    checksum = zlib.crc32(data, zlib.crc32(kind))
    return b"".join((struct.pack(">I", len(data)), kind, data, struct.pack(">I", checksum)))


def clean(data_url: str) -> bytes:
    """Rebuild from the exact number of filtered RGB or RGBA scanlines."""
    if not isinstance(data_url, str) or not data_url.startswith(PREFIX):
        raise ValueError(INVALID)
    if len(data_url) > MAX_URL:
        raise ValueError(TOO_BIG)
    if not data_url.isascii() or (len(data_url) - len(PREFIX)) % 4:
        raise ValueError(INVALID)
    try:
        png = base64.b64decode(data_url[len(PREFIX):], validate=True)
    except binascii.Error:
        raise ValueError(INVALID) from None
    header, stride, height, compressed = _read(png)
    del png
    expected = stride * height
    decoder = zlib.decompressobj()
    try:
        rows = decoder.decompress(compressed, expected + 1)
    except zlib.error:
        raise ValueError(INVALID) from None
    if (len(rows) != expected or not decoder.eof or decoder.unused_data or decoder.unconsumed_tail
            or any(f > 4 for f in rows[::stride])):
        raise ValueError(INVALID)
    del compressed, decoder
    pixels = zlib.compress(rows)
    if len(pixels) + 57 > MAX_BYTES:  # signature, IHDR, IDAT framing, IEND
        raise ValueError(TOO_BIG)
    return b"".join((SIGNATURE, _chunk(b"IHDR", header), _chunk(b"IDAT", pixels), _chunk(b"IEND", b"")))
