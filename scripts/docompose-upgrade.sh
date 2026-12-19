#!/usr/bin/env bash
# Host-side Docompose image upgrade. No helper container or Go binary is
# required. The script stops Docompose before copying data so SQLite is
# quiesced, keeps the previous image under a local rollback tag, and restores
# that image plus the data snapshot if the new version is unhealthy.
set -Eeuo pipefail
umask 077

ROOT="${DOCOMPOSE_ROOT:-/data/docompose}"
SRC="${DOCOMPOSE_SRC:-/data/docompose}"
IMAGE_REPO="${DOCOMPOSE_IMAGE_REPO:-crpi-mvl2ekt92j8iofou.cn-shenzhen.personal.cr.aliyuncs.com/jenvan/docompose}"
IMAGE_REPO="${IMAGE_REPO%/}"
STATE_DIR="${DOCOMPOSE_UPGRADE_DIR:-$ROOT/upgrade}"
REQUEST_FILE="${DOCOMPOSE_REQUEST_FILE:-$ROOT/data/.upgrade-request}"
PORT="${DOCOMPOSE_PORT:-8080}"
HEALTH_TIMEOUT="${DOCOMPOSE_HEALTH_TIMEOUT:-180}"
LOCK_FILE="$STATE_DIR/.lock"
COMPOSE_FILE="$SRC/compose.yaml"

log() { printf '[%s] %s\n' "$(date '+%F %T')" "$*"; }
die() { log "ERROR: $*" >&2; exit 1; }
usage() {
  cat <<'USAGE'
Usage:
  docompose-upgrade apply <image|version>   # e.g. v0.2.60 or registry/repo:tag
  docompose-upgrade apply --image <ref>
  docompose-upgrade apply --from-request
  docompose-upgrade request <version>       # write systemd path request
  docompose-upgrade rollback [upgrade-id]
  docompose-upgrade recover
  docompose-upgrade status

Environment:
  DOCOMPOSE_ROOT=/data/docompose
  DOCOMPOSE_SRC=/data/docompose
  DOCOMPOSE_IMAGE_REPO=<trusted-registry>/<namespace>/docompose
  DOCOMPOSE_UPGRADE_DIR=$DOCOMPOSE_ROOT/upgrade
  DOCOMPOSE_REQUEST_FILE=$DOCOMPOSE_ROOT/data/.upgrade-request
  DOCOMPOSE_PORT=8080
USAGE
}

need() { command -v "$1" >/dev/null 2>&1 || die "required command not found: $1"; }
require_root() { [ "$(id -u)" -eq 0 ] || die "run as root on the Docompose host"; }
manifest_get() {
  local file="$1" key="$2"
  sed -n "s/^${key}=//p" "$file" | head -n 1
}
with_lock() {
  mkdir -p "$STATE_DIR"
  exec 9>"$LOCK_FILE"
  flock -n 9 || die "another upgrade process is running"
}
compose() {
  docker compose -f "$COMPOSE_FILE" --project-directory "$SRC" "$@"
}
container_image() {
  docker inspect --format '{{.Config.Image}}' docompose 2>/dev/null
}
image_id() { docker image inspect --format '{{.Id}}' "$1"; }
normalize_target() {
  local arg="${1:-}" tag digest
  [ -n "$arg" ] || die "image/version is required"
  if [[ "$arg" == "$IMAGE_REPO":* ]]; then
    tag="${arg#"$IMAGE_REPO":}"
    [[ "$tag" =~ ^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$ ]] || die "invalid image tag"
    [[ "$tag" != "latest" ]] || die "latest is not allowed as an upgrade target"
    printf '%s\n' "$arg"
    return
  fi
  if [[ "$arg" == "$IMAGE_REPO"@sha256:* ]]; then
    digest="${arg#*@sha256:}"
    [[ "$digest" =~ ^[0-9a-f]{64}$ ]] || die "invalid image digest"
    printf '%s\n' "$arg"
    return
  fi
  if [[ "$arg" =~ ^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$ ]]; then
    [[ "$arg" != "latest" ]] || die "latest is not allowed as an upgrade target"
    printf '%s:%s\n' "$IMAGE_REPO" "$arg"
    return
  fi
  die "target must be an allowed repository tag/digest or a version name"
}
check_active_deployments() {
  local db="$ROOT/data/docompose.db"
  [ -f "$db" ] || return 0
  need python3
  python3 - "$db" <<'PY'
import sqlite3
import sys
path = sys.argv[1]
try:
    con = sqlite3.connect(f"file:{path}?mode=ro", uri=True)
    n = con.execute("select count(*) from deployments where status = 'running'").fetchone()[0]
except sqlite3.Error as exc:
    print(f"cannot inspect deployments: {exc}", file=sys.stderr)
    sys.exit(2)
if n:
    print(f"{n} running deployment(s); refusing upgrade", file=sys.stderr)
    sys.exit(1)
PY
}
wait_healthy() {
  local deadline=$((SECONDS + HEALTH_TIMEOUT)) status
  while [ "$SECONDS" -lt "$deadline" ]; do
    status="$(docker inspect --format '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' docompose 2>/dev/null || true)"
    if [ "$status" = "healthy" ] ||
       { [ "$status" = "running" ] && curl -fsS --max-time 2 "http://127.0.0.1:${PORT}/healthz" >/dev/null 2>&1; }; then
      curl -fsS --max-time 2 "http://127.0.0.1:${PORT}/healthz" >/dev/null 2>&1 && return 0
    fi
    sleep 2
  done
  return 1
}
set_manifest_field() {
  local file="$1" key="$2" value="$3" tmp
  [ -f "$file" ] || return 0
  tmp="${file}.tmp.$$"
  awk -v k="$key" -v v="$value" '
    BEGIN { FS=OFS="="; found=0 }
    $1 == k { print k "=" v; found=1; next }
    { print }
    END { if (!found) print k "=" v }
  ' "$file" > "$tmp"
  mv "$tmp" "$file"
}
set_manifest_status() {
  set_manifest_field "$1" status "$2"
}
set_manifest_step() {
  set_manifest_field "$1" step "$2"
  set_manifest_field "$1" updated_at "$(date -u '+%Y-%m-%dT%H:%M:%SZ')"
}
finish_manifest() {
  set_manifest_field "$1" finished_at "$(date -u '+%Y-%m-%dT%H:%M:%SZ')"
}
set_image_env() {
  local image="$1" file="$SRC/.env"
  if [ -f "$file" ] && grep -q '^DOCOMPOSE_IMAGE=' "$file"; then
    sed -i.bak "s|^DOCOMPOSE_IMAGE=.*|DOCOMPOSE_IMAGE=${image}|" "$file"
    rm -f "${file}.bak"
  else
    printf '\nDOCOMPOSE_IMAGE=%s\n' "$image" >>"$file"
  fi
  chmod 600 "$file"
}
start_image() {
  local image="$1"
  DOCOMPOSE_IMAGE="$image" compose up -d --no-deps --no-build --pull never --force-recreate docompose
}
backup_data() {
  local state="$1"
  cp -a "$ROOT/data" "$state/data" || return 1
  [ -f "$state/data/docompose.db" ] || { log "backup does not contain docompose.db"; return 1; }
}
restore_data() {
  local backup="$1"
  [[ "$ROOT" == /* && "$ROOT" != "/" ]] || die "refusing to restore unsafe root"
  [ -d "$backup" ] || die "data backup not found: $backup"
  docker rm -f docompose >/dev/null 2>&1 || true
  rm -rf -- "$ROOT/data"
  cp -a "$backup" "$ROOT/data"
}
write_manifest() {
  local file="$1" id="$2" old_image="$3" rollback_image="$4" target="$5" backup="$6"
  cat >"$file" <<MANIFEST
id=${id}
old_image=${old_image}
rollback_image=${rollback_image}
target_image=${target}
data_backup=${backup}
started_at=$(date -u '+%Y-%m-%dT%H:%M:%SZ')
updated_at=$(date -u '+%Y-%m-%dT%H:%M:%SZ')
finished_at=
step=starting
status=started
error=
MANIFEST
  printf '%s\n' "$id" >"$STATE_DIR/latest"
}
rollback_state() {
  local state="$1" manifest="$state/manifest"
  local rollback_image backup
  rollback_image="$(manifest_get "$manifest" rollback_image)"
  backup="$(manifest_get "$manifest" data_backup)"
  [ -n "$rollback_image" ] && [ -n "$backup" ] || die "rollback manifest is incomplete"
  docker image inspect "$rollback_image" >/dev/null 2>&1 || die "rollback image missing: $rollback_image"
  [ -f "$backup/docompose.db" ] || die "rollback data backup is not ready; leaving current container untouched"
  set_manifest_status "$manifest" recovery_required
  set_manifest_step "$manifest" rolling_back
  log "rolling back to ${rollback_image}"
  compose stop docompose >/dev/null 2>&1 || true
  restore_data "$backup"
  if ! start_image "$rollback_image"; then
    set_manifest_status "$manifest" recovery_required
    set_manifest_field "$manifest" error "rollback container failed to start"
    finish_manifest "$manifest"
    log "ERROR: rollback container failed to start"
    return 1
  fi
  if ! wait_healthy; then
    set_manifest_status "$manifest" recovery_required
    set_manifest_field "$manifest" error "rollback container is unhealthy"
    finish_manifest "$manifest"
    log "ERROR: rollback container is unhealthy"
    return 1
  fi
  set_image_env "$rollback_image"
  set_manifest_status "$manifest" rolled_back
  set_manifest_step "$manifest" rolled_back
  set_manifest_field "$manifest" error ""
  finish_manifest "$manifest"
  log "rollback succeeded"
}
cmd_apply() {
  require_root
  need docker; need curl; need flock
  with_lock
  [ -f "$COMPOSE_FILE" ] || die "compose file not found: $COMPOSE_FILE"
  local target="" id old_image rollback_image old_id target_id state manifest
  if [ "${1:-}" = "--from-request" ]; then
    [ -f "$REQUEST_FILE" ] || die "request file not found: $REQUEST_FILE"
    target="$(head -n 1 "$REQUEST_FILE" | tr -d '\r\n')"
    rm -f -- "$REQUEST_FILE"
    target="$(normalize_target "$target")"
  elif [ "${1:-}" = "--image" ]; then
    [ -n "${2:-}" ] || die "--image requires a reference"
    target="$(normalize_target "$2")"
  else
    [ -n "${1:-}" ] || { usage >&2; exit 64; }
    target="$(normalize_target "$1")"
  fi
  [ -n "$target" ] || die "empty upgrade target"
  check_active_deployments || die "active deployment detected"
  old_image="$(container_image)" || die "docompose container or image not found"
  old_id="$(image_id "$old_image")" || die "old image not found: $old_image"
  id="$(date -u '+%Y%m%d-%H%M%S')-$$"
  rollback_image="docompose-rollback-${id}"
  state="$STATE_DIR/$id"
  manifest="$state/manifest"
  mkdir -p "$state"
  write_manifest "$manifest" "$id" "$old_image" "$rollback_image" "$target" "$state/data"
  set_manifest_step "$manifest" pulling
  log "preserving old image as ${rollback_image}"
  docker tag "$old_image" "$rollback_image"
  log "pulling ${target}"
  if ! docker pull "$target"; then
    set_manifest_status "$manifest" failed
    set_manifest_field "$manifest" error "pull failed"
    finish_manifest "$manifest"
    die "pull failed; nothing was changed"
  fi
  if ! target_id="$(image_id "$target")"; then
    set_manifest_status "$manifest" failed
    set_manifest_field "$manifest" error "target image missing after pull"
    finish_manifest "$manifest"
    die "target image missing after pull"
  fi
  if [ "$target_id" = "$old_id" ]; then
    set_manifest_status "$manifest" failed
    set_manifest_field "$manifest" error "target image is identical to the running image"
    finish_manifest "$manifest"
    die "target image is identical to the running image"
  fi

  set_manifest_step "$manifest" stopping
  if ! compose stop docompose; then
    set_manifest_status "$manifest" failed
    set_manifest_field "$manifest" error "failed to stop old container"
    finish_manifest "$manifest"
    die "failed to stop old container; no data was changed"
  fi
  set_manifest_step "$manifest" backing_up
  if ! backup_data "$state"; then
    log "backup failed; attempting to restart old image"
    if start_image "$rollback_image" && wait_healthy; then
      set_image_env "$rollback_image"
      set_manifest_status "$manifest" rolled_back
      set_manifest_field "$manifest" error "backup failed"
      finish_manifest "$manifest"
      log "old image restored; data was not replaced"
    else
      set_manifest_status "$manifest" recovery_required
      set_manifest_field "$manifest" error "backup failed and old image did not restart"
      finish_manifest "$manifest"
      log "ERROR: failed to restore old image after backup failure"
    fi
    exit 1
  fi
  set_manifest_step "$manifest" starting_target
  if ! start_image "$target"; then
    log "target failed to start; rolling back"
    rollback_state "$state" || true
    exit 1
  fi
  set_manifest_step "$manifest" health_check
  if ! wait_healthy; then
    log "target failed health check; rolling back"
    rollback_state "$state" || true
    exit 1
  fi
  set_image_env "$target"
  set_manifest_status "$manifest" succeeded
  set_manifest_step "$manifest" finished
  finish_manifest "$manifest"
  log "upgrade succeeded: ${target}"
}

cmd_request() {
  require_root
  need docker; need flock
  [ $# -eq 1 ] || die "request requires one version"
  local target
  target="$(normalize_target "$1")"
  mkdir -p "$(dirname "$REQUEST_FILE")"
  [ ! -e "$REQUEST_FILE" ] || die "a request is already pending"
  printf '%s\n' "$target" >"$REQUEST_FILE"
  chmod 600 "$REQUEST_FILE"
  log "upgrade request queued: ${target}"
}

cmd_rollback() {
  require_root
  need docker; need curl; need flock
  with_lock
  local id="${1:-}"
  [ -n "$id" ] || id="$(cat "$STATE_DIR/latest" 2>/dev/null || true)"
  [ -n "$id" ] || die "no previous upgrade manifest"
  local state="$STATE_DIR/$id"
  [ -f "$state/manifest" ] || die "upgrade manifest not found: $state/manifest"
  rollback_state "$state"
}

cmd_recover() {
  require_root
  need docker; need curl; need flock
  with_lock
  local id="${1:-}"
  [ -n "$id" ] || id="$(cat "$STATE_DIR/latest" 2>/dev/null || true)"
  [ -n "$id" ] || die "no upgrade manifest for recovery"
  local state="$STATE_DIR/$id"
  [ -f "$state/manifest" ] || die "upgrade manifest not found: $state/manifest"
  log "starting explicit recovery for ${id}"
  rollback_state "$state"
}

cmd_status() {
  local id="${1:-}"
  [ -n "$id" ] || id="$(cat "$STATE_DIR/latest" 2>/dev/null || true)"
  [ -n "$id" ] || die "no upgrade manifest"
  local state="$STATE_DIR/$id"
  [ -f "$state/manifest" ] || die "upgrade manifest not found: $state/manifest"
  cat "$state/manifest"
  if grep -q '^status=recovery_required$' "$state/manifest"; then
    echo "recovery_required=1"
  fi
}

case "${1:-}" in
  apply) shift; cmd_apply "$@" ;;
  request) shift; cmd_request "$@" ;;
  rollback) shift; cmd_rollback "$@" ;;
  recover) shift; cmd_recover "$@" ;;
  status) shift; cmd_status "$@" ;;
  -h|--help|help|"") usage ;;
  *) usage >&2; exit 64 ;;
esac
