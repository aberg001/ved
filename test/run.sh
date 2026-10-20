#!/bin/sh
# Run the full ved test suite: Go unit tests + python end-to-end (pty) tests.
export PATH=$PATH:/home/u10000/goroot/go/bin:/home/u10000/gopath/bin
set -e
cd "$(dirname "$0")/.."
go test ./...
python3 test/test_e2e.py
