Make the project a Cargo package with a library crate, and the dumper the
binary target cdcdump. It is built with `cargo build --release --bin
cdcdump`. You may use crates from crates.io.

The checks: `cargo fmt --check` prints nothing, `cargo clippy --all-targets
-- -D warnings` passes, and `cargo test` passes.
