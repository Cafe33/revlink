#!/usr/bin/env bash
set -euo pipefail
cd -- "$(dirname -- "$0")"
bash stage-test.sh
exec /opt/revlink-v42/revlink-exp9 menu
