#!/usr/bin/env bash
set -euo pipefail

platform=${1:?platform required}
binary=${2:?program required}
mkdir -p smoke
log=smoke/flow.log
"$binary" >"$log" 2>&1 &
pid=$!
trap 'kill "$pid" 2>/dev/null || true; cat "$log"' EXIT

ready=false
for ((i = 0; i < 40; i++)); do
    kill -0 "$pid" 2>/dev/null || break
    if grep -q 'interface ready' "$log"; then
        ready=true
        break
    fi
    sleep 1
done

case "$platform" in
    linux) import -window root smoke/linux.png ;;
    macos) screencapture -x smoke/macos.png ;;
    *) exit 2 ;;
esac
if [ "$ready" != true ]; then
    echo "Flow did not report interface ready" >&2
    exit 1
fi
