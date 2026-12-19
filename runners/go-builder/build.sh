#!/bin/sh
set -eu

: "${APP_NAME:?APP_NAME is required}"
: "${BRANCH:?BRANCH is required}"

case "$APP_NAME" in
  ''|.*|*[!A-Za-z0-9._-]*) echo "invalid APP_NAME" >&2; exit 64 ;;
esac
APP_DIR="${WORKSPACE_ROOT:-/workspace}/${APP_NAME}"
: "${ALIYUN_REGISTRY:?ALIYUN_REGISTRY is required}"
: "${ALIYUN_NAMESPACE:?ALIYUN_NAMESPACE is required}"
: "${ALIYUN_USERNAME:?ALIYUN_USERNAME is required}"
: "${ALIYUN_PASSWORD:?ALIYUN_PASSWORD is required}"

REPO="${REPO:-}"
if [ -n "${GIT_SSH_KEY_B64:-}" ]; then
  REPO_URL="${REPO_URL:-git@${GIT_HOST:-github.com}:${REPO}.git}"
else
  REPO_URL="${REPO_URL:-https://${GIT_HOST:-github.com}/${REPO}.git}"
fi
IMAGE_NAME="${IMAGE_NAME:-docompose}"
PACKAGE="${BUILD_PACKAGE:-./cmd/docompose}"
TAG="${TAG:-${DOCOMPOSE_COMMIT:-latest}}"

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

for WEB_DIR in web frontend; do
  if [ -f "${WEB_DIR}/package.json" ]; then
    echo "building frontend (${WEB_DIR})"
    pnpm --dir "${WEB_DIR}" install --frozen-lockfile
    pnpm --dir "${WEB_DIR}" build
  fi
done

mkdir -p /root/.docker
AUTH=$(printf '%s:%s' "$ALIYUN_USERNAME" "$ALIYUN_PASSWORD" | base64 -w0)
cat > /root/.docker/config.json <<DOCKERCONFIG
{
  "auths": {
    "${ALIYUN_REGISTRY}": {
      "auth": "${AUTH}"
    }
  }
}
DOCKERCONFIG

export KO_DOCKER_REPO="${ALIYUN_REGISTRY}/${ALIYUN_NAMESPACE}/${IMAGE_NAME}"
# Docompose needs root (Docker socket) and a shell/wget for its compose
# healthcheck. Use an ACR-hosted Alpine base instead of ko's nonroot
# distroless default. The base image is published alongside the runner images.
export KO_DEFAULTBASEIMAGE="${KO_DEFAULTBASEIMAGE:-${ALIYUN_REGISTRY}/${ALIYUN_NAMESPACE}/alpine:3.22}"
export GIT_COMMIT="${DOCOMPOSE_COMMIT:-$(git rev-parse --short HEAD)}"

echo "building ${KO_DOCKER_REPO}:${TAG} from ${REPO_URL} (${BRANCH})"
ko build --bare --push --tags "$TAG" --ldflags "-s -w -X main.version=${TAG}" "$PACKAGE"
