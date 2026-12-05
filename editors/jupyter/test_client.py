"""Tests of the deoxlang kernel: the client of `deox repl -json` with
nothing but Python, and the kernel through jupyter_client when it is
installed. DEOX names the deox to run; cmd/deox's TestJupyter runs this
file with the driver it built.
"""

import os
import sys
import time
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from deox_kernel.client import Session, outputs  # noqa: E402


def kinds(replies, key):
    return [r[key] for r in replies if key in r]


# A type a notebook shows as an image.
PICTURE = (
    "struct Pic { n: int }\n"
    "fn (p: Pic) mime_bundle() -> Map[string, string] {\n"
    "    let mut m = Map[string, string]()\n"
    "    m.insert(\"image/svg+xml\", f\"<svg n=\\\"{p.n}\\\"/>\")\n"
    "    return m\n"
    "}\n"
)


class ClientTest(unittest.TestCase):
    def setUp(self):
        self.s = Session()
        if not self.s.running:
            self.s.close()
            self.skipTest("inputs are not run here: " + self.s.banner)

    def tearDown(self):
        self.s.close()

    def test_cell(self):
        r = self.s.run('fn area(r: f64) -> f64 { return 3.0 * r * r }\nlet a = area(2.0)\nprint(f"a is {a}")\na / 4.0\n')
        self.assertEqual(kinds(r, "shown"), ["fn area(r: f64) -> f64", "a: f64 = 12", "f64 = 3"])
        self.assertEqual(kinds(r, "text"), ["a is 12\n"])
        self.assertTrue(r[-1]["done"])

    def test_display_data(self):
        # A value whose type has mime_bundle carries its map, which the
        # cell's result takes; a plain value carries none.
        r = self.s.run(PICTURE + "let p = Pic{n: 3}\np.n\n")
        shown = [x for x in r if "shown" in x]
        self.assertEqual(shown[-2]["data"], {"image/svg+xml": '<svg n="3"/>'})
        self.assertNotIn("data", shown[-1])
        displays, result = outputs(shown[-2:])
        self.assertEqual(displays, [{"image/svg+xml": '<svg n="3"/>', "text/plain": "p: Pic = Pic{n: 3}"}])
        self.assertEqual(result, {"text/plain": "p: Pic = Pic{n: 3}\nint = 3"})
        _, last = outputs(shown[-2:-1])
        self.assertEqual(last, {"image/svg+xml": '<svg n="3"/>', "text/plain": "p: Pic = Pic{n: 3}"})

    def test_error(self):
        r = self.s.run("let x = 1 +\n")
        errs = [e for e in r if "error" in e]
        self.assertEqual(len(errs), 1)
        self.assertEqual((errs[0]["input"], errs[0]["line"]), (1, 1))

    def test_command(self):
        self.s.run("let xs = [1, 2, 3]\n")
        r = self.s.run(":type xs[0]")
        self.assertEqual(kinds(r, "text"), ["int\n"])

    def test_interrupt(self):
        self.s.run("let n = 3\n")
        self.s._send({"input": "let mut i = 0\nwhile i >= 0 { i = (i + 1) % 1000 }\n"})
        time.sleep(1.5)
        self.s.interrupt()
        replies = []
        while True:
            r = self.s._read()
            replies.append(r)
            if r.get("done"):
                break
        # Interrupted while it was compiled, on a busy machine, the input
        # is dropped before it runs; while it ran, the session restarts.
        errs = kinds(replies, "error")
        if any("interrupted before it ran" in e for e in errs):
            return
        self.assertTrue(any("session restarted" in e for e in errs), replies)
        r = self.s.run(":replay")
        self.assertIn("n: int = 3", "".join(kinds(r, "text")))

    def test_drops_at_the_end(self):
        self.s.run('struct D { n: int }\nfn (d: own D) drop() { print(f"drop {d.n}") }\nlet d = D{n: 7}\n')
        end = self.s.close()
        self.assertIn({"stream": "stdout", "text": "drop 7\n"}, end)
        self.s = Session()


class KernelTest(unittest.TestCase):
    def test_kernel(self):
        try:
            from jupyter_client.manager import KernelManager
            import ipykernel  # noqa: F401
        except ImportError:
            self.skipTest("jupyter_client and ipykernel are not installed")
        here = os.path.dirname(os.path.abspath(__file__))
        env = dict(os.environ, PYTHONPATH=here + os.pathsep + os.environ.get("PYTHONPATH", ""))
        import jupyter_client.kernelspec as ks

        class Specs(ks.KernelSpecManager):
            def get_kernel_spec(self, name):
                return ks.KernelSpec.from_resource_dir(os.path.join(here, "kernelspec", "deoxlang"))

        # start_new_kernel would hand the spec manager to start_kernel,
        # not to the manager, which then looks deoxlang up where it is
        # not installed.
        km = KernelManager(kernel_name="deoxlang", kernel_spec_manager=Specs())
        km.start_kernel(env=env)
        kc = km.client()
        kc.start_channels()
        try:
            kc.wait_for_ready(timeout=60)
            outputs = []
            reply = kc.execute_interactive("let a = 2\nprint(\"hi\")\na * 21\n", output_hook=outputs.append, timeout=120)
            self.assertEqual(reply["content"]["status"], "ok")
            texts = [m["content"].get("text") for m in outputs if m["msg_type"] == "stream"]
            results = [m["content"]["data"]["text/plain"] for m in outputs if m["msg_type"] == "execute_result"]
            self.assertEqual(texts, ["hi\n"])
            self.assertEqual(results, ["a: int = 2\nint = 42"])
            outputs.clear()
            reply = kc.execute_interactive("import \"plot\"\nplot.bar([\"a\", \"b\"], [1.0, 2.0])\n", output_hook=outputs.append, timeout=120)
            self.assertEqual(reply["content"]["status"], "ok")
            data = [m["content"]["data"] for m in outputs if m["msg_type"] == "execute_result"]
            self.assertEqual(len(data), 1)
            self.assertTrue(data[0]["image/svg+xml"].startswith("<svg "), data[0])
            self.assertEqual(data[0]["text/plain"], "plot.Chart = Chart(bar, 1 series, 640x480)")
            # A symbolic expression shows as its LaTeX (docs/symbolic.md,
            # step 4), which a notebook renders with MathJax.
            outputs.clear()
            reply = kc.execute_interactive("import \"math/sym\"\nsym.symbol(\"x\") * sym.symbol(\"x\") + sym.sin(sym.symbol(\"x\"))\n", output_hook=outputs.append, timeout=120)
            self.assertEqual(reply["content"]["status"], "ok")
            data = [m["content"]["data"] for m in outputs if m["msg_type"] == "execute_result"]
            self.assertEqual(data, [{"text/latex": "$$x^{2} + \\sin{\\left(x \\right)}$$", "text/plain": "sym.Expr = x**2 + sin(x)"}])
            reply = kc.execute_interactive("a +\n", output_hook=lambda m: None, timeout=120)
            self.assertEqual(reply["content"]["status"], "error")
        finally:
            kc.stop_channels()
            km.shutdown_kernel(now=True)


if __name__ == "__main__":
    unittest.main(verbosity=2)
