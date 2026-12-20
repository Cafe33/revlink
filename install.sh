#!/usr/bin/env bash
set -euo pipefail

if (( EUID != 0 )); then
  echo 'Run this command as root.' >&2
  exit 1
fi

case "$(uname -s)/$(uname -m)" in
  Linux/x86_64) binary='revlink-v452-linux-amd64'; sha256='7a6883b1908156783f18d1bcb7a001c2ad4131160e8b9cb918a9966f8e8d1a58' ;;
  Linux/aarch64|Linux/arm64) binary='revlink-v452-linux-arm64'; sha256='591f17c772add2e6b7ef894fa525ac291b31a5d3c61987c5cf41b9b5e9abc9b7' ;;
  Linux/armv7l) binary='revlink-v452-linux-armv7'; sha256='0da7774ec61faa9032dc3d91fc6a280bf84f0927c9c6996ea1055aef2cfa7cc1' ;;
  *) printf 'Unsupported platform: %s/%s\n' "$(uname -s)" "$(uname -m)" >&2; exit 1 ;;
esac

url="https://raw.githubusercontent.com/Cafe33/revlink/main/$binary"
directory='/opt/revlink-v42'

install -d -m 755 "$directory"
staged=$(mktemp "$directory/revlink.new.XXXXXXXX")
trap 'rm -f -- "$staged"' EXIT

curl -fLSs --retry 2 --connect-timeout 10 --speed-limit 512 --speed-time 90 --max-time 1800 "$url" -o "$staged"
printf '%s  %s\n' "$sha256" "$staged" | sha256sum -c -
if grep -qw bbr /proc/sys/net/ipv4/tcp_available_congestion_control 2>/dev/null; then
  echo 'BBR available. Check the service log for the active TCP algorithm.'
else
  echo 'BBR unavailable. Check kernel support and kmod. Kernel default retained.'
fi
command -v ip >/dev/null || echo 'GRE needs iproute2.'
command -v ping >/dev/null || echo 'ICMP diagnostics need ping.'
chmod 755 "$staged"
mv -T -- "$staged" "$directory/revlink"

printf '\nInstalled RevLink v4.5.2 for %s.\n' "$(uname -m)"
if [[ -d /run/systemd/system ]]; then
  exec "$directory/revlink" menu
fi
printf 'Installed at %s/revlink. Use portal or bridge from the command line.\n' "$directory"
