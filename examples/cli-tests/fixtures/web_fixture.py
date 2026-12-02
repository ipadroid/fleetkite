#!/usr/bin/env python3
"""Loopback-only HTTP fixture; owns one PID under the per-run directory."""
import http.server
import os
from pathlib import Path
import signal
import subprocess
import sys
import time


class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path != '/private' or self.headers.get('X-Test') != 'live':
            self.send_response(403)
            self.end_headers()
            return
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b'live download\n')

    def log_message(self, *_args):
        pass


def main():
    action, directory = sys.argv[1:3]
    root = Path(directory).resolve(strict=True)
    if root.parent != Path('/tmp') or not root.name.startswith('ma_cli_'):
        raise SystemExit('refusing non-fixture directory')
    if (root / 'OWNER').read_text().strip() != 'fleetkite-cli-fixture':
        raise SystemExit('missing fixture owner marker')
    pidfile, ready = root / 'http.pid', root / 'http.ready'
    if action == 'serve':
        # Bind before writing PID/ready; an occupied port never claims ownership.
        with http.server.HTTPServer(('127.0.0.1', int(sys.argv[3])), Handler) as server:
            pidfile.write_text(str(os.getpid()))
            ready.write_text('ready\n')
            server.serve_forever()
    elif action == 'start':
        if pidfile.exists() or ready.exists():
            raise SystemExit('fixture already started')
        with (root / 'http.log').open('ab') as log:
            child = subprocess.Popen(
                [sys.executable, str(Path(__file__).resolve()), 'serve', str(root), sys.argv[3]],
                stdin=subprocess.DEVNULL, stdout=log, stderr=log, start_new_session=True)
        for _ in range(100):
            if child.poll() is not None:
                raise SystemExit('HTTP fixture failed; see ' + str(root / 'http.log'))
            if ready.exists():
                return
            time.sleep(.05)
        child.terminate()
        child.wait(timeout=5)
        raise SystemExit('HTTP fixture start timed out')
    elif action == 'stop':
        if pidfile.exists():
            pid = int(pidfile.read_text())
            cmdline = Path('/proc') / str(pid) / 'cmdline'
            try:
                args = cmdline.read_bytes().split(b'\0')
            except FileNotFoundError:
                args = []
            if args:
                expected = [str(Path(__file__).resolve()).encode(), b'serve', str(root).encode()]
                if args[1:4] != expected:
                    raise SystemExit('refusing to stop a PID with a different command')
                try:
                    os.kill(pid, signal.SIGTERM)
                except ProcessLookupError:
                    pass
        for marker in (pidfile, ready):
            try:
                marker.unlink()
            except FileNotFoundError:
                pass
    else:
        raise SystemExit('action must be start, serve or stop')


if __name__ == '__main__':
    main()
