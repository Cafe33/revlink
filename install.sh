#!/usr/bin/env bash
set -euo pipefail

if (( EUID != 0 )); then
  echo 'Run this command as root.' >&2
  exit 1
fi

case "$(uname -s)/$(uname -m)" in
  Linux/x86_64) binary='revlink-v453-linux-amd64'; sha256='4a5244c21fbf88bdf50d3000d0b2cc0ca3898e0b02a67e719d85df8617fa4af3' ;;
  Linux/aarch64|Linux/arm64) binary='revlink-v453-linux-arm64'; sha256='16b7981812ce072cc8106fdf0130a465e7bfdfbfb33d53ed91bc118c386ee68b' ;;
  Linux/armv7l) binary='revlink-v453-linux-armv7'; sha256='1750a310350e812f667201b10f26a861d9ea62c067d60069f531487ded87fb4c' ;;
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

printf '\nInstalled RevLink v4.5.3 for %s.\n' "$(uname -m)"
if [[ -d /run/systemd/system ]]; then
  exec "$directory/revlink" menu
fi
printf 'Installed at %s/revlink. Use portal or bridge from the command line.\n' "$directory"
