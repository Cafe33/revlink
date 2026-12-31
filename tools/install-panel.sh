#!/usr/bin/env bash
set -euo pipefail
[[ $EUID == 0 ]] || { echo 'Run as root'; exit 1; }
[[ -x /opt/revlink-v42/revlink ]] || { echo 'Install RevLink first'; exit 1; }
for tool in curl unzip sha256sum; do command -v "$tool" >/dev/null || { echo "Missing $tool"; exit 1; }; done
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
cd "$tmp"
curl -fSL --retry 3 --connect-timeout 15 https://raw.githubusercontent.com/Cafe33/revlink/d78ff7f4c202618b945e2f2318c58c700c474f0d/revlink-panel-4511.zip -o panel.zip
echo '96a5f2dcd925136bdd748bba463841cd9c4f02bae3f94aaecf51024bf7d82e2d  panel.zip' | sha256sum -c -
unzip -q panel.zip
bash install-panel.sh
