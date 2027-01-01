#!/usr/bin/env bash
# Manage only RevLink's own disk swap, leaving other swap devices untouched.
set -euo pipefail
f=/revlink.swap
extra=/revlink-extra.swap
[[ $EUID == 0 ]] || { echo 'Run as root' >&2; exit 1; }
command -v flock >/dev/null || { echo 'Install util-linux for flock' >&2; exit 1; }
exec 9>/run/lock/revlink-swap.lock
flock -x 9

active() { awk -v p="$1" '$1==p {found=1} END{exit !found}' /proc/swaps; }
managed() {
  [[ -f "$1" && ! -L "$1" && "$(blkid -p -s TYPE -o value "$1")" == swap && "$(blkid -p -s LABEL -o value "$1")" == revlink ]]
}
register() {
  if ! awk -v p="$1" '$1==p && $3=="swap" {found=1} END{exit !found}' /etc/fstab; then
    printf '%s none swap sw,nofail 0 0 # revlink-managed\n' "$1" >> /etc/fstab
  fi
}
enable_file() {
  local p="$1" count="$2" free
  if [[ -e "$p" || -L "$p" ]]; then
    managed "$p" && [[ "$(stat -c %s "$p")" == "$((count*1024*1024))" ]] || { echo "Unexpected existing $p left unchanged" >&2; return 1; }
  else
    free=$(df -Pk / | awk 'END{print $4}')
    (( free >= (count+512)*1024 )) || { echo 'Insufficient disk space (requires 512 MiB reserve)' >&2; return 1; }
    umask 077
    if ! dd if=/dev/zero of="$p" bs=1M count="$count" conv=excl status=none; then
      echo "Swap allocation failed; inspect $p before retrying" >&2
      return 1
    fi
    if ! mkswap -L revlink "$p"; then rm -- "$p"; return 1; fi
  fi
  chmod 600 "$p"
  if ! active "$p"; then swapon "$p"; fi
  register "$p"
}
case "${1:-}" in
 on)
   case "$(findmnt -no FSTYPE /)" in ext4|xfs) ;; *) echo 'Requires ext4 or xfs' >&2; exit 1;; esac
   if [[ -e "$f" || -L "$f" ]]; then
     managed "$f" || { echo "Unrecognized $f left unchanged" >&2; exit 1; }
     case "$(stat -c %s "$f")" in
       1073741824) enable_file "$f" 1024; enable_file "$extra" 1024 ;;
       2147483648) enable_file "$f" 2048 ;;
       *) echo "Unexpected $f size left unchanged" >&2; exit 1 ;;
     esac
   else
     [[ ! -e "$extra" && ! -L "$extra" ]] || { echo "Inspect standalone $extra before continuing" >&2; exit 1; }
     enable_file "$f" 2048
   fi
   swapon --show ;;
 off)
   # Validate everything before disabling either device. swapoff can fail
   # under memory pressure; never delete a file whose swapoff failed.
   for p in "$extra" "$f"; do
     if [[ -e "$p" || -L "$p" ]]; then
       managed "$p" || { echo "Unrecognized $p left unchanged" >&2; exit 1; }
     fi
   done
   for p in "$extra" "$f"; do
     if [[ -f "$p" ]]; then
       if active "$p"; then swapoff "$p"; fi
       # Only remove the entry managed by this helper; leave unrelated swap alone.
       sed -i "\\|^$p none swap sw,nofail 0 0 # revlink-managed$|d" /etc/fstab
       if awk -v p="$p" '$1==p && $3=="swap" {found=1} END{exit !found}' /etc/fstab; then
         echo "Existing fstab entry for $p retained; file not removed" >&2
       else
         rm -- "$p"
       fi
     fi
   done
   swapon --show ;;
 *) echo 'bash swap.sh on | off'; exit 2 ;;
esac
