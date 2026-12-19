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
RELEASE_TAG=""
case "${DOCOMPOSE_REF:-}" in
  refs/tags/*)
    RELEASE_TAG="${DOCOMPOSE_REF#refs/tags/}"
    TAG="$RELEASE_TAG"
    ;;
esac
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
if [ -n "$RELEASE_TAG" ]; then
  git fetch origin "refs/tags/${RELEASE_TAG}:refs/tags/${RELEASE_TAG}"
  git reset --hard "${RELEASE_TAG}"
else
  git fetch origin "$BRANCH"
  git reset --hard "origin/$BRANCH"
fi
SOURCE_COMMIT="$(git rev-parse HEAD)"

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
BUILD_LOG="$(mktemp)"
if ! ko build --bare --push --tags "$TAG" --ldflags "-s -w -X main.version=${TAG}" "$PACKAGE" >"$BUILD_LOG" 2>&1; then
  cat "$BUILD_LOG"
  exit 1
fi
cat "$BUILD_LOG"
IMAGE_DIGEST="$(grep -Eo 'sha256:[0-9a-f]{64}' "$BUILD_LOG" | tail -n 1 | cut -d: -f2 || true)"

if [ -n "$RELEASE_TAG" ] && [ "$REPO" = "jenvan/docompose" ]; then
  if [ -n "${GITHUB_RELEASE_TOKEN:-}" ]; then
  if [ -z "$IMAGE_DIGEST" ]; then
    echo "could not determine image digest for release metadata" >&2
    exit 1
  fi
  MANIFEST="$(mktemp)"
  cat >"$MANIFEST" <<EOF
{"version":"${RELEASE_TAG}","image":"${KO_DOCKER_REPO}:${RELEASE_TAG}","image_digest":"sha256:${IMAGE_DIGEST}","source_commit":"${SOURCE_COMMIT}","release_url":"https://github.com/${REPO}/releases/tag/${RELEASE_TAG}"}
EOF
  API="https://api.github.com/repos/${REPO}"
  github_api() {
    curl -H "Authorization: Bearer ${GITHUB_RELEASE_TOKEN}" -H "Accept: application/vnd.github+json" -H "X-GitHub-Api-Version: 2022-11-28" "$@"
  }
  RELEASE_FILE="$(mktemp)"
  STATUS="$(github_api -sS --max-time 20 -o "$RELEASE_FILE" -w '%{http_code}' "${API}/releases/tags/${RELEASE_TAG}" || true)"
  if [ "$STATUS" = "404" ]; then
    PAYLOAD="$(mktemp)"
    printf '{"tag_name":"%s","name":"%s","draft":false,"prerelease":false}\n' "$RELEASE_TAG" "$RELEASE_TAG" >"$PAYLOAD"
    STATUS="$(github_api -sS --max-time 20 -o "$RELEASE_FILE" -w '%{http_code}' -X POST -H "Content-Type: application/json" --data-binary @"$PAYLOAD" "${API}/releases" || true)"
    rm -f "$PAYLOAD"
    if [ "$STATUS" = "422" ]; then
      STATUS="$(github_api -sS --max-time 20 -o "$RELEASE_FILE" -w '%{http_code}' "${API}/releases/tags/${RELEASE_TAG}" || true)"
    fi
  fi
  if [ "$STATUS" != "200" ] && [ "$STATUS" != "201" ]; then
    echo "failed to resolve GitHub release for ${RELEASE_TAG}: HTTP ${STATUS}" >&2
    cat "$RELEASE_FILE" >&2
    exit 1
  fi
  UPLOAD_URL="$(jq -r '.upload_url // empty' "$RELEASE_FILE" | sed 's/{?name,label}//')"
  ASSET_ID="$(jq -r --arg n latest.json '.assets[]? | select(.name == $n) | .id' "$RELEASE_FILE" | head -n 1)"
  if [ -n "$ASSET_ID" ]; then
    github_api -fsS --max-time 20 -X DELETE "${API}/releases/assets/${ASSET_ID}" >/dev/null
  fi
  github_api -fsS --max-time 20 -X POST -H "Content-Type: application/json" --data-binary @"$MANIFEST" "${UPLOAD_URL}?name=latest.json" >/dev/null
  echo "published GitHub release metadata for ${RELEASE_TAG} ($SOURCE_COMMIT)"
  rm -f "$MANIFEST" "$RELEASE_FILE"
  else
    echo "GITHUB_RELEASE_TOKEN not set; skipping GitHub Release metadata for ${RELEASE_TAG}"
  fi
  echo "updating latest tag"
  ko build --bare --push --tags latest --ldflags "-s -w -X main.version=${TAG}" "$PACKAGE" >/dev/null
fi
rm -f "$BUILD_LOG"
