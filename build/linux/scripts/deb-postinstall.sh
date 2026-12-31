#!/bin/sh
# Loads Swara's AppArmor profile now, so that Swara works before the next boot.
# Same steps as Debian's dh_apparmor. Where AppArmor is off (a container, a
# system booted without it) aa-enabled fails and nothing is done.
set -e

profile=/etc/apparmor.d/swara
if [ "$1" = "configure" ] && [ -f "$profile" ]; then
    if aa-enabled --quiet 2>/dev/null; then
        apparmor_parser -r -T -W "$profile" || true
    fi
fi

exit 0
