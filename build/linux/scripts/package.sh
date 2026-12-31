#!/usr/bin/env bash
# Package an amd64 Flow binary from the repository root.
set -euo pipefail

export FLOW_BINARY=${1:?binary path required}
work=${2:?staging directory required}
output=${3:?output directory required}
export VERSION=${4:?version required}

id=dev.azvya.flow
export FLOW_METAINFO="$work/$id.metainfo.xml"
mkdir -p "$work" "$output"
build/linux/scripts/check-libraries.sh "$FLOW_BINARY"
sed -e "s/@VERSION@/$VERSION/g" -e "s/@DATE@/$(date -u +%Y-%m-%d)/g" \
    "build/linux/$id.metainfo.xml.in" > "$FLOW_METAINFO"
if command -v desktop-file-validate >/dev/null; then
    desktop-file-validate "build/linux/$id.desktop"
fi

nfpm=github.com/goreleaser/nfpm/v2/cmd/nfpm@v2.49.2
export GOOS= GOARCH=
go run "$nfpm" package --config build/linux/nfpm.yaml --packager deb --target "$output/Flow-linux-amd64.deb"
go run "$nfpm" package --config build/linux/nfpm.yaml --packager rpm --target "$output/Flow-linux-x86_64.rpm"

BINARY="$FLOW_BINARY" DESKTOP_ID="$id" METAINFO="$FLOW_METAINFO" \
    OUTPUT="$output/Flow-linux-x86_64.AppImage" APPIMAGE_ARCH=x86_64 \
    WORK_DIR="$work/appimage" build/linux/appimage/build.sh
