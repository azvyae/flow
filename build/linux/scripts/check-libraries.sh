#!/bin/sh
# Fails if the program needs a shared library that the deb and rpm packages do
# not depend on (build/linux/nfpm.yaml). It reads the libraries the program
# itself names; what those pull in is their packages' business.
#
#   check-libraries.sh bin/swara
set -eu

binary=${1:?usage: check-libraries.sh <program>}

# Every library named here is provided by a dependency in nfpm.yaml, for deb
# and for rpm. Keep the two files in step.
covered="
libc.so.6 libm.so.6 libdl.so.2 libpthread.so.0 libresolv.so.2 librt.so.1
libgtk-4.so.1
libwebkitgtk-6.0.so.4
libjavascriptcoregtk-6.0.so.1
libsoup-3.0.so.0
libglib-2.0.so.0 libgobject-2.0.so.0 libgio-2.0.so.0
libX11.so.6
libpipewire-0.3.so.0
"

missing=""
for library in $(readelf -d "$binary" | sed -n 's/.*(NEEDED).*\[\(.*\)\]/\1/p'); do
    case " $(echo $covered) " in
    *" $library "*) ;;
    *) missing="$missing $library" ;;
    esac
done

if [ -n "$missing" ]; then
    echo "check-libraries: $binary needs libraries that no package dependency provides:$missing" >&2
    echo "Add them to 'depends' (deb and rpm) in build/linux/nfpm.yaml and to 'covered' in this script." >&2
    exit 1
fi
echo "check-libraries: every library $binary needs is a package dependency"
