#!/usr/bin/env bash
set -euo pipefail
[[ $EUID == 0 ]] || { echo 'Run as root'; exit 1; }
[[ -x /opt/revlink-v42/revlink ]] || { echo 'Install RevLink first'; exit 1; }
for tool in curl unzip sha256sum; do command -v "$tool" >/dev/null || { echo "Missing $tool"; exit 1; }; done
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
cd "$tmp"
curl -fSL --retry 3 --connect-timeout 15 https://raw.githubusercontent.com/Cafe33/revlink/main/revlink-panel-4510.zip -o panel.zip
echo '5b1b5c48fed71c07267820a7f77d251cd7f2da62e9a2228cddbf9e1b8c3819d7  panel.zip' | sha256sum -c -
unzip -q panel.zip
bash install-panel.sh
