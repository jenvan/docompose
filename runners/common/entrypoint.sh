#!/bin/sh
set -eu

# Git credentials can be supplied either by the runner environment or by a
# webhook parameter. Prefer a base64-encoded key so it survives .env parsing.
if [ -n "${GIT_SSH_KEY_B64:-}" ]; then
  mkdir -p /root/.ssh
  printf '%s' "$GIT_SSH_KEY_B64" | base64 -d > /root/.ssh/id_ed25519
  chmod 700 /root/.ssh
  chmod 600 /root/.ssh/id_ed25519
  ssh-keyscan -H github.com gitlab.com >> /root/.ssh/known_hosts 2>/dev/null || true
fi

exec "$@"
