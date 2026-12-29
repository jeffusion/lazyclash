#!/usr/bin/env python3
"""Check graphics negotiation, fallback and dashboard updates in isolated PTYs."""

import argparse
import base64
from pathlib import Path
import re
import struct
import tempfile
import time

from pty_driver import Screen, Terminal

# Look for a Kitty upload, not the query that asks if uploads are supported.
UPLOADS = {
    "kitty": re.compile(rb"\x1b_G[^;]{0,160}a=T"),
    "iterm2": re.compile(rb"\x1b]1337;File="),
    "sixel": re.compile(rb"\x1bP[?;0-9]*q"),
}
QUERY = re.compile(rb"\x1b_G([a-zA-Z0-9=,]{1,160})(?:;[^\x1b]*)?\x1b\\")
GLYPH_QUERY = b"\x1b]7771;?"
GLYPH_SUPPORT = b"\x1b_25a1;s"
COLUMNS, ROWS = 64, 20
FRAME_END = b"\x1b[?2026l"


class WireScreen(Screen):
    def feed(self, chunk):
        # Terminal retains the raw bytes. Binary payloads are not VT text.
        pass


def kitty_pngs(data):
    # Decode only the first 27 PNG bytes, including IHDR.
    packets = re.finditer(rb"\x1b_G([a-zA-Z0-9=,]{1,160});([A-Za-z0-9+/]{36})", data)
    for packet in packets:
        fields = packet[1].split(b",")
        if b"a=T" not in fields or b"f=100" not in fields:
            continue
        png = base64.b64decode(packet[2])
        if not png.startswith(b"\x89PNG\r\n\x1a\n") or png[12:16] != b"IHDR":
            raise AssertionError("invalid Kitty PNG header")
        width, height = struct.unpack_from(">II", png, 16)
        yield width, height, png[25]


def icon_uploads(data, width=12, height=24):
    # Opaque charts, panel corners and buttons are not transparent icons.
    return sum(kind == 6 and h == height and w in (2 * width, 3 * width)
               for w, h, kind in kitty_pngs(data))


def check_icon_uploads(data, style):
    icons = icon_uploads(data)
    if (style == "auto" and icons < 7) or (style != "auto" and icons):
        raise AssertionError(f"Kitty {style} uploaded {icons} vector icons")


def dashboard_updates(term):
    # Read complete frames even when the OS splits or combines PTY writes.
    cursor = 0

    def next_frame(predicate, description):
        match = None

        def available():
            nonlocal cursor, match
            while (end := term.raw.find(FRAME_END, cursor)) >= 0:
                frame = term.raw[cursor:end]
                cursor = end + len(FRAME_END)
                if predicate(frame):
                    match = frame
                    return True
            return False

        term.wait_until(available, description, timeout=6, read_first=False)
        return match

    # In the desktop fixture, only the plot spans multiple rows and
    # columns. The first few readings change just its rightmost strips.
    def plot_pixels(data):
        return sum(w * h for w, h, _ in kitty_pngs(data) if w > 12 and h > 24)

    initial = next_frame(plot_pixels, "missing initial Kitty plot")
    # Traffic can arrive after the icons. Count uploads through the first
    # plot, excluding any later frames already buffered in the same read.
    check_icon_uploads(term.raw[:cursor], "auto")
    update = next_frame(plot_pixels, "missing Kitty plot update")
    if plot_pixels(update) >= plot_pixels(initial):
        raise AssertionError("Kitty redrew the entire plot on a sparse update")
    term.send(b"a")
    next_frame(lambda f: icon_uploads(f) >= 7, "dialog lost the shaded dashboard icons")
    # Zoom with the dialog open. The old images must not be stretched
    # across a different cell grid or reused when the dialog closes.
    offset = len(term.raw)
    term.resize(145, 42)
    term.wait_until(lambda: b"\x1b[14t" in term.raw[offset:], "missing resize probe",
                    timeout=6, read_first=False)
    term.send(b"\x1b[6;23;11t\x1b[4;966;1595t")
    next_frame(lambda f: icon_uploads(f, 11, 23) >= 7, "dialog icons kept the previous cell size")
    term.send(b"\x1b")
    next_frame(lambda f: icon_uploads(f, 11, 23) >= 7, "dashboard did not restore the resized icons")
    print("PASS Kitty incremental chart, modal backdrop and zoom", flush=True)


def image_queries(data):
    queries = {}
    for packet in QUERY.finditer(data):
        fields = dict(item.split(b"=", 1) for item in packet[1].split(b",") if b"=" in item)
        if fields.get(b"a") != b"q":
            continue
        feature = fields.get(b"e") == b"T"
        if feature and fields.get(b"U") != b"1":
            raise AssertionError("missing Unicode placement query")
        if feature in queries:
            raise AssertionError("duplicate graphics probe")
        queries[feature] = fields[b"i"]
    return queries


def check(binary, home, scenario, expected, *, icons=None):
    name = {"kitty": "kitty", "iterm": "iTerm2", "wezterm": "WezTerm",
            "rio-ssh": "rio", "kitty-denied": "kitty", "kitty-legacy": "kitty"}.get(scenario, "xterm")
    env = dict(HOME=str(home), PATH="/usr/bin:/bin", LANG="C", TERM="xterm-256color",
               COLORTERM="truecolor", TERM_PROGRAM=name)
    if scenario == "kitty":
        env["TERM"] = "xterm-kitty"
    if scenario == "tmux":
        env["TMUX"] = "fixture,0,1"
    if scenario == "no-color":
        env["NO_COLOR"] = "1"
    if scenario in ("ssh", "rio-ssh", "unknown"):
        env["SSH_TTY"] = "/dev/pts/1"
    if scenario in ("rio-ssh", "unknown"):
        env.pop("TERM_PROGRAM")
    if scenario in ("sixel", "odd-height", "unsynced"):
        env["WT_SESSION"] = "fixture"
    columns, rows = COLUMNS, ROWS
    args = ["about"]
    if icons:
        columns, rows = 160, 45
        if scenario in ("kitty", "no-reply"):
            env.update(TERM="xterm-kitty", KITTY_WINDOW_ID="42")
        env.update(LAZYCLASH_ICONS=icons,
                   LAZYCLASH_OVERVIEW_PTY_SCENARIO="desktop", LAZYCLASH_OVERVIEW_PTY_LANGUAGE="en",
                   LAZYCLASH_OVERVIEW_PTY_REPORT=str(Path(home) / f"{icons}.json"))
        args = ["-test.run=^TestOverviewPTYFixture$", "-test.count=1"]
    command = ["/usr/bin/env", "-i", *(f"{k}={v}" for k, v in env.items()), str(binary), *args]
    term = Terminal(command, columns=columns, rows=rows, screen_type=WireScreen)
    try:
        sync = reply = glyph_reply = False
        deadline = time.monotonic() + 6
        while not term.closed and time.monotonic() < deadline:
            term.read(0.05)
            data = term.raw
            if not sync and b"\x1b[?2026$p" in data and scenario not in ("unsynced", "no-reply"):
                term.send(b"\x1b[?2026;2$y")
                sync = True
            if not reply and b"\x1b[14t" in data and scenario != "no-reply":
                height = 21 if scenario == "odd-height" else 24
                response = b""
                queries = image_queries(data)
                if len(set(queries.values())) != 2:
                    raise AssertionError("expected separate base and feature query IDs")
                basic = b"\x1b_Gi=" + queries[False] + b";OK\x1b\\"
                feature = b"\x1b_Ge=T,i=" + queries[True] + b",U=1;OK\x1b\\"
                if scenario in ("kitty", "rio-ssh", "basic-only"):
                    response += basic
                elif scenario == "unknown":
                    # SSH can split even a short APC across terminal reads.
                    term.send(feature[:-5])
                    time.sleep(0.005)
                    response += feature[-5:] + basic
                elif scenario == "feature-only":
                    response += feature
                elif scenario == "kitty-denied":
                    response += basic + feature.replace(b",U=1", b"")
                elif scenario == "kitty-legacy":
                    response += b"\x1b_Gi=" + queries[True] + b";OK\x1b\\" + basic
                if name != "xterm":
                    response += b"\x1bP>|" + name.encode() + b"(1)\x1b\\"
                response += b"\x1b[6;%d;12t\x1b[4;%d;%dt" % (height, rows * height, columns * 12)
                # Device attributes terminate the check. Attribute 4 means Sixel.
                sixel = scenario in ("sixel", "ssh", "odd-height", "unsynced", "kitty-denied")
                term.send(response + (b"\x1b[?62;4;6;22c" if sixel else b"\x1b[?62;6;22c"))
                reply = True
            if expected and (upload := UPLOADS[expected].search(data)):
                if icons and data.find(FRAME_END, upload.end()) < 0:
                    # Read through the first graphical frame, including its
                    # final placements, even when the PTY splits the writes.
                    continue
                break
            if icons and not expected:
                # Let graphics time out, then report missing semicircles.
                if not glyph_reply and GLYPH_SUPPORT in data:
                    term.send(b"\x1b]7771;!;\x07\x1b[?62;6;22c")
                    glyph_reply = True
                if glyph_reply and pixel_switch_visible(data):
                    break
            elif not expected and b"lazyclash" in data:
                # Allow the one-second image query timeout and a subsequent frame.
                deadline = min(deadline, time.monotonic() + 1.4)
        if icons == "auto" and scenario == "kitty":
            dashboard_updates(term)
        term.exit()
        protocols = {key for key, pattern in UPLOADS.items() if pattern.search(term.raw)}
        if protocols != ({expected} if expected else set()):
            raise AssertionError(f"{scenario} emitted {sorted(protocols)}, expected {expected or 'text'}")
        queried = b"\x1b[14t" in term.raw
        if queried != (scenario not in ("tmux", "no-color")):
            raise AssertionError(f"{scenario} violated the image query policy")
        if not queried and image_queries(term.raw):
            raise AssertionError(f"{scenario} sent an unexpected Kitty probe")
        if expected == "kitty" and chr(0x10EEEE).encode() not in term.raw:
            raise AssertionError(f"{scenario} did not place images on Unicode placeholders")
        if icons and not expected:
            if (term.raw.count(GLYPH_QUERY) != 1 or term.raw.count(GLYPH_SUPPORT) != 1
                    or term.raw.find(GLYPH_QUERY) < term.raw.find(b"\x1b[14t")
                    or not glyph_reply or not pixel_switch_visible(term.raw)):
                raise AssertionError("missing delayed glyph probe or pixel switch fallback")
        elif not expected:
            fallback = b"(-.-)" if scenario == "no-color" else "▀".encode()
            if fallback not in term.raw:
                raise AssertionError(f"{scenario} omitted its text fallback")
        if b"lazyclash-draw" in term.raw:
            raise AssertionError(f"layout mark escaped in {scenario}")
        if icons and expected:
            if scenario == "kitty" and (GLYPH_QUERY in term.raw or GLYPH_SUPPORT in term.raw):
                raise AssertionError("unnecessary switch glyph probe on a graphical Kitty window")
            check_icon_uploads(term.raw, icons)
            print(f"PASS {scenario} dashboard icons ({icons})", flush=True)
        elif icons:
            print("PASS Kitty timeout → text icons and pixel switches", flush=True)
        else:
            print(f"PASS {scenario} → {expected or 'text'}", flush=True)
    finally:
        term.cleanup()


def pixel_switch_visible(data):
    # The terminal may insert color and cursor changes between these cells.
    fallback = data.partition(GLYPH_SUPPORT)[2]
    return "█".encode() in fallback and "░".encode() in fallback


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", type=Path, required=True, help="Built lazyclash executable")
    parser.add_argument("--tui-binary", type=Path, help="Built internal/tui test binary for icon checks")
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="lazyclash-graphics-") as home:
        for scenario, expected in (
            ("kitty", "kitty"), ("iterm", "iterm2"), ("wezterm", "iterm2"),
            ("unknown", "kitty"), ("rio-ssh", "kitty"), ("kitty-denied", "sixel"),
            ("kitty-legacy", "kitty"), ("basic-only", None), ("feature-only", None),
            ("sixel", "sixel"), ("ssh", "sixel"), ("odd-height", None), ("unsynced", None),
            ("tmux", None), ("no-color", None), ("no-reply", None),
        ):
            check(args.binary.resolve(strict=True), home, scenario, expected)
        if args.tui_binary:
            for style in ("auto", "basic", "nerd"):
                check(args.tui_binary.resolve(strict=True), home, "kitty", "kitty", icons=style)
            for scenario in ("unknown", "rio-ssh"):
                check(args.tui_binary.resolve(strict=True), home, scenario, "kitty", icons="auto")
            check(args.tui_binary.resolve(strict=True), home, "no-reply", None, icons="auto")


if __name__ == "__main__":
    main()
