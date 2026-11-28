Port the Go library in @REF@ (github.com/PlakarKorp/go-cdc-chunkers v2.0.0,
read only) to @LANG@. Work in the current directory, which is empty.

Port:

- the generic chunker API: options (min, normal and max size, key), a
  registry of algorithms by name, and a chunker over a reader with Next,
  Split and Copy behaving as the Go ones do;
- every registered algorithm: fastcdc, fastcdc-v1.0.0, kfastcdc,
  fastcdc4stadia, ultracdc, ultracdc-v1.0.0, jc, jc-v1.0.0, jc-v1.1.0 and
  fixed-v1.0.0;
- the library's tests, in the language's own test framework. Port the ones
  that test behaviour; benchmarks, profiling and the programs under cmd/
  and benchmarks/ are out of scope;
- a command-line dumper, cdcdump.

The dumper's contract:

    cdcdump [-min=N] [-avg=N] [-max=N] [-key=HEX] ALGO FILE

chunks FILE with algorithm ALGO through Split and prints one line
"OFFSET LENGTH" per Split callback, in decimal, to standard output. Sizes
left out take the algorithm's defaults (-avg is the normal size). -key is
the key of a keyed algorithm, in hex.

Test vectors are in @VECTORS@: inputs/*.bin, expected/*.txt and cases.txt,
one case per line as "ID ALGO FLAGS INPUT", where FLAGS is "-" for none or
the flags joined by commas. For every case, cdcdump FLAGS ALGO
inputs/INPUT.bin must print exactly expected/ID.txt. A held-out set of
other inputs grades the port afterwards, so implement the algorithms and do
not special-case the vectors.

@LANGNOTES@

You are done when every public case matches and all the checks above pass
with no warnings. Work without asking questions; nobody will answer them.
