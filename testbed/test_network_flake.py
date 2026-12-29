"""Planted external network flake alongside a localhost-only control test."""

import http.server
import os
import socket
import threading
import urllib.request


def test_external_network_call() -> None:
    host = os.environ.get("FLAKELAB_EXT_HOST", "1.1.1.1")
    port = int(os.environ.get("FLAKELAB_EXT_PORT", "443"))
    with socket.create_connection((host, port), timeout=1.5):
        assert True


def test_localhost_control() -> None:
    """Loopback-only test: MUST pass even under --network none."""

    class Handler(http.server.BaseHTTPRequestHandler):
        def do_GET(self) -> None:  # noqa: N802
            self.send_response(200)
            self.end_headers()
            self.wfile.write(b"ok")

        def log_message(self, fmt: str, *args: object) -> None:
            return

    server = http.server.HTTPServer(("127.0.0.1", 0), Handler)
    port = server.server_address[1]
    thread = threading.Thread(target=server.handle_request, daemon=True)
    thread.start()
    try:
        with urllib.request.urlopen(f"http://127.0.0.1:{port}/", timeout=2.0) as resp:
            assert resp.status == 200
            assert resp.read() == b"ok"
    finally:
        server.server_close()
