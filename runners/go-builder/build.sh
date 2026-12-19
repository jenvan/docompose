#!/bin/sh
set -eu

: "${APP_NAME:?APP_NAME is required}"
: "${BRANCH:?BRANCH is required}"
: "${REPO:?REPO is required}"

case "$APP_NAME" in
  ''|.*|*[!A-Za-z0-9._-]*) echo "invalid APP_NAME" >&2; exit 64 ;;
esac
APP_DIR="${WORKSPACE_ROOT:-/workspace}/${APP_NAME}"
: "${ALIYUN_REGISTRY:?ALIYUN_REGISTRY is required}"
: "${ALIYUN_NAMESPACE:?ALIYUN_NAMESPACE is required}"
: "${ALIYUN_USERNAME:?ALIYUN_USERNAME is required}"
: "${ALIYUN_PASSWORD:?ALIYUN_PASSWORD is required}"

case "$REPO" in
  *://*|git@*) REPO_URL="$REPO" ;;
  *)
    if [ -n "${GIT_SSH_KEY_B64:-}" ]; then
      REPO_URL="git@${GIT_HOST:-github.com}:${REPO}.git"
    else
      REPO_URL="https://${GIT_HOST:-github.com}/${REPO}.git"
    fi
    ;;
esac
REPO_SLUG="$REPO"
case "$REPO_SLUG" in
  git@*:*) REPO_SLUG="${REPO_SLUG#*:}" ;;
  *://*) tmp="${REPO_SLUG#*://}"; REPO_SLUG="${tmp#*/}" ;;
esac
REPO_SLUG="${REPO_SLUG%.git}"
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

if [ -n "${REF_FILTER:-}" ]; then
  filter_branch="${DOCOMPOSE_BRANCH:-${BRANCH:-}}"
  filter_ref="${DOCOMPOSE_REF:-}"
  filter_match=0
  old_ifs="$IFS"
  IFS=,
  for pattern in ${REF_FILTER}; do
    IFS="$old_ifs"
    pattern="$(printf '%s' "$pattern" | sed 's/^[[:space:]]*//;s/[[:space:]]*$//')"
    if [ -n "$pattern" ]; then
      case "$filter_branch" in $pattern) filter_match=1 ;; esac
      if [ "$filter_match" -ne 1 ] && [ -n "$filter_ref" ]; then
        case "$filter_ref" in $pattern) filter_match=1 ;; esac
      fi
    fi
    [ "$filter_match" -eq 1 ] || IFS=,
  done
  IFS="$old_ifs"
  if [ "$filter_match" -ne 1 ]; then
    echo "skipped by REF_FILTER=${REF_FILTER}"
    exit 78
  fi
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

if [ -n "$RELEASE_TAG" ] && [ "$REPO_SLUG" = "jenvan/docompose" ]; then
  if [ -z "$IMAGE_DIGEST" ]; then
    echo "could not determine image digest for release metadata" >&2
    exit 1
  fi
  MANIFEST="$(mktemp)"
  cat >"$MANIFEST" <<EOF
{"version":"${RELEASE_TAG}","image":"${KO_DOCKER_REPO}:${RELEASE_TAG}","image_digest":"sha256:${IMAGE_DIGEST}","source_commit":"${SOURCE_COMMIT}","release_url":"https://github.com/${REPO_SLUG}/releases/tag/${RELEASE_TAG}"}
EOF
  META_BRANCH="${RELEASE_META_BRANCH:-release-meta}"
  if git fetch origin "refs/heads/${META_BRANCH}:refs/remotes/origin/${META_BRANCH}"; then
    PARENT="$(git rev-parse --verify "refs/remotes/origin/${META_BRANCH}")"
  else
    PARENT=""
  fi
  BLOB="$(git hash-object -w "$MANIFEST")"
  TREE="$(printf '100644 blob %s\tlatest.json\n' "$BLOB" | git mktree)"
  if [ -n "$PARENT" ]; then
    COMMIT="$(printf 'chore: update release metadata %s\n' "$RELEASE_TAG" | git -c user.name='docompose-runner' -c user.email='runner@users.noreply.github.com' commit-tree "$TREE" -p "$PARENT")"
  else
    COMMIT="$(printf 'chore: initialize release metadata %s\n' "$RELEASE_TAG" | git -c user.name='docompose-runner' -c user.email='runner@users.noreply.github.com' commit-tree "$TREE")"
  fi
  git push origin "${COMMIT}:refs/heads/${META_BRANCH}"
  echo "published ${META_BRANCH}/latest.json for ${RELEASE_TAG} ($SOURCE_COMMIT)"
  rm -f "$MANIFEST"
  echo "updating latest tag"
  ko build --bare --push --tags latest --ldflags "-s -w -X main.version=${TAG}" "$PACKAGE" >/dev/null
fi
rm -f "$BUILD_LOG"
