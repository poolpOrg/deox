# Preact 10.19.3, two files of it

These are not deox's. They are Preact's, copied unchanged from its npm
package so that `TestUIBench` (cmd/deox/ui_bench_test.go) can run the
keyed benchmark's page written with Preact beside the one written with
`std/ui`, without the network.

- `preact.min.js`: `dist/preact.min.js` of the package.
- `hooks.umd.js`: `hooks/dist/hooks.umd.js` of the package.
- `LICENSE`: the package's licence, MIT, Copyright (c) 2015-present
  Jason Miller, which asks that this notice go with any copy.

The package: `preact` 10.19.3, from
https://registry.npmjs.org/preact/-/preact-10.19.3.tgz, fetched on
2026-12-06. The tarball's hashes, the first being the one the registry
publishes for it (`dist.integrity`), which it matched:

    sha512-nHHTeFVBTHRGxJXKkKu5hT8C/YWBkPso4/Gad6xuj5dbptt9iF9NZr9pHbPhBrnT2klheu7mHTxTZ/LjwJiEiQ==
    sha256 4182bb9f933da5175cd72a929eb7091ac13d3ec0a5baf6bdc3e2945b771df104

The files, sha256:

    0151058efb28beb28bade5c6df5718ac9339b04f3afec5350627cdf5f2ef7153  preact.min.js
    269644b2eb663fb74a92d5bb3b8eb5fac6828bb6a1f8dbe3d483c4952b31f678  hooks.umd.js
    1fe6958409c8c257a70c587a18b6f7f412b179b456630790d30b2ec9a8e4b7d4  LICENSE

Nothing of the package was run to make them: the tarball was unpacked
and the three files copied. The page that uses them, `../../main.js`,
is deox's own, written by hand.
