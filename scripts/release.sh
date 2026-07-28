#!/usr/bin/env bash
set -euo pipefail

APP_NAME="Mado-Tray"
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
APP_PATH="${ROOT_DIR}/build/bin/${APP_NAME}.app"
DIST_DIR="${ROOT_DIR}/build/dist"
GITHUB_API="https://api.github.com"
GITHUB_UPLOADS="https://uploads.github.com"

GITHUB_TOKEN=""
RELEASE_ID=""
RELEASE_HTML_URL=""
ASSET_DOWNLOAD_URL=""

cleanup() {
  unset GITHUB_TOKEN
}
trap cleanup EXIT

log() {
  printf "\n==> %s\n" "$1"
}

fail() {
  printf "%s\n" "$1" >&2
  exit 1
}

require_command() {
  command -v "$1" >/dev/null 2>&1 || fail "Missing required command: $1"
}

normalize_version() {
  local version="${1#v}"
  if [[ ! "${version}" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    fail "Invalid version '$1'. Expected format: v1.0.1 or 1.0.1"
  fi
  printf "v%s\n" "${version}"
}

resolve_version() {
  local input="${1:-}"
  if [[ -z "${input}" ]]; then
    [[ -t 0 ]] || fail "Version argument required when not running interactively (e.g. v1.0.1)"
    printf "Version (e.g. v1.0.1): "
    read -r input
  fi
  [[ -n "${input}" ]] || fail "Version is required."
  normalize_version "${input}"
}

prompt_token() {
  [[ -t 0 ]] || fail "GitHub token prompt requires an interactive terminal."
  printf "GitHub token (repo write access; not saved): "
  read -r -s GITHUB_TOKEN
  printf "\n"
  [[ -n "${GITHUB_TOKEN}" ]] || fail "GitHub token is required."
}

detect_repo() {
  local remote
  remote="$(git -C "${ROOT_DIR}" remote get-url origin 2>/dev/null || true)"
  if [[ "${remote}" =~ github\.com[:/]([^/]+)/([^/.]+)(\.git)?$ ]]; then
    printf "%s/%s\n" "${BASH_REMATCH[1]}" "${BASH_REMATCH[2]}"
    return
  fi
  printf "jonathanhecl/mado-tray\n"
}

detect_default_branch() {
  local branch
  branch="$(git -C "${ROOT_DIR}" rev-parse --abbrev-ref HEAD 2>/dev/null || true)"
  if [[ -n "${branch}" && "${branch}" != "HEAD" ]]; then
    printf "%s\n" "${branch}"
    return
  fi
  printf "main\n"
}

# gh_request METHOD URL OUT_FILE [DATA_FILE] [CONTENT_TYPE]
gh_request() {
  local method="$1" url="$2" out_file="$3" data_file="${4:-}" content_type="${5:-application/json}"
  local -a args=(
    -sS -o "${out_file}" -w "%{http_code}" -X "${method}"
    -H "Authorization: Bearer ${GITHUB_TOKEN}"
    -H "Accept: application/vnd.github+json"
    -H "X-GitHub-Api-Version: 2022-11-28"
  )
  if [[ -n "${data_file}" ]]; then
    args+=(-H "Content-Type: ${content_type}" --data-binary @"${data_file}")
  fi
  curl "${args[@]}" "${url}"
}

json_get() {
  python3 - "$1" "$2" <<'PY'
import json
import sys

with open(sys.argv[1]) as fh:
    try:
        data = json.load(fh)
    except ValueError:
        print("")
        raise SystemExit(0)

current = data
for key in sys.argv[2].split("."):
    if isinstance(current, dict):
        current = current.get(key)
    else:
        current = None
    if current is None:
        break

print("" if current is None else current)
PY
}

create_or_get_release() {
  local repo="$1" version="$2" branch="$3"
  local body payload code

  body="$(mktemp)"
  payload="$(mktemp)"

  python3 - "${version}" "${branch}" >"${payload}" <<'PY'
import json
import sys

version, branch = sys.argv[1], sys.argv[2]
print(json.dumps({
    "tag_name": version,
    "target_commitish": branch,
    "name": f"Mado-Tray {version}",
    "body": (
        f"Mado-Tray {version}\n\n"
        "Download the zip asset, unzip it and move Mado-Tray.app to /Applications."
    ),
    "draft": False,
    "prerelease": False,
}))
PY

  code="$(gh_request POST "${GITHUB_API}/repos/${repo}/releases" "${body}" "${payload}")"
  rm -f "${payload}"

  if [[ "${code}" != "201" ]]; then
    code="$(gh_request GET "${GITHUB_API}/repos/${repo}/releases/tags/${version}" "${body}")"
    if [[ "${code}" != "200" ]]; then
      cat "${body}" >&2 || true
      rm -f "${body}"
      fail "Could not create or find release ${version} (HTTP ${code})"
    fi
    log "Reusing existing release ${version}"
  fi

  RELEASE_ID="$(json_get "${body}" id)"
  RELEASE_HTML_URL="$(json_get "${body}" html_url)"
  rm -f "${body}"

  [[ -n "${RELEASE_ID}" ]] || fail "Release id not found in GitHub response."
}

upload_release_asset() {
  local repo="$1" release_id="$2" zip_path="$3"
  local name body code asset_id
  name="$(basename "${zip_path}")"
  body="$(mktemp)"

  code="$(gh_request GET "${GITHUB_API}/repos/${repo}/releases/${release_id}/assets?per_page=100" "${body}")"
  if [[ "${code}" == "200" ]]; then
    asset_id="$(python3 - "${body}" "${name}" <<'PY'
import json
import sys

with open(sys.argv[1]) as fh:
    assets = json.load(fh)

for asset in assets if isinstance(assets, list) else []:
    if asset.get("name") == sys.argv[2]:
        print(asset.get("id", ""))
        break
PY
)"
    if [[ -n "${asset_id}" ]]; then
      log "Replacing existing asset ${name}"
      gh_request DELETE "${GITHUB_API}/repos/${repo}/releases/assets/${asset_id}" "${body}" >/dev/null
    fi
  fi

  code="$(gh_request POST \
    "${GITHUB_UPLOADS}/repos/${repo}/releases/${release_id}/assets?name=${name}" \
    "${body}" "${zip_path}" "application/zip")"

  if [[ "${code}" != "201" ]]; then
    cat "${body}" >&2 || true
    rm -f "${body}"
    fail "Asset upload failed (HTTP ${code})"
  fi

  ASSET_DOWNLOAD_URL="$(json_get "${body}" browser_download_url)"
  rm -f "${body}"
}

cd "${ROOT_DIR}"

require_command git
require_command curl
require_command ditto
require_command python3

VERSION="$(resolve_version "${1:-}")"
ZIP_NAME="${APP_NAME}-${VERSION}.zip"
ZIP_PATH="${DIST_DIR}/${ZIP_NAME}"
REPO="$(detect_repo)"
BRANCH="$(detect_default_branch)"

log "Release ${APP_NAME} ${VERSION} -> ${REPO} (${BRANCH})"
prompt_token

log "Building app"
bash "${ROOT_DIR}/scripts/build-app.sh"

[[ -d "${APP_PATH}" ]] || fail "App bundle not found at ${APP_PATH}"

log "Creating zip"
mkdir -p "${DIST_DIR}"
rm -f "${ZIP_PATH}"
ditto -c -k --sequesterRsrc --keepParent "${APP_PATH}" "${ZIP_PATH}"
[[ -f "${ZIP_PATH}" ]] || fail "Zip was not created at ${ZIP_PATH}"

log "Creating tag and release ${VERSION}"
create_or_get_release "${REPO}" "${VERSION}" "${BRANCH}"

log "Uploading release asset"
upload_release_asset "${REPO}" "${RELEASE_ID}" "${ZIP_PATH}"

log "Release complete"
printf "Local zip: %s\n" "${ZIP_PATH}"
printf "Release:   %s\n" "${RELEASE_HTML_URL}"
printf "Download:  %s\n" "${ASSET_DOWNLOAD_URL}"
