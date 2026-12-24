#!/usr/bin/env bash
set -euo pipefail

if (( EUID != 0 )); then
  echo 'Run this command as root.' >&2
  exit 1
fi

case "$(uname -s)/$(uname -m)" in
  Linux/x86_64) binary='revlink-v4515-linux-amd64'; sha256='a8b403ac49cf36ca4aafa1b1a8eb6ab82ce3a98d1ebf1937d25e9a12ba42ce32' ;;
  Linux/aarch64|Linux/arm64) binary='revlink-v4515-linux-arm64'; sha256='259924d1af9ea0a2fedd1c68322ce05aa78bd645e7bafdb7b172a8d9345e051b' ;;
  Linux/armv7l) binary='revlink-v4515-linux-armv7'; sha256='eadc65174fe11209a8d5c83f19cea834e209eb765d1d13f1b2a8f57ce8170aaf' ;;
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
actual=$("$staged" version)
[[ "$actual" == 'RevLink v4.5.15' ]] || { echo "Version mismatch" >&2; exit 1; }
target="$directory/revlink"
command -v flock >/dev/null || { echo 'Install util-linux for flock' >&2; exit 1; }
exec 9>"$directory/.upgrade.lock"
flock -n 9 || { echo 'Another upgrade is running' >&2; exit 1; }
units=()
touched=()
changed=1
if [[ -f "$target" ]] && cmp -s "$staged" "$target"; then changed=0; fi
if [[ -d /run/systemd/system && -f "$target" ]]; then
  running=$(systemctl list-units --type=service --state=running --no-legend --no-pager --plain 'revlink-v42-*.service')
  while read -r unit rest; do
    [[ "$unit" =~ ^revlink-v42-(portal|bridge)-[a-f0-9]{12}\.service$ ]] || continue
    line=$(systemctl show -p ExecStart --value "$unit")
    [[ "$line" == *"path=$target ;"* ]] || continue
    pid=$(systemctl show -p MainPID --value "$unit")
    if (( ! changed )) && [[ /proc/$pid/exe -ef "$target" ]]; then continue; fi
    units+=("$unit")
  done <<< "$running"
fi
backup="$directory/revlink.previous"
rollback() {
  local rc=$?
  trap - EXIT INT TERM HUP
  set +e
  rm -f -- "$staged"
  if (( swapped )) && [[ -f "$backup" ]]; then
    echo "Upgrade interrupted or service failed. Restoring previous executable." >&2
    mv -Tf -- "$backup" "$target" || { echo 'Manual recovery required' >&2; exit 1; }
    for u in "${touched[@]}"; do
      systemctl restart "$u" && systemctl is-active --quiet "$u" || echo "Check $u manually" >&2
    done
  fi
  exit "$rc"
}
swapped=0
trap rollback EXIT
trap 'exit 1' INT TERM HUP
if (( changed )); then
  if [[ -f "$target" ]]; then
    cp -pT --remove-destination -- "$target" "$backup"
    swapped=1
  fi
  mv -T -- "$staged" "$target"
else
  rm -f -- "$staged"
fi
verify_service(){
  local pid
  systemctl is-active --quiet "$1" || return 1
  pid=$(systemctl show -p MainPID --value "$1") || return 1
  [[ "$pid" =~ ^[1-9][0-9]*$ && /proc/$pid/exe -ef "$target" ]]
}
for u in "${units[@]}"; do
  systemctl is-active --quiet "$u" || continue
  echo "Restarting $u (active sessions on this unit reconnect)"
  touched+=("$u")
  systemctl restart "$u"
  sleep 3
  verify_service "$u" || { echo "$u failed verification" >&2; exit 1; }
done
for u in "${touched[@]}"; do verify_service "$u" || exit 1; done
trap - EXIT INT TERM HUP
exec 9>&-
echo "Managed services refreshed: ${#touched[@]}"


printf '\nInstalled RevLink v4.5.15 for %s.\n' "$(uname -m)"
if [[ -d /run/systemd/system ]]; then
  exec "$directory/revlink" menu
fi
printf 'Installed at %s/revlink. Use portal or bridge from the command line.\n' "$directory"
