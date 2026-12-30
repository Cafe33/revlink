#!/usr/bin/env bash
set -euo pipefail
f=/revlink.swap
[[ $EUID == 0 ]] || exit 1
case "${1:-}" in
 on)
   case "$(findmnt -no FSTYPE /)" in ext4|xfs) ;; *) echo 'Requires ext4 or xfs'; exit 1;; esac
   [[ ! -e "$f" && ! -L "$f" ]] || { echo "Existing $f left unchanged"; exit 1; }
   (( $(df -Pk / | awk 'END{print $4}') >= 2097152 )) || { echo 'Need 2 GiB free'; exit 1; }
   umask 077
   dd if=/dev/zero of="$f" bs=1M count=1024 conv=excl status=none
   trap 'rm -f -- "$f"' EXIT
   mkswap -L revlink "$f"
   swapon "$f"
   trap - EXIT
   swapon --show ;;
 off)
   [[ -f "$f" && ! -L "$f" && "$(blkid -p -s LABEL -o value "$f")" == revlink ]] || exit 1
   if grep -q '^/revlink\.swap ' /proc/swaps; then swapoff "$f"; fi
   rm -- "$f" ;;
 *) echo 'bash swap.sh on | off'; exit 2 ;;
esac
