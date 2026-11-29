"""The client of `deox repl -json` (docs/repl.md, "Notebooks").

It needs nothing but Python: the kernel (kernel.py) is this client
behind ipykernel, and the tests drive the client alone.
"""

import json
import os
import subprocess


class Session:
    """A running `deox repl -json`: run() sends a cell and returns its
    replies, interrupt() interrupts the cell that runs."""

    def __init__(self, deox=None, cwd=None):
        deox = deox or os.environ.get("DEOX", "deox")
        self.proc = subprocess.Popen(
            [deox, "repl", "-json"],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            cwd=cwd,
            text=True,
            bufsize=1,
        )
        first = self._read()
        self.banner = first.get("banner", "")
        self.running = first.get("running", False)

    def _send(self, request):
        self.proc.stdin.write(json.dumps(request) + "\n")
        self.proc.stdin.flush()

    def _read(self):
        line = self.proc.stdout.readline()
        if not line:
            raise EOFError("deox repl -json ended")
        return json.loads(line)

    def run(self, cell, on_reply=None):
        """Sends a cell, an input or a command, and returns its replies
        up to its {"done": true}, each also given to on_reply as it
        comes."""
        if cell.strip().startswith(":") and "\n" not in cell.strip():
            self._send({"command": cell.strip()})
        else:
            self._send({"input": cell})
        replies = []
        while True:
            r = self._read()
            if on_reply is not None:
                on_reply(r)
            replies.append(r)
            if r.get("done"):
                return replies

    def interrupt(self):
        self._send({"interrupt": True})

    def close(self):
        """Ends the session, and returns what its end wrote: the drops'
        output."""
        replies = []
        try:
            self.proc.stdin.close()
            while True:
                r = self._read()
                replies.append(r)
                if r.get("quit"):
                    break
        except (EOFError, BrokenPipeError, ValueError):
            pass
        self.proc.wait()
        self.proc.stdout.close()
        return replies
