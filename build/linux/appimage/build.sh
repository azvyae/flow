#!/usr/bin/env bash
# Builds Flow's AppImage: the program, its desktop entry, icons and metainfo,
# packed as a SquashFS image behind the AppImage runtime.
#
# It uses the system graphics and audio libraries. Needs mksquashfs
# (squashfs-tools) and curl.
#
# Environment, set by build/linux/scripts/package.sh:
#   BINARY         the built program
#   DESKTOP_ID     dev.azvya.flow
#   METAINFO       the metainfo file with the version filled in
#   OUTPUT         the AppImage to write
#   APPIMAGE_ARCH  x86_64 (the only architecture released)
#   WORK_DIR       scratch folder for the AppDir and the downloaded runtime
set -euo pipefail

: "${BINARY:?}" "${DESKTOP_ID:?}" "${METAINFO:?}" "${OUTPUT:?}" "${APPIMAGE_ARCH:?}" "${WORK_DIR:?}"

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
linux_dir=$(dirname "$here")

# The runtime is the small program at the front of every AppImage that mounts
# the image and runs AppRun. Pinned to a dated release and checked, so the same
# bytes go into every build. It is static and needs no libfuse2 on the user's
# system, only the fusermount3 that desktops ship.
runtime_release="20251108"
case "$APPIMAGE_ARCH" in
x86_64) runtime_sha256="2fca8b443c92510f1483a883f60061ad09b46b978b2631c807cd873a47ec260d" ;;
*)
    echo "appimage: unsupported architecture $APPIMAGE_ARCH" >&2
    exit 1
    ;;
esac
runtime="$WORK_DIR/runtime-$APPIMAGE_ARCH-$runtime_release"

command -v mksquashfs >/dev/null || {
    echo "appimage: mksquashfs not found (install squashfs-tools)" >&2
    exit 1
}

mkdir -p "$WORK_DIR"
if [ ! -f "$runtime" ]; then
    curl --fail --silent --show-error --location --retry 3 \
        --output "$runtime.part" \
        "https://github.com/AppImage/type2-runtime/releases/download/$runtime_release/runtime-$APPIMAGE_ARCH"
    mv "$runtime.part" "$runtime"
fi
echo "$runtime_sha256  $runtime" | sha256sum --check --quiet || {
    echo "appimage: the downloaded runtime does not have the expected checksum" >&2
    rm -f "$runtime"
    exit 1
}

appdir="$WORK_DIR/Flow.AppDir"
rm -rf "$appdir"
install -D -m 0755 "$BINARY" "$appdir/usr/bin/flow"
install -D -m 0755 "$here/AppRun" "$appdir/AppRun"
install -D -m 0644 "$linux_dir/$DESKTOP_ID.desktop" "$appdir/usr/share/applications/$DESKTOP_ID.desktop"
install -D -m 0644 "$METAINFO" "$appdir/usr/share/metainfo/$DESKTOP_ID.metainfo.xml"
install -D -m 0644 "$linux_dir/../../LICENSE" "$appdir/usr/share/doc/flow/LICENSE"
install -D -m 0644 "$linux_dir/../../THIRD_PARTY_NOTICES.txt" "$appdir/usr/share/doc/flow/THIRD_PARTY_NOTICES.txt"
for size in 16 32 48 64 128 256 512; do
    install -D -m 0644 "$linux_dir/icons/${size}x${size}.png" \
        "$appdir/usr/share/icons/hicolor/${size}x${size}/apps/$DESKTOP_ID.png"
done
# What the AppImage format itself asks for at the top of the image.
ln -s "usr/share/applications/$DESKTOP_ID.desktop" "$appdir/$DESKTOP_ID.desktop"
ln -s "usr/share/icons/hicolor/256x256/apps/$DESKTOP_ID.png" "$appdir/$DESKTOP_ID.png"
ln -s "$DESKTOP_ID.png" "$appdir/.DirIcon"

image="$WORK_DIR/Flow.squashfs"
rm -f "$image"
mksquashfs "$appdir" "$image" -root-owned -noappend -no-progress -quiet \
    -comp zstd -Xcompression-level 19 -b 1M -processors 2

mkdir -p "$(dirname "$OUTPUT")"
cat "$runtime" "$image" >"$OUTPUT"
chmod 0755 "$OUTPUT"
rm -rf "$appdir" "$image"
echo "appimage: wrote $OUTPUT ($(du -h "$OUTPUT" | cut -f1))"
