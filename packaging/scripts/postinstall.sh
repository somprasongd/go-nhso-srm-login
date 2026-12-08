#!/bin/sh
# The agent starts in every desktop session by itself. A session that is open
# while the package is installed has to learn the new unit first, or the user
# has to log in again.

set -e

for name in $(loginctl list-users --no-legend 2>/dev/null | awk '{print $2}'); do
    systemctl --user -M "$name@" daemon-reload >/dev/null 2>&1 || true
done

exit 0
