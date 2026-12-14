# A Jupyter kernel for deox

`deox_kernel` is a wrapper kernel, written with `ipykernel`, around
`deox repl -json` (docs/repl.md, "Notebooks"). The compiler stays a Go
module with no dependency: the kernel is the only part that needs
Jupyter. A cell is read as lines typed at the prompt, so it may hold
declarations and the statements that use them. What it shows is text:
the declarations, values and types the session shows as the cell's
result, the program's output as streams, and the errors with their
positions. Interrupting the kernel interrupts the input, which ends the
session's process: its values are gone, and `:replay` runs them again.

To install it, with `deox` on the `PATH`:

```sh
pip install ipykernel
jupyter kernelspec install --user editors/jupyter/kernelspec/deox
export PYTHONPATH="$PWD/editors/jupyter:$PYTHONPATH"
```

The kernel is named `deox`. One installed under its earlier name is
not found any more: remove it with `jupyter kernelspec uninstall` and
the name `jupyter kernelspec list` shows, then install this one.

The kernel runs `deox repl -json` in the notebook's directory, so its
imports resolve as those of a file there.

`test_client.py` tests the client with Python alone, and the kernel
through `jupyter_client` when it is installed; `go test ./cmd/deox -run
TestJupyter` runs it with the `deox` the test builds.
