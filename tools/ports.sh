#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
case "$(uname -m)" in
x86_64) a=amd64 ;;
aarch64|arm64) a=arm64 ;;
armv7l) a=armv7 ;;
*) echo "Unsupported CPU"; exit 1 ;;
esac
b="bin/revlink-v462-linux-$a"
grep "  $b$" SHA256SUMS | sha256sum -c -
chmod 755 "$b"
exec "./$b" cf-ports "$@"
