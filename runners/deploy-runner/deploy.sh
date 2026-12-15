#!/bin/sh
set -eu

: "${APP_NAME:?APP_NAME is required}"
: "${BRANCH:?BRANCH is required}"

case "$APP_NAME" in
  ''|.*|*[!A-Za-z0-9._-]*) echo "invalid APP_NAME" >&2; exit 64 ;;
esac
APP_DIR="${WORKSPACE_ROOT:-/workspace}/${APP_NAME}"

REPO="${REPO:-}"
if [ -n "${GIT_SSH_KEY_B64:-}" ]; then
  REPO_URL="${REPO_URL:-git@${GIT_HOST:-github.com}:${REPO}.git}"
else
  REPO_URL="${REPO_URL:-https://${GIT_HOST:-github.com}/${REPO}.git}"
fi

if [ -z "${REPO_URL}" ]; then
  echo "REPO or REPO_URL is required" >&2
  exit 64
fi

if [ -n "${GIT_SSH_KEY_B64:-}" ]; then
  mkdir -p /root/.ssh
  printf '%s' "$GIT_SSH_KEY_B64" | base64 -d > /root/.ssh/id_ed25519
  chmod 700 /root/.ssh
  chmod 600 /root/.ssh/id_ed25519
  export GIT_SSH_COMMAND="ssh -i /root/.ssh/id_ed25519 -o IdentitiesOnly=yes -o StrictHostKeyChecking=accept-new"
fi
if [ -n "${GIT_TOKEN:-}" ]; then
  cat > /usr/local/bin/git-askpass <<'ASKPASS'
#!/bin/sh
case "$1" in
  *Username*) printf '%s\n' "${GIT_USERNAME:-x-access-token}" ;;
  *Password*) printf '%s\n' "$GIT_TOKEN" ;;
  *) printf '\n' ;;
esac
ASKPASS
  chmod +x /usr/local/bin/git-askpass
  export GIT_ASKPASS=/usr/local/bin/git-askpass
  export GIT_TERMINAL_PROMPT=0
fi

if [ ! -d "$APP_DIR/.git" ]; then
  mkdir -p "$(dirname "$APP_DIR")"
  git clone "$REPO_URL" "$APP_DIR"
fi

cd "$APP_DIR"
git fetch origin "$BRANCH"
git reset --hard "origin/$BRANCH"

if [ -n "${BUILD_CMD:-}" ]; then
  echo "running BUILD_CMD"
  sh -c "$BUILD_CMD"
elif [ -f composer.json ]; then
  echo "running composer install"
  composer install --no-dev --prefer-dist --no-interaction --no-progress
elif [ -f pnpm-lock.yaml ]; then
  echo "running pnpm install && pnpm build"
  pnpm install --frozen-lockfile
  pnpm run --if-present build
elif [ -f package.json ]; then
  echo "running npm install && npm run build"
  npm install
  npm run --if-present build
elif [ -f pyproject.toml ]; then
  echo "running uv sync"
  uv sync --frozen
elif [ -f requirements.txt ]; then
  echo "running pip install"
  python3 -m pip install --break-system-packages -r requirements.txt
else
  echo "no build script detected; code has been updated only"
fi
