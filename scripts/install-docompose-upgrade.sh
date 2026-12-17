#!/usr/bin/env bash
set -Eeuo pipefail
[ "$(id -u)" -eq 0 ] || { echo "run as root" >&2; exit 1; }
install -m 0755 scripts/docompose-upgrade.sh /usr/local/sbin/docompose-upgrade
install -m 0644 scripts/systemd/docompose-upgrade.path /etc/systemd/system/
install -m 0644 scripts/systemd/docompose-upgrade.service /etc/systemd/system/
install -m 0644 scripts/default/docompose-upgrade.example /etc/default/docompose-upgrade
chmod 600 /etc/default/docompose-upgrade
systemctl daemon-reload
systemctl enable --now docompose-upgrade.path
echo "installed; manual apply: sudo docompose-upgrade apply <version>"
