"""A Jupyter kernel for deoxlang: ipykernel's wrapper kernel around
`deox repl -json` (client.py). A cell is read as lines typed at the
prompt, so it may hold declarations and the statements after them.
"""

from ipykernel.kernelbase import Kernel

from .client import Session, outputs


class DeoxKernel(Kernel):
    implementation = "deox"
    implementation_version = "0.1"
    language = "deoxlang"
    language_version = "0.1"
    language_info = {
        "name": "deoxlang",
        "mimetype": "text/x-deoxlang",
        "file_extension": ".dx",
    }
    banner = "deoxlang"

    def __init__(self, **kwargs):
        super().__init__(**kwargs)
        # Not self.session, which is the kernel's Jupyter session.
        self.repl = Session()
        self.banner = self.repl.banner

    def do_execute(self, code, silent, store_history=True, user_expressions=None, allow_stdin=False):
        shown, errors = [], []

        def on_reply(r):
            if "stream" in r and not silent:
                self.send_response(self.iopub_socket, "stream", {"name": r["stream"], "text": r["text"]})
            elif "text" in r and not silent:
                self.send_response(self.iopub_socket, "stream", {"name": "stdout", "text": r["text"]})
            elif "shown" in r:
                shown.append(r)
            elif "error" in r:
                errors.append(r["error"])

        try:
            self.repl.run(code, on_reply)
        except KeyboardInterrupt:
            # Jupyter interrupts the kernel with SIGINT: the session
            # interrupts the input, and the cell ends as it then does.
            self.repl.interrupt()
            while True:
                r = self.repl._read()
                on_reply(r)
                if r.get("done"):
                    break
        displays, result = outputs(shown)
        if result is not None and not silent:
            # A value with display data of its own, a chart's image, is
            # shown where it is; the last is the cell's result.
            for d in displays:
                self.send_response(self.iopub_socket, "display_data", {"data": d, "metadata": {}})
            self.send_response(self.iopub_socket, "execute_result", {
                "execution_count": self.execution_count,
                "data": result,
                "metadata": {},
            })
        if errors:
            if not silent:
                self.send_response(self.iopub_socket, "stream", {"name": "stderr", "text": "\n".join(errors) + "\n"})
            return {"status": "error", "execution_count": self.execution_count,
                    "ename": "error", "evalue": errors[0], "traceback": errors}
        return {"status": "ok", "execution_count": self.execution_count,
                "payload": [], "user_expressions": {}}

    def do_shutdown(self, restart):
        self.repl.close()
        if restart:
            self.repl = Session()
        return {"status": "ok", "restart": restart}
