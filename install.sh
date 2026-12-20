#!/usr/bin/env bash
set -euo pipefail

if (( EUID != 0 )); then
  echo 'Run this command as root.' >&2
  exit 1
fi

case "$(uname -s)/$(uname -m)" in
  Linux/x86_64) binary='revlink-v451-linux-amd64'; sha256='aa83e3feaa0b93b11fce5cf9bac960633756f416d3d29ed2193d94eed9a1fe6c' ;;
  Linux/aarch64|Linux/arm64) binary='revlink-v451-linux-arm64'; sha256='2fa1d55f4e07d3e1b783dac9296a1ec1f805f301f581c672234845db42112417' ;;
  Linux/armv7l) binary='revlink-v451-linux-armv7'; sha256='9ce7475dc5f2773557cd087d8450c52797a4de41eda277bfc1927703800ce600' ;;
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

printf '\nInstalled RevLink v4.5.1 for %s.\n' "$(uname -m)"
if [[ -d /run/systemd/system ]]; then
  exec "$directory/revlink" menu
fi
printf 'Installed at %s/revlink. Use portal or bridge from the command line.\n' "$directory"
