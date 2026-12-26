#!/usr/bin/env python3
"""Record the README tour. Run make build first, then pass an optional WebP path."""

import argparse
import hashlib
import json
import os
import subprocess
import sys
import tempfile
import threading
import time
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path
from urllib.parse import urlsplit


ROOT = Path(__file__).resolve().parents[1]
TITLE = "Twenty Thousand Leagues Under the Sea"
BOOK_PATH = "/audiobooks/Twenty Thousand Leagues Under the Sea.m4b"
INFO = b"d6:lengthi1e4:name8:book.mp312:piece lengthi4e6:pieces20:01234567890123456789e"
TORRENT = b"d4:info" + INFO + b"e"
HASH = hashlib.sha1(INFO).hexdigest()
SLUG = "twenty-thousand-leagues"
BOOKS = (
    (SLUG, TITLE, "28 Nov 2025", "M4B", 618),
    ("journey-to-the-centre", "Journey to the Centre of the Earth", "25 Nov 2025", "MP3", 362),
    ("around-the-world", "Around the World in Eighty Days", "23 Nov 2025", "M4B", 214),
    ("mysterious-island", "The Mysterious Island", "21 Nov 2025", "M4B", 780),
)


class DemoService(BaseHTTPRequestHandler):
    # ponytail: one sample download. Add fixture rows if the tour needs to show a multi-job queue.
    submitted = False
    stage = "downloading"

    def do_GET(self):
        path = urlsplit(self.path).path
        if path == "/":
            posts = "".join(f"""
                <div class="post">
                  <div class="postTitle"><h2><a href="/abss/{slug}/">{title}</a></h2></div>
                  <div class="postInfo">Category: SciFi</div>
                  <div class="postContent"><img src="/cover.png">
                    Posted: {date} · Format: {format_} · File Size: {size} MB
                  </div>
                </div>""" for slug, title, date, format_, size in BOOKS)
            self.reply(f'<div id="content">{posts}</div>')
        elif path == f"/abss/{SLUG}/":
            first = ("Professor Aronnax joins an expedition to investigate a mysterious creature at sea. "
                     "He finds Captain Nemo and the Nautilus instead.")
            second = ("From the forests of the ocean floor to the Antarctic ice, Verne follows a voyage "
                      "through a world almost no one has seen.")
            self.reply(f"""<div id="content"><div class="post">
                <div class="postTitle"><h1>{TITLE}</h1></div>
                <div class="postInfo">Category: SciFi, Adventure</div>
                <span class="author">Jules Verne</span>
                <span class="narrator">Sample narrator</span>
                <img itemprop="image" src="/cover.png">
                <div class="desc"><p>{first}</p><p>{second}</p></div>
                <table><tr><td>Info Hash:</td><td>{HASH}</td></tr></table>
                <a href="/downld0">Torrent</a>
                </div></div>""")
        elif path == "/downld0":
            self.reply(TORRENT)
        elif path == "/indexer/api":
            self.reply("""
                <rss><channel>
                  <item><title>From the Earth to the Moon M4B</title><guid>earth-to-moon</guid>
                    <pubDate>Wed, 26 Nov 2025 00:00:00 +0000</pubDate>
                    <enclosure length="192937984"/></item>
                  <item><title>Robur the Conqueror MP3</title><guid>robur</guid>
                    <pubDate>Mon, 24 Nov 2025 00:00:00 +0000</pubDate>
                    <enclosure length="162529280"/></item>
                  <item><title>The Purchase of the North Pole M4B</title><guid>north-pole</guid>
                    <pubDate>Sat, 22 Nov 2025 00:00:00 +0000</pubDate>
                    <enclosure length="249561088"/></item>
                </channel></rss>""")
        elif path == "/qbit/api/v2/torrents/info":
            done = self.stage != "downloading"
            job = dict(hash=HASH, name=TITLE, category="AUDIOBOOK", content_path=BOOK_PATH,
                       state="uploading" if done else "downloading", progress=1 if done else 0.42,
                       size=648019968, completed=648019968 if done else 272168387,
                       dlspeed=0 if done else 14336000, eta=0 if done else 26,
                       completion_on=1 if done else -1)
            self.reply(json.dumps([job] if self.submitted else []))
        elif path == "/abs/api/libraries/demo/items":
            items = []
            if self.stage == "indexed":
                items.append(dict(id=SLUG, path=BOOK_PATH, isMissing=False, isInvalid=False,
                                  media={"numTracks": 1}))
            self.reply(json.dumps(dict(results=items, total=len(items))))
        else:
            self.send_error(404)

    def do_POST(self):
        size = self.headers.get("Content-Length", "")
        if self.path != "/qbit/api/v2/torrents/add" or not size.isdigit() or len(size) > 4:
            self.send_error(400)
            return
        if TORRENT not in self.rfile.read(int(size)):
            self.send_error(400)
            return
        type(self).submitted = True
        self.reply("Ok.")

    def reply(self, body):
        self.send_response(200)
        self.end_headers()
        self.wfile.write(body.encode() if isinstance(body, str) else body)

    def log_message(self, *_args):
        pass


def record(work, origin):
    config = work / "config.toml"
    config.write_text(f"""
        [sources.audiobookbay]
        url = "{origin}"
        [[indexers]]
        name = "demo-indexer"
        label = "Demo indexer"
        url = "{origin}/indexer"
        api_key = "demo-fixture-key"
        [downloaders.qbittorrent]
        url = "{origin}/qbit"
        [library.audiobookshelf]
        url = "{origin}/abs"
        api_key = "demo-fixture-key"
        library_id = "demo"
        [display]
        covers = "kitty"
        """)
    env = dict(PATH=os.environ["PATH"], HOME=str(work), LC_ALL="C.UTF-8",
               XDG_CONFIG_HOME=str(work / "config"), XDG_DATA_HOME=str(work / "data"),
               XDG_CACHE_HOME=str(work / "cache"), HTTPS_PROXY="http://127.0.0.1:1",
               HTTP_PROXY="http://127.0.0.1:1")
    # Seed the demo image through the normal cache. Yorkie rejects private cover URLs.
    cache = work / "cache/yorkie/covers"
    cache.mkdir(parents=True)
    cover_key = hashlib.sha256(f"{origin}/cover.png".encode()).hexdigest()
    subprocess.run([
        "magick", "-size", "240x300", "xc:#12333e", "-stroke", "#6bbdab",
        "-fill", "none", "-draw", "rectangle 12,12 227,287 circle 120,209 120,156 "
        "path 'M 64,218 Q 82,203 101,218 T 139,218 T 177,218 "
        "M 71,234 Q 88,221 104,234 T 137,234 T 169,234 "
        "M 88,250 Q 104,240 120,250 T 153,250'",
        "-stroke", "none", "-fill", "#e5d6a8", "-font", "DejaVu-Serif",
        "-gravity", "north", "-pointsize", "19", "-annotate", "+0+35",
        "TWENTY THOUSAND\nLEAGUES",
        "-pointsize", "13", "-annotate", "+0+94", "UNDER THE SEA",
        "-pointsize", "14", "-annotate", "+0+122", "JULES VERNE",
        "PNG:" + str(cache / cover_key),
    ], check=True, env=env)

    with subprocess.Popen(
        ["Xvfb", "-displayfd", "1", "-screen", "0", "1440x810x24", "-nolisten", "tcp"],
        stdout=subprocess.PIPE, text=True, env=env,
    ) as display:
        try:
            number = display.stdout.readline().strip()
            if not number.isdecimal():
                raise RuntimeError("Xvfb did not start")
            env["DISPLAY"] = ":" + number
            return capture(work, env, config)
        finally:
            display.terminate()


def capture(work, env, config):
    socket = "unix:" + str(work / "kitty.sock")
    frames = []

    def remote(*args, check=True):
        return subprocess.run(["kitty", "@", "--to", socket, *args], env=env,
                              check=check, capture_output=True, text=True, timeout=5)

    def wait_for(expected):
        visible = ""
        for _ in range(75):
            visible = remote("get-text", check=False).stdout
            if expected in visible:
                return
            time.sleep(0.12)
        raise RuntimeError(f"Expected {expected!r}\n{visible}")

    def frame(name, expected, duration):
        wait_for(expected)
        time.sleep(0.4)
        visible = remote("get-text").stdout
        if "demo-fixture-key" in visible or expected not in visible:
            raise RuntimeError(f"{name}: unexpected terminal content")
        path = work / (name + ".webp")
        subprocess.run(["magick", "import", "-window", "root", "-quality", "90", str(path)],
                       env=env, check=True, timeout=10)
        frames.extend(["-frame", str(path), f"+{duration}+0+0+0-b"])

    cmd = [
        "kitty", "--config", "NONE", "--listen-on", socket,
        "-o", "allow_remote_control=socket-only", "-o", "linux_display_server=x11",
        "-o", "remember_window_size=no", "-o", "initial_window_width=1440",
        "-o", "initial_window_height=810",
        "-o", "font_family=DejaVu Sans Mono", "-o", "font_size=14.5",
        "-o", "background=#10171c", "-o", "foreground=#dae4e8",
        "-o", "window_padding_width=12", "-o", "cursor_blink_interval=0",
        str(ROOT / "bin/yorkie"), "--config", str(config),
    ]
    with (work / "kitty.log").open("w+") as log:
        with subprocess.Popen(cmd, env=env, stdout=log, stderr=log) as kitty:
            try:
                frame("home", "type to search", 1800)
                remote("send-text", "Jules Verne")
                frame("search", "Jules Verne", 1000)
                remote("send-key", "enter")
                wait_for("7 entries")
                remote("send-key", "g")
                frame("results", TITLE, 2400)
                remote("send-key", "enter")
                frame("details", "Sample narrator", 3500)
                remote("send-key", "d")
                frame("confirm", "y download", 2300)
                if DemoService.submitted:
                    raise RuntimeError("Demo downloader received the torrent before confirmation")
                remote("send-key", "y")
                frame("submitted", "Sent to qBittorrent", 1400)
                remote("send-key", "f3")
                frame("downloading", "42%", 2400)
                DemoService.stage = "complete"
                remote("send-key", "r")
                frame("complete", "Awaiting library", 2200)
                DemoService.stage = "indexed"
                remote("send-key", "r")
                frame("library", "In library", 3500)
                remote("send-key", "f5")
                remote("send-key", "down")
                remote("send-key", "down")
                frame("settings", "esc home", 1800)
                remote("send-key", "right")
                frame("settings-form", "The Web UI address", 3000)
                if not DemoService.submitted:
                    raise RuntimeError("Demo downloader did not receive the fixture torrent")
            except RuntimeError:
                log.seek(0)
                print(log.read(), file=sys.stderr, end="")
                raise
            finally:
                kitty.terminate()
    return frames


def main(output):
    output = output.resolve()
    with tempfile.TemporaryDirectory(prefix="yorkie-demo-", dir="/tmp") as temp:
        with HTTPServer(("127.0.0.1", 0), DemoService) as server:
            threading.Thread(target=server.serve_forever, daemon=True).start()
            try:
                frames = record(Path(temp), f"http://127.0.0.1:{server.server_port}")
            finally:
                server.shutdown()
        with tempfile.TemporaryDirectory(prefix=".yorkie-demo-", dir=output.parent) as stage:
            result = Path(stage) / "showcase.webp"
            subprocess.run(["webpmux", *frames, "-loop", "0", "-o", str(result)], check=True)
            subprocess.run(["webpmux", "-info", str(result)], check=True)
            if result.stat().st_size > 1024 * 1024:
                raise RuntimeError("The README tour exceeds 1 MiB")
            result.replace(output)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", nargs="?", type=Path, default=ROOT / "docs/showcase.webp")
    main(parser.parse_args().output)
