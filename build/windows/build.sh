#!/usr/bin/env bash
set -euo pipefail

work=${1:?working directory required}
arch=${2:?target architecture required}
version=${3:?version required}
link_flags=${4:?linker flags required}

mkdir -p "$work"
# Embed the same resources as a .syso directly in the staged Windows binary.
GOOS=windows GOARCH="$arch" CGO_ENABLED=0 go build -trimpath \
    -ldflags="$link_flags -H windowsgui" -o "$work/flow.exe" .
GOOS= GOARCH= go run github.com/tc-hib/go-winres@v0.3.3 patch \
    --in build/windows/resources.json --file-version "$version.0" \
    --product-version "$version.0" "$work/flow.exe"
