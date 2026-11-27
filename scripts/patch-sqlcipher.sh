#!/bin/sh
# Apply the 64-bit cipher_integrity_check fix to the pinned, vendored
# SQLCipher 4.4.2 amalgamation. Never edit the shared Go module cache.
set -eu

cd "$(dirname "$0")/.."
git apply -p0 --directory=vendor/github.com/mutecomm/go-sqlcipher/v4 \
    < scripts/patches/sqlcipher-64bit-offset.patch
