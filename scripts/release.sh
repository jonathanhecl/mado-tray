#!/usr/bin/env bash
set -euo pipefail

APP_NAME="Mado-Tray"
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
APP_PATH="${ROOT_DIR}/build/bin/${APP_NAME}.app"
RESOURCES_DIR="${ROOT_DIR}/resources"
GITHUB_API="https://api.github.com"

GITHUB_TOKEN=""

cleanup() {
  unset GITHUB_TOKEN
}
trap cleanup EXIT

log() {
  printf "\n==> %s\n" "$1"
}

require_command() {
  if ! command -v "$1" >/dev/null 2>&1; then
    printf "Missing required command: %s\n" "$1" >&2
    exit 1
  fi
}

normalize_version() {
  local version="$1"
  version="${version#v}"
  if [[ ! "${version}" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    printf "Invalid version %q. Expected format: v1.0.1 or 1.0.1\n" "$1" >&2
    exit 1
  fi
  printf "v%s\n" "${version}"
}

resolve_version() {
  local input="${1:-}"
  if [[ -z "${input}" ]]; then
    if [[ ! -t 0 ]]; then
      printf "Version argument required when not running interactively (e.g. v1.0.1)\n" >&2
      exit 1
    fi
    printf "Version (e.g. v1.0.1): "
    read -r input
  fi
  if [[ -z "${input}" ]]; then
    printf "Version is required.\n" >&2
    exit 1
  fi
  normalize_version "${input}"
}

prompt_token() {
  if [[ ! -t 0 ]]; then
    printf "GitHub token prompt requires an interactive terminal.\n" >&2
    exit 1
  fi
  printf "GitHub token (repo write access; not saved): "
  read -r -s GITHUB_TOKEN
  printf "\n"
  if [[ -z "${GITHUB_TOKEN}" ]]; then
    printf "GitHub token is required.\n" >&2
    exit 1
  fi
}

detect_repo() {
  local remote
  remote="$(git -C "${ROOT_DIR}" remote get-url origin 2>/dev/null || true)"
  if [[ -z "${remote}" ]]; then
    printf "jonathanhecl/mado-tray\n"
    return
  fi

  # git@github.com:owner/repo.git or https://github.com/owner/repo.git
  if [[ "${remote}" =~ github\.com[:/]([^/]+)/([^/.]+)(\.git)?$ ]]; then
    printf "%s/%s\n" "${BASH_REMATCH[1]}" "${BASH_REMATCH[2]}"
    return
  fi

  printf "jonathanhecl/mado-tray\n"
}

ensure_gitignore_zip_ignore() {
  local gitignore="${ROOT_DIR}/.gitignore"
  local line="resources/*.zip"
  if [[ ! -f "${gitignore}" ]]; then
    printf "%s\n" "${line}" >"${gitignore}"
    return
  fi
  if ! grep -qxF "${line}" "${gitignore}"; then
    printf "\n%s\n" "${line}" >>"${gitignore}"
  fi
}

upload_zip() {
  local repo="$1"
  local version="$2"
  local zip_path="$3"
  local remote_path="resources/$(basename "${zip_path}")"
  local api_url="${GITHUB_API}/repos/${repo}/contents/${remote_path}"
  local sha=""
  local response_file
  local http_code
  local existing

  response_file="$(mktemp)"
  existing="$(mktemp)"

  http_code="$(curl -sS -o "${existing}" -w "%{http_code}" \
    -H "Authorization: Bearer ${GITHUB_TOKEN}" \
    -H "Accept: application/vnd.github+json" \
    -H "X-GitHub-Api-Version: 2022-11-28" \
    "${api_url}" || true)"

  if [[ "${http_code}" == "200" ]]; then
    sha="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1])).get("sha",""))' "${existing}")"
  elif [[ "${http_code}" != "404" ]]; then
    printf "Failed to check existing file on GitHub (HTTP %s)\n" "${http_code}" >&2
    cat "${existing}" >&2 || true
    rm -f "${existing}" "${response_file}"
    exit 1
  fi
  rm -f "${existing}"

  python3 - "${zip_path}" "${version}" "${sha}" <<'PY' >"${response_file}.json"
import base64
import json
import sys

zip_path, version, sha = sys.argv[1], sys.argv[2], sys.argv[3]
with open(zip_path, "rb") as fh:
    content = base64.b64encode(fh.read()).decode("ascii")

payload = {
    "message": f"Release Mado-Tray {version}",
    "content": content,
}
if sha:
    payload["sha"] = sha

print(json.dumps(payload))
PY

  http_code="$(curl -sS -o "${response_file}" -w "%{http_code}" \
    -X PUT \
    -H "Authorization: Bearer ${GITHUB_TOKEN}" \
    -H "Accept: application/vnd.github+json" \
    -H "X-GitHub-Api-Version: 2022-11-28" \
    -H "Content-Type: application/json" \
    --data-binary @"${response_file}.json" \
    "${api_url}")"

  rm -f "${response_file}.json"

  if [[ "${http_code}" != "200" && "${http_code}" != "201" ]]; then
    printf "Upload failed (HTTP %s)\n" "${http_code}" >&2
    cat "${response_file}" >&2 || true
    rm -f "${response_file}"
    exit 1
  fi

  python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); c=d.get("content") or {}; print(c.get("html_url") or c.get("download_url") or "")' "${response_file}"
  rm -f "${response_file}"
}

cd "${ROOT_DIR}"

require_command git
require_command curl
require_command ditto
require_command python3
require_command bash

VERSION="$(resolve_version "${1:-}")"
ZIP_NAME="${APP_NAME}-${VERSION}.zip"
ZIP_PATH="${RESOURCES_DIR}/${ZIP_NAME}"
REPO="$(detect_repo)"

log "Release ${APP_NAME} ${VERSION} -> ${REPO}"
prompt_token

ensure_gitignore_zip_ignore

log "Building app"
bash "${ROOT_DIR}/scripts/build-app.sh"

if [[ ! -d "${APP_PATH}" ]]; then
  printf "App bundle not found at %s\n" "${APP_PATH}" >&2
  exit 1
fi

log "Creating zip"
mkdir -p "${RESOURCES_DIR}"
rm -f "${ZIP_PATH}"
ditto -c -k --sequesterRsrc --keepParent "${APP_PATH}" "${ZIP_PATH}"

if [[ ! -f "${ZIP_PATH}" ]]; then
  printf "Zip was not created at %s\n" "${ZIP_PATH}" >&2
  exit 1
fi

log "Uploading to GitHub resources/"
HTML_URL="$(upload_zip "${REPO}" "${VERSION}" "${ZIP_PATH}")"

log "Release complete"
printf "Local zip: %s\n" "${ZIP_PATH}"
printf "GitHub:    %s\n" "${HTML_URL}"
printf "Raw URL:   https://github.com/%s/raw/main/resources/%s\n" "${REPO}" "${ZIP_NAME}"
