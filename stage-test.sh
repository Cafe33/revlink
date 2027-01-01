#!/usr/bin/env bash
set -euo pipefail
cd -- "$(dirname -- "$0")"
[[ $EUID -eq 0 ]] || { echo 'Run as root'; exit 1; }
case "$(uname -m)" in
  x86_64) a=amd64 ;;
  aarch64|arm64) a=arm64 ;;
  armv7l) a=armv7 ;;
  *) echo 'Unsupported architecture'; exit 1 ;;
esac
binary="bin/revlink-v462-linux-$a"
grep -F "  $binary" SHA256SUMS | sha256sum -c -
dst=/opt/revlink-v42/revlink-exp7
install -d -m 755 /opt/revlink-v42
if [[ -e $dst ]] && ! cmp -s "$binary" "$dst"; then
    echo 'A different exp7 binary already exists. No changes made.' >&2
    exit 1
fi
if [[ ! -e $dst ]]; then
    tmp=$(mktemp /opt/revlink-v42/revlink-exp7.new.XXXXXXXX)
    trap 'rm -f "$tmp"' EXIT
    install -m 755 "$binary" "$tmp"
    [[ $("$tmp" version) == 'RevLink v4.6.2-exp7' ]] || exit 1
    mv -T "$tmp" "$dst"
fi
"$dst" version
echo 'Staged separately. No active service was restarted.'
echo "Run: $dst menu"
