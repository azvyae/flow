#!/bin/sh
# Check direct ELF dependencies against the providers in build/linux/nfpm.yaml.
set -eu

binary=${1:?usage: check-libraries.sh <program>}
dynamic=$(readelf -d "$binary")
libraries=$(printf '%s\n' "$dynamic" | sed -n 's/.*(NEEDED).*\[\(.*\)\]/\1/p')
if [ -z "$libraries" ]; then
    echo "check-libraries: $binary has no dynamic dependencies" >&2
    exit 1
fi

missing=""
for library in $libraries; do
    case "$library" in
        libc.so.6|libm.so.6|libdl.so.2|libpthread.so.0|libresolv.so.2|librt.so.1) ;;
        libEGL.so.1|libGLESv2.so.2|libpipewire-0.3.so.0) ;;
        libwayland-client.so.0|libwayland-cursor.so.0|libwayland-egl.so.1) ;;
        libX11.so.6|libX11-xcb.so.1|libXcursor.so.1|libXfixes.so.3) ;;
        libxkbcommon.so.0|libxkbcommon-x11.so.0) ;;
        *) missing="$missing $library" ;;
    esac
done

if [ -n "$missing" ]; then
    echo "check-libraries: $binary needs libraries without a package dependency:$missing" >&2
    echo "Add the deb and rpm providers to build/linux/nfpm.yaml and update this check." >&2
    exit 1
fi
echo "check-libraries: every library $binary links is covered"
