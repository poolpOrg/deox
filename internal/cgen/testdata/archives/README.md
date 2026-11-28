# Test archives from Go

These are the test archives of Go's `archive/tar` and `archive/zip`
packages, from `src/archive/tar/testdata` and `src/archive/zip/testdata`
of Go 1.26.10 (https://go.googlesource.com/go, tag `go1.26.10`), copied
unchanged; those Go keeps in base64 (`gnu-sparse-big.tar`,
`pax-sparse-big.tar`, `neg-size.tar`, `writer-big-long.tar` and
`go-no-datadesc-sig.zip`) are decoded. They are real archives from many
writers, and archives built to be wrong in one particular way.

`TestArchiveSuite` in `../../archive_test.go` lists each with `std/archive/tar`
or `std/archive/zip` and with Go's own package, and requires the two listings
to be the same: every member with its fields and the CRC-32 of its
content, or an error at the same place.

Only archives under 24 KB are here. Three of Go's are left out because
`std/archive/tar` reads them differently on purpose: `hdr-only.tar` (a
directory or pipe whose header claims a size has size 0 here),
`pax-global-records.tar` (global PAX headers are checked and skipped
here, not returned as members) and `pax-path-hdr.tar` (a PAX header
with no member after it is a truncated archive here).

They are distributed under Go's licence:

    Copyright 2009 The Go Authors.

    Redistribution and use in source and binary forms, with or without
    modification, are permitted provided that the following conditions are
    met:

       * Redistributions of source code must retain the above copyright
    notice, this list of conditions and the following disclaimer.
       * Redistributions in binary form must reproduce the above
    copyright notice, this list of conditions and the following disclaimer
    in the documentation and/or other materials provided with the
    distribution.
       * Neither the name of Google LLC nor the names of its
    contributors may be used to endorse or promote products derived from
    this software without specific prior written permission.

    THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS
    "AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT
    LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR
    A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT
    OWNER OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL,
    SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT
    LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE,
    DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY
    THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
    (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
    OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
