"""Run the opt-in Go interop test against a disposable loopback-only server."""
import hashlib
import io
import os
import subprocess
import sys
import tempfile
import threading
from pathlib import Path
from wsgiref.simple_server import make_server, WSGIRequestHandler

from wsgidav.wsgidav_app import WsgiDAVApp
from wsgidav.fs_dav_provider import FileResource, FilesystemProvider


class Quiet(WSGIRequestHandler):
    def log_message(self, *args):
        if os.getenv("DAV_VERBOSE"):
            super().log_message(*args)


class ContentProvider(FilesystemProvider):
    """Keep WsgiDAV's conditional handling, supplying a content ETag."""
    def get_resource_inst(self, path, environ):
        resource = super().get_resource_inst(path, environ)
        if isinstance(resource, FileResource):
            def content_tag():
                with resource.get_content() as stream:
                    return hashlib.file_digest(stream, "sha256").hexdigest()
            resource.get_etag = content_tag
        return resource


with tempfile.TemporaryDirectory() as directory, tempfile.TemporaryDirectory() as coarse:
    app = WsgiDAVApp({
        "provider_mapping": {"/strong": ContentProvider(directory), "/coarse": coarse},
        "simple_dc": {"user_mapping": {"*": True}},
        "verbose": 1,
    })
    def serve(environ, start_response):
        # Reproduce two writes in one second with WsgiDAV's normal filesystem
        # provider, independent of scheduler timing on the test machine.
        if environ["PATH_INFO"].startswith("/coarse/"):
            for probe in Path(coarse, "calibreno", "v1").glob("probe-*"):
                os.utime(probe, (1700000000, 1700000000))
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
