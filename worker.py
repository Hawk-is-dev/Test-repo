"""Keeps yt-dlp loaded in memory. Listens only on localhost."""
import json, os, queue, threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import yt_dlp
from yt_dlp.utils import match_filter_func


def make():
    opts = {
        "quiet": True, "no_warnings": True, "noplaylist": True,
        "format": "bestaudio[protocol^=http]/bestaudio/best",
        "match_filter": match_filter_func("!is_live & duration < 900"),
        "extractor_args": {"youtube": {"skip": ["hls", "dash", "translated_subs"]}},
        "js_runtimes": {"node": {}},
    }
    cookies = os.environ.get("YT_COOKIES")
    if cookies:
        path = "/tmp/worker-cookies-%d.txt" % pool.qsize()
        with open(os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w") as f:
            f.write(cookies + "\n")
        opts["cookiefile"] = path
    return yt_dlp.YoutubeDL(opts)


pool = queue.Queue()
for _ in range(2):
    pool.put(make())


def find(target):
    ydl = pool.get()
    try:
        info = ydl.extract_info(target, download=False)
        if info and "entries" in info:
            info = next((e for e in info["entries"] if e), None)
        if not info or not info.get("url"):
            return {"error": "song not found, or it is live / longer than 15 minutes"}
        return {"title": info["title"], "page": info["webpage_url"], "url": info["url"]}
    except Exception as e:
        return {"error": str(e)[:300]}
    finally:
        pool.put(ydl)


lock = threading.Lock()
active = done = 0
LIMIT = 100  # restart after this many songs to free leaked memory


class Handler(BaseHTTPRequestHandler):
    def do_POST(self):
        body = self.rfile.read(int(self.headers["Content-Length"]))
        global active, done
        with lock:
            active += 1
        out = json.dumps(find(json.loads(body)["target"])).encode()
        self.send_response(200)
        self.end_headers()
        self.wfile.write(out)
        self.wfile.flush()
        with lock:
            active -= 1
            done += 1
            if done >= LIMIT and active == 0:
                os._exit(0)  # the Go bot starts a fresh worker

    def log_message(self, *args):
        pass


server = ThreadingHTTPServer(("127.0.0.1", 8765), Handler)
# warm up so the first /play is not slow
threading.Thread(target=find, args=("ytsearch1:music",), daemon=True).start()
server.serve_forever()
