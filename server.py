"""Stateless V0.1 platform. Run from the repository root."""
import argparse
import json
from http.server import BaseHTTPRequestHandler, HTTPServer

from rules import generate, profile


class Handler(BaseHTTPRequestHandler):
    def do_POST(self):
        if self.path not in ("/tools/generate", "/tools/profile"):
            return self.send_error(404)
        try:
            length = int(self.headers.get("Content-Length", "0"))
            if not 0 < length <= 32 * 1024**2:
                return self.send_error(413)
            body = json.loads(self.rfile.read(length))
            result = generate(body) if self.path == "/tools/generate" else profile(body["program"])
        except (KeyError, TypeError, ValueError):
            return self.send_error(400, "Invalid help report")
        data = json.dumps(result, ensure_ascii=False).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--port", type=int, default=8787)
    options = parser.parse_args()
    with HTTPServer(("127.0.0.1", options.port), Handler) as server:
        print(f"http://127.0.0.1:{server.server_port}", flush=True)
        server.serve_forever()
