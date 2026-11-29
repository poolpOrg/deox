#!/usr/bin/env python3
"""Writes the Parquet files std/encoding/parquet tests against.

    python3 -m venv /tmp/pq && /tmp/pq/bin/pip install pyarrow
    /tmp/pq/bin/python scripts/parquet_files.py

One table of every type the package reads, nulls in each optional
column, is written with each codec, data pages v1 and v2, a dictionary
and plain values, several pages and row groups; values.txt holds what
every file holds, a line a value, for the tests to compare with. Then
INT96 timestamps, and a nested column that the package refuses.
std/frame/testdata gets a small table of the types a frame holds, the
values of which frame's parquet_test.dx writes out, and the nested one.
"""

import datetime
import decimal
import os
import sys

import pyarrow as pa
import pyarrow.parquet as pq

ROWS = 150


def table():
    rnd = 7

    def nxt():
        nonlocal rnd
        rnd = (rnd * 6364136223846793005 + 1442695040888963407) % (1 << 64)
        return rnd >> 33

    words = ["EUR", "USD", "GBP", "été", "", "a,b"]
    cols = {
        "id": [i for i in range(ROWS)],
        "b": [None if i % 7 == 3 else nxt() % 2 == 0 for i in range(ROWS)],
        "i8": [None if i % 5 == 1 else nxt() % 256 - 128 for i in range(ROWS)],
        "i16": [nxt() % 65536 - 32768 for i in range(ROWS)],
        "i32": [None if i % 9 == 0 else nxt() % (1 << 32) - (1 << 31) for i in range(ROWS)],
        "i64": [None if i % 4 == 2 else (nxt() << 31) - (1 << 62) for i in range(ROWS)],
        "f32": [None if i % 6 == 5 else (nxt() % 100000) / 64.0 - 700.0 for i in range(ROWS)],
        "f64": [None if i % 8 == 7 else (nxt() % 10000000) / 3.0 - 1e6 for i in range(ROWS)],
        "s": [None if i % 10 == 9 else words[nxt() % 6] + str(nxt() % 20) for i in range(ROWS)],
        "bin": [None if i % 11 == 4 else bytes([nxt() % 256 for _ in range(nxt() % 5)]) for i in range(ROWS)],
        "fixed": [None if i % 12 == 6 else bytes([nxt() % 256 for _ in range(3)]) for i in range(ROWS)],
        "d32": [None if i % 13 == 2 else decimal.Decimal(nxt() % 2000000 - 1000000).scaleb(-2) for i in range(ROWS)],
        "d64": [None if i % 14 == 3 else decimal.Decimal(nxt() * 9973 - (1 << 40)).scaleb(-4) for i in range(ROWS)],
        "d128": [None if i % 15 == 4 else decimal.Decimal((nxt() << 64) + nxt() - (1 << 80)).scaleb(-3) for i in range(ROWS)],
        "day": [None if i % 16 == 5 else datetime.date(1970, 1, 1) + datetime.timedelta(days=nxt() % 40000 - 10000) for i in range(ROWS)],
        "ms": [None if i % 17 == 6 else nxt() * 1000 - (1 << 40) for i in range(ROWS)],
        "us": [None if i % 18 == 7 else nxt() * 1000003 - (1 << 50) for i in range(ROWS)],
        "ns": [None if i % 19 == 8 else nxt() * 1000000007 - (1 << 60) for i in range(ROWS)],
    }
    schema = pa.schema([
        pa.field("id", pa.int64(), nullable=False),
        ("b", pa.bool_()),
        ("i8", pa.int8()),
        pa.field("i16", pa.int16(), nullable=False),
        ("i32", pa.int32()),
        ("i64", pa.int64()),
        ("f32", pa.float32()),
        ("f64", pa.float64()),
        ("s", pa.string()),
        ("bin", pa.binary()),
        ("fixed", pa.binary(3)),
        ("d32", pa.decimal128(9, 2)),
        ("d64", pa.decimal128(18, 4)),
        ("d128", pa.decimal128(30, 3)),
        ("day", pa.date32()),
        ("ms", pa.timestamp("ms", tz="UTC")),
        ("us", pa.timestamp("us", tz="UTC")),
        ("ns", pa.timestamp("ns", tz="UTC")),
    ])
    return pa.table(cols, schema=schema)


def text(v, t):
    """A value as values.txt holds it."""
    if v is None:
        return "null"
    if pa.types.is_boolean(t):
        return "true" if v else "false"
    if pa.types.is_floating(t):
        return repr(float(v))
    if pa.types.is_binary(t) or pa.types.is_fixed_size_binary(t):
        return v.hex()
    if pa.types.is_decimal(t):
        return str(v)
    if pa.types.is_date(t):
        return str((v - datetime.date(1970, 1, 1)).days * 86400 * 10**9)
    if pa.types.is_timestamp(t):
        # Nanoseconds since 1970, from the stored integer.
        unit = {"ms": 10**6, "us": 10**3, "ns": 1}[t.unit]
        return str(v * unit)
    return str(v)


def frame_files(out):
    os.makedirs(out, exist_ok=True)
    t = pa.table({
        "id": pa.array([1, 2, 3], pa.int64()),
        "qty": pa.array([10, None, -3], pa.int32()),
        "price": pa.array([decimal.Decimal("19.99"), decimal.Decimal("-0.50"), None], pa.decimal128(10, 2)),
        "rate": pa.array([0.1, None, 1e300], pa.float64()),
        "name": pa.array(["EUR", "été", None], pa.string()),
        "ok": pa.array([True, False, None], pa.bool_()),
        "day": pa.array([datetime.date(2026, 11, 28), None, datetime.date(1969, 12, 31)], pa.date32()),
        "at": pa.array([1764333296000000, 0, None], pa.timestamp("us", tz="UTC")),
    })
    pq.write_table(t, os.path.join(out, "trades.parquet"), compression="snappy")
    nested = pa.table({"id": [1, 2], "tags": pa.array([["a"], ["b", "c"]], pa.list_(pa.string()))})
    pq.write_table(nested, os.path.join(out, "nested.parquet"), compression="none")


def main(out):
    os.makedirs(out, exist_ok=True)
    t = table()
    with open(os.path.join(out, "values.txt"), "w", encoding="utf-8") as f:
        for name in t.column_names:
            typ = t.schema.field(name).type
            raw = t.column(name).cast(pa.int64()) if pa.types.is_timestamp(typ) else t.column(name)
            for v in raw.to_pylist():
                f.write(f"{name}\t{text(v, typ)}\n")
    common = dict(row_group_size=100, data_page_size=512, store_decimal_as_integer=True, write_statistics=False)
    for codec in ["none", "snappy", "gzip", "zstd", "lz4"]:
        for version in ["1.0", "2.0"]:
            name = f"{codec}-v{version[0]}.parquet"
            pq.write_table(t, os.path.join(out, name), compression=codec, data_page_version=version, **common)
    for version in ["1.0", "2.0"]:
        pq.write_table(t, os.path.join(out, f"plain-v{version[0]}.parquet"), compression="snappy", data_page_version=version, use_dictionary=False, **common)
    stamps = pa.table({"at": pa.array([0, 1, -1, 1700000000123456789, None], pa.timestamp("ns", tz="UTC"))})
    pq.write_table(stamps, os.path.join(out, "int96.parquet"), use_deprecated_int96_timestamps=True, compression="none")
    nested = pa.table({"id": [1, 2], "tags": pa.array([["a"], ["b", "c"]], pa.list_(pa.string()))})
    pq.write_table(nested, os.path.join(out, "nested.parquet"), compression="none")


if __name__ == "__main__":
    main(sys.argv[1] if len(sys.argv) > 1 else "std/encoding/parquet/testdata")
    frame_files(sys.argv[2] if len(sys.argv) > 2 else "std/frame/testdata")
