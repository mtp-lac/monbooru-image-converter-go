#!/usr/bin/env python3
"""End-to-end checks for jpegli-redux JPEG encoding."""
import html as htmlmod
import os
from pathlib import Path
import re
import struct
import sys
import time
import urllib.parse

ROOT = Path(__file__).resolve().parents[2]
DEV = ROOT.parent / ".dev"
sys.path.insert(0, str(DEV))

import e2e_driver as d
import review_e2e as r

GALLERY = DEV / "e2e" / "gallery"
FIXTURES = DEV / "reset_fixtures"


def save_settings(**kw):
    data = {
        "_csrf": d.CSRF,
        "set_format": "webp",
        "set_monbooru_url": "",
        "set_quality": "90",
        "set_skip_same": "1",
        "set_allow_recipe_loss": "1",
        "set_jxl_encoder": "auto",
        "set_cjxl_effort": "7",
        "set_jixel_effort": "7",
        "set_avif_speed": "auto",
        "set_jpegli_chroma_subsampling": "auto",
        "set_jpegli_progressive_level": "auto",
        "set_jpeg_encoder": "auto",
        "set_lossless_jpeg": "1",
        "set_max_megapixels": "100",
    }
    data.update(kw)
    st, _, body = d.req("POST", "/settings/plugins/image-converter-go/settings", data,
                       headers={"HX-Request": "true", "X-CSRF-Token": d.CSRF})
    assert st == 200, (st, body[:300])
    time.sleep(1.3)


def add_fixture(name):
    src = os.path.join(FIXTURES, "iptc.jpg")
    dst = os.path.join(GALLERY, name)
    data = open(src, "rb").read()
    comment = name.encode("ascii")
    segment = b"\xff\xfe" + struct.pack(">H", len(comment) + 2) + comment
    with open(dst, "wb") as f:
        f.write(data[:2] + segment + data[2:])
    deadline = time.time() + 20
    while time.time() < deadline:
        for row in d.api("/images/search?limit=100&q=")["results"]:
            if os.path.basename(row.get("canonical_path", "").replace("\\", "/")) == name:
                return row["id"]
        time.sleep(0.3)
    raise AssertionError(f"{name} was not ingested")


def convert_form(iid, **fields):
    data = {"quality": "90", "width": "0", "height": "0", "ratio": "1",
            "allow_recipe_loss": "1"}
    data.update(fields)
    back = urllib.parse.quote(f"{d.BASE}/images/{iid}", safe="")
    _, _, body = d.req("POST", f"/plugins/image-converter-go/convert/default/{iid}?back={back}", data)
    text = htmlmod.unescape(body.decode())
    for cls, label in (("warn", ""), ("error", "error: ")):
        m = re.search(r'<p class="alert ' + cls + r'">(.*?)</p>', text, re.S)
        if m:
            return label + m.group(1)
    return "converted"


def convert_page(iid):
    back = urllib.parse.quote(f"{d.BASE}/images/{iid}", safe="")
    _, _, body = d.req("GET", f"/plugins/image-converter-go/convert/default/{iid}?back={back}")
    return htmlmod.unescape(body.decode())


def jpeg_components(data):
    if data[:2] != b"\xff\xd8":
        raise AssertionError("output is not a JPEG")
    pos = 2
    while pos + 4 <= len(data):
        if data[pos] != 0xFF:
            pos += 1
            continue
        while pos < len(data) and data[pos] == 0xFF:
            pos += 1
        if pos >= len(data):
            break
        marker = data[pos]
        pos += 1
        if marker in (0xD8, 0xD9) or 0xD0 <= marker <= 0xD7 or marker == 0x01:
            continue
        if pos + 2 > len(data):
            break
        size = struct.unpack(">H", data[pos:pos + 2])[0]
        if size < 2 or pos + size > len(data):
            break
        if marker in (0xC0, 0xC1, 0xC2, 0xC3):
            count = data[pos + 7]
            comps = []
            off = pos + 8
            for _ in range(count):
                comps.append((data[off], data[off + 1] >> 4, data[off + 1] & 0x0F))
                off += 3
            return marker, comps
        if marker == 0xDA:
            break
        pos += size
    raise AssertionError("JPEG has no supported SOF marker")


def main():
    d.login()
    r.job_status()

    iid = add_fixture("jpegli-e2e.jpg")
    path = os.path.join(GALLERY, "jpegli-e2e.jpg")
    original = open(path, "rb").read()
    try:
        run_checks(iid, path)
    finally:
        try:
            with open(path, "wb") as f:
                f.write(original)
        finally:
            save_settings(set_jpeg_encoder="auto")


def run_checks(iid, path):
    page = convert_page(iid)
    assert "JPEG (" in page, page[:1200]
    has_jpegli = "JPEG (jpegli) ready" in page
    print("encoder status:", next(line.strip() for line in page.splitlines() if "JPEG (" in line))

    # The Go backend remains available and produces a decodable JPEG.
    save_settings(set_jpeg_encoder="go")
    flash = convert_form(iid, format="jpeg", width="64", quality="90")
    assert flash == "converted", flash
    print("go q90:", flash[:180])
    info = d.wait_type(iid, "jpeg", timeout=90)
    go_data = open(os.path.join(GALLERY, "jpegli-e2e.jpg"), "rb").read()
    sof, components = jpeg_components(go_data)
    assert sof == 0xC0, hex(sof)
    assert components[0][1:] == (2, 2), components
    assert (info["width"], info["height"]) == (64, 48), info

    if has_jpegli:
        # Force cjpegli and cover its quality-driven sampling and progressive output.
        save_settings(set_jpeg_encoder="jpegli")
        for quality, expected_sampling in ((90, (1, 1)), (50, (2, 2)), (100, (1, 1))):
            flash = convert_form(iid, format="jpeg", width="64", quality=str(quality))
            assert flash == "converted", flash
            print(f"jpegli q{quality}:", flash[:180])
            d.wait_type(iid, "jpeg", timeout=90)
            data = open(os.path.join(GALLERY, "jpegli-e2e.jpg"), "rb").read()
            sof, components = jpeg_components(data)
            assert sof == 0xC2, f"q{quality}: expected progressive SOF2, got {sof:#x}"
            assert components[0][1:] == expected_sampling, (quality, components)
            # YCbCr output uses component IDs 1/2/3, not RGB IDs R/G/B.
            assert [c[0] for c in components] == [1, 2, 3], components
        for chroma, level, sampling in (("444", "0", (1, 1)), ("440", "1", (1, 2)),
                                        ("422", "2", (2, 1)), ("420", "0", (2, 2))):
            save_settings(set_jpeg_encoder="jpegli", set_jpegli_chroma_subsampling=chroma,
                          set_jpegli_progressive_level=level)
            flash = convert_form(iid, format="jpeg", width="64", quality="90")
            assert flash == "converted", flash
            sof, components = jpeg_components(Path(path).read_bytes())
            print(f"jpegli {chroma} level {level} SOF {sof:#x} components {components}")
            assert sof == (0xC0 if level == "0" else 0xC2), (level, sof)
            assert components == [(1, *sampling), (2, 1, 1), (3, 1, 1)], components
    else:
        # A forced unavailable encoder reports a clear error and leaves the file intact.
        save_settings(set_jpeg_encoder="jpegli")
        before = open(os.path.join(GALLERY, "jpegli-e2e.jpg"), "rb").read()
        flash = convert_form(iid, format="jpeg", width="64", quality="90")
        print("forced missing jpegli:", flash[:200])
        assert "needs cjpegli" in flash, flash
        assert open(os.path.join(GALLERY, "jpegli-e2e.jpg"), "rb").read() == before

    print("JPEG encoder E2E checks passed")


if __name__ == "__main__":
    main()
