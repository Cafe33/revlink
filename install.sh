#!/usr/bin/env bash
set -euo pipefail
[[ $EUID -eq 0 ]] || { echo 'Run as root'; exit 1; }
[[ $# -eq 0 ]] || { echo 'Experimental stage-only install; no --update supported'; exit 1; }
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
curl -fsSL --retry 2 --connect-timeout 10 --max-time 300 'https://github.com/Cafe33/revlink/releases/download/v4.6.2-exp9/revlink-exp9-test.zip' -o "$tmp/revlink-exp9-test.zip"
printf '%s  %s\n' '4612f25677e04866de15ece0e83f1402ac40c6188c421818ccf51e50593de6d5' "$tmp/revlink-exp9-test.zip" | sha256sum -c -
unzip -q "$tmp/revlink-exp9-test.zip" -d "$tmp/revlink-exp9-test"
bash "$tmp/revlink-exp9-test/stage-test.sh"
exec /opt/revlink-v42/revlink-exp9 menu
