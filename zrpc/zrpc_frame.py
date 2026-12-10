import struct
import zlib

HDR = struct.Struct("<IH")  # 对齐 Go zRPC 帧头: [CRC32 u32_le][Length u16_le]
EXT = struct.Struct("<I")   # payload >= 0xFFFF 时追加 4 字节扩展长度
EXT_SENTINEL = 0xFFFF
MAX_FRAME = 32 * 1024 * 1024


def _read_exact(rfile, n: int) -> bytes:
    buf = rfile.read(n)
    if buf is None or len(buf) < n:
        raise ConnectionError("peer closed")
    return buf


def read_frame(rfile) -> bytes:
    crc, n = HDR.unpack(_read_exact(rfile, HDR.size))
    if n == EXT_SENTINEL:
        (n,) = EXT.unpack(_read_exact(rfile, EXT.size))
    if n > MAX_FRAME:
        raise ValueError(f"invalid frame length {n}")
    payload = _read_exact(rfile, n) if n else b""
    if (zlib.crc32(payload) & 0xFFFFFFFF) != crc:
        raise ValueError("crc32 mismatch")
    return payload


def write_frame(wfile, payload: bytes):
    n = len(payload)
    crc = zlib.crc32(payload) & 0xFFFFFFFF
    hdr = HDR.pack(crc, n) if n < EXT_SENTINEL else HDR.pack(crc, EXT_SENTINEL) + EXT.pack(n)
    wfile.write(hdr + payload)
    wfile.flush()
