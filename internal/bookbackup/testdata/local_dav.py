"""Run the opt-in Go interop test against a disposable loopback-only server."""
import io
import os
import subprocess
import sys
import tempfile
import threading
from wsgiref.simple_server import make_server, WSGIRequestHandler

from wsgidav.wsgidav_app import WsgiDAVApp


class Quiet(WSGIRequestHandler):
    def log_message(self, *args):
        if os.getenv("DAV_VERBOSE"):
            super().log_message(*args)


with tempfile.TemporaryDirectory() as directory:
    app = WsgiDAVApp({
        "provider_mapping": {"/": directory},
        "simple_dc": {"user_mapping": {"*": True}},
        "verbose": 1,
    })
    def serve(environ, start_response):
        # wsgiref exposes the raw TCP stream. Bound it to this request so
        # WsgiDAV can read a PUT to EOF without waiting for the socket to close.
        size = int(environ.get("CONTENT_LENGTH") or 0)
        environ["wsgi.input"] = io.BytesIO(environ["wsgi.input"].read(size))
        return app(environ, start_response)

    with make_server("127.0.0.1", 0, serve, handler_class=Quiet) as server:
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            env = dict(os.environ, CALIBRENO_TEST_DAV_PORT=str(server.server_port))
            result = subprocess.run(
                ["go", "test", "-count=1", "-timeout=90s", "-v",
                 "./internal/bookbackup", "-run", "^TestWebDAVInterop$"], env=env)
        finally:
            server.shutdown()
            thread.join()
        sys.exit(result.returncode)
