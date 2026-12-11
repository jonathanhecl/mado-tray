#!/usr/bin/env bash
set -euo pipefail

# Asegurar que las rutas de Go y binarios locales estén disponibles
export PATH="$PATH:$HOME/go/bin:/usr/local/go/bin:/opt/homebrew/bin"

APP_NAME="Mado-Tray"
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
APP_PATH="${ROOT_DIR}/build/bin/${APP_NAME}.app"
RELEASES_DIR="${ROOT_DIR}/releases"
GITHUB_API="https://api.github.com"
GITHUB_UPLOADS="https://uploads.github.com"

GITHUB_TOKEN="${GITHUB_TOKEN:-}"
RELEASE_ID=""
RELEASE_HTML_URL=""
ASSET_DOWNLOAD_URL=""

cleanup() {
  unset GITHUB_TOKEN
}
trap cleanup EXIT

log() {
  printf "\n\033[1;34m==>\033[0m \033[1m%s\033[0m\n" "$1"
}

info() {
  printf "  \033[1;36mℹ\033[0m %s\n" "$1"
}

error() {
  printf "\n\033[1;31mError:\033[0m %s\n" "$1" >&2
}

fail() {
  error "$1"
  exit 1
}

require_command() {
  command -v "$1" >/dev/null 2>&1 || fail "Comando requerido no encontrado: $1"
}

normalize_version() {
  local version="${1#v}"
  if [[ ! "${version}" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9.]+)?$ ]]; then
    fail "Formato de versión inválido '$1'. Ejemplo esperado: v1.0.3 o 1.0.3"
  fi
  printf "v%s\n" "${version}"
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
    except Exception:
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

cd "${ROOT_DIR}"

require_command git
require_command curl
require_command ditto
require_command python3
require_command npm
require_command go
require_command wails

REPO="$(detect_repo)"
BRANCH="$(detect_default_branch)"

# -------------------------------------------------------------
# 1) Revisa cuál es el último tag creado y lo muestra
# -------------------------------------------------------------
log "1) Consultando último tag"
git fetch --tags origin >/dev/null 2>&1 || true

LATEST_TAG="$(git tag -l --sort=-v:refname | head -n 1)"
if [[ -z "${LATEST_TAG}" ]]; then
  LATEST_TAG="(ninguno)"
fi
info "Repositorio: ${REPO} (rama: ${BRANCH})"
info "Último tag creado: ${LATEST_TAG}"

# -------------------------------------------------------------
# 2) Pregunta por el nuevo tag / versión y el token de GitHub
# -------------------------------------------------------------
log "2) Configuración de nueva versión"
printf "\nIngresa el nuevo tag / versión (ej: v1.0.3): "
read -r INPUT_VERSION
[[ -n "${INPUT_VERSION}" ]] || fail "La versión es obligatoria."
VERSION="$(normalize_version "${INPUT_VERSION}")"

if git rev-parse "${VERSION}" >/dev/null 2>&1; then
  fail "El tag ${VERSION} ya existe en el repositorio local."
fi

if [[ -z "${GITHUB_TOKEN}" ]]; then
  printf "Ingresa tu GitHub Personal Access Token: "
  read -r -s GITHUB_TOKEN
  printf "\n"
  [[ -n "${GITHUB_TOKEN}" ]] || fail "El GitHub Token es obligatorio para publicar la release."
fi

ZIP_NAME="${APP_NAME}-${VERSION}.zip"
ZIP_PATH="${RELEASES_DIR}/${ZIP_NAME}"

# -------------------------------------------------------------
# 3) Hace el build y lo mete en un comprimido (carpeta releases/)
# -------------------------------------------------------------
log "3) Compilando aplicación y generando archivo comprimido"
mkdir -p "${RELEASES_DIR}"

log "Instalando dependencias de frontend"
if [ ! -d "node_modules" ]; then
  npm install
else
  npm install --prefer-offline --no-audit
fi

log "Compilando frontend"
npm run build

log "Compilando ${APP_NAME}.app con Wails"
BUILD_COMMIT="$(git rev-parse --short HEAD 2>/dev/null || echo none)"
BUILD_DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
wails build -ldflags "-X main.Version=${VERSION} -X main.Commit=${BUILD_COMMIT} -X main.BuildDate=${BUILD_DATE}"

[[ -d "${APP_PATH}" ]] || fail "No se encontró el bundle de la app en: ${APP_PATH}"

log "Generando archivo comprimido en releases/${ZIP_NAME}"
rm -f "${ZIP_PATH}"
ditto -c -k --sequesterRsrc --keepParent "${APP_PATH}" "${ZIP_PATH}"
[[ -f "${ZIP_PATH}" ]] || fail "No se pudo crear el archivo zip en: ${ZIP_PATH}"

ZIP_SIZE="$(du -h "${ZIP_PATH}" | cut -f1)"
info "Archivo zip creado: ${ZIP_PATH} (${ZIP_SIZE})"

# -------------------------------------------------------------
# 4) Confirmación antes de subir
# -------------------------------------------------------------
log "4) Confirmación"
printf "\nLa compilación ha finalizado exitosamente.\n"
printf "  • Tag a crear:   \033[1;32m%s\033[0m\n" "${VERSION}"
printf "  • Repositorio:   \033[1;32m%s\033[0m\n" "${REPO}"
printf "  • Archivo zip:   \033[1;32m%s\033[0m (%s)\n\n" "${ZIP_PATH}" "${ZIP_SIZE}"

read -r -p "¿Confirmas crear el tag ${VERSION}, hacer push y subir la release a GitHub? [y/N]: " CONFIRM_REPLY
case "${CONFIRM_REPLY}" in
  [yY]|[yY][eE][sS]|[sS]|[sS][iI])
    info "Confirmación recibida. Procediendo con el lanzamiento..."
    ;;
  *)
    printf "\nOperación cancelada. El archivo compilado se conserva en:\n  %s\n\n" "${ZIP_PATH}"
    exit 0
    ;;
esac

# -------------------------------------------------------------
# 5) Tag, push y release en GitHub
# -------------------------------------------------------------
log "5) Creando tag, haciendo push y subiendo release a GitHub"

log "Creando tag local ${VERSION}"
git tag -a "${VERSION}" -m "Release ${VERSION}"

log "Haciendo push de la rama ${BRANCH} y tag ${VERSION} a origin"
git push origin "${BRANCH}"
git push origin "${VERSION}"

log "Creando Release en GitHub"
BODY_FILE="$(mktemp)"
PAYLOAD_FILE="$(mktemp)"

python3 - "${VERSION}" "${BRANCH}" >"${PAYLOAD_FILE}" <<'PY'
import json
import sys

version, branch = sys.argv[1], sys.argv[2]
print(json.dumps({
    "tag_name": version,
    "target_commitish": branch,
    "name": f"Mado-Tray {version}",
    "body": (
        f"## Mado-Tray {version}\n\n"
        "### Instalación\n"
        "1. Descarga `Mado-Tray-" + version + ".zip` adjunto a esta release.\n"
        "2. Descomprímelo y mueve `Mado-Tray.app` a tu carpeta `/Applications`.\n"
        "3. Ábrelo desde `/Applications` o actívalo como ítem de inicio en **Opciones**."
    ),
    "draft": False,
    "prerelease": False,
}))
PY

CODE="$(gh_request POST "${GITHUB_API}/repos/${REPO}/releases" "${BODY_FILE}" "${PAYLOAD_FILE}")"
rm -f "${PAYLOAD_FILE}"

if [[ "${CODE}" != "201" ]]; then
  CODE="$(gh_request GET "${GITHUB_API}/repos/${REPO}/releases/tags/${VERSION}" "${BODY_FILE}")"
  if [[ "${CODE}" != "200" ]]; then
    cat "${BODY_FILE}" >&2 || true
    rm -f "${BODY_FILE}"
    fail "No se pudo crear o encontrar la release ${VERSION} en GitHub (HTTP ${CODE})"
  fi
fi

RELEASE_ID="$(json_get "${BODY_FILE}" id)"
RELEASE_HTML_URL="$(json_get "${BODY_FILE}" html_url)"
rm -f "${BODY_FILE}"

[[ -n "${RELEASE_ID}" ]] || fail "No se pudo obtener el ID de la release de GitHub."

log "Subiendo ${ZIP_NAME} a GitHub Release..."
UPLOAD_BODY="$(mktemp)"
UPLOAD_CODE="$(gh_request POST \
  "${GITHUB_UPLOADS}/repos/${REPO}/releases/${RELEASE_ID}/assets?name=${ZIP_NAME}" \
  "${UPLOAD_BODY}" "${ZIP_PATH}" "application/zip")"

if [[ "${UPLOAD_CODE}" != "201" ]]; then
  cat "${UPLOAD_BODY}" >&2 || true
  rm -f "${UPLOAD_BODY}"
  fail "Falló la subida del asset a la release (HTTP ${UPLOAD_CODE})"
fi

ASSET_DOWNLOAD_URL="$(json_get "${UPLOAD_BODY}" browser_download_url)"
rm -f "${UPLOAD_BODY}"

log "Release publicada con éxito 🎉"
printf "\n"
printf "  • Release URL:  \033[1;32m%s\033[0m\n" "${RELEASE_HTML_URL}"
printf "  • Descarga:     \033[1;32m%s\033[0m\n" "${ASSET_DOWNLOAD_URL}"
printf "  • Archivo zip:  %s\n\n" "${ZIP_PATH}"
