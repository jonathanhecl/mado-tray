#!/usr/bin/env bash
# Compiles Mado-Tray locally, tags the code, pushes commits & tags, and creates a GitHub Release uploading the .zip asset.
#
# Usage:
#   ./release.sh                  # Interactive: reads latest tag, suggests next patch, prompts token, builds, zips, uploads
#   ./release.sh v1.0.6           # Specific version
#   ./release.sh v1.0.6 -f        # Force / override existing tag & release
#   ./release.sh -h | --help      # Show this help message

set -euo pipefail

# Asegurar que las rutas de Go y binarios locales estén disponibles
export PATH="$PATH:$HOME/go/bin:/usr/local/go/bin:/opt/homebrew/bin"

APP_NAME="Mado-Tray"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
APP_PATH="${SCRIPT_DIR}/build/bin/${APP_NAME}.app"
RELEASES_DIR="${SCRIPT_DIR}/releases"
GITHUB_API="https://api.github.com"

GITHUB_TOKEN="${GITHUB_TOKEN:-}"
TOKEN=""
TMP_FILES=()

cleanup_exit() {
  unset GITHUB_TOKEN TOKEN
  if [ "${#TMP_FILES[@]}" -gt 0 ]; then
    rm -f "${TMP_FILES[@]}" 2>/dev/null || true
  fi
}
trap cleanup_exit EXIT

usage() {
  cat <<'EOF'
Uso:
  ./release.sh                  # Interactivo: detecta último tag, sugiere siguiente patch, compila, empaqueta y publica
  ./release.sh v1.0.6           # Versión específica (el prefijo 'v' es opcional)
  ./release.sh v1.0.6 -f        # Fuerza / sobrescribe el tag y la release existente (--force)
  ./release.sh -h | --help      # Muestra esta ayuda
EOF
}

require_command() {
  if ! command -v "$1" >/dev/null 2>&1; then
    echo -e "\033[0;31mError: Comando requerido no encontrado: $1\033[0m" >&2
    exit 1
  fi
}

make_tmp() {
  local f
  f="$(mktemp)"
  TMP_FILES+=("$f")
  printf "%s\n" "$f"
}

# gh_request METHOD URL OUT_FILE [DATA_FILE] [CONTENT_TYPE]
gh_request() {
  local method="$1" url="$2" out_file="$3" data_file="${4:-}" content_type="${5:-application/json}"
  local -a args=(
    -sS -o "${out_file}" -w "%{http_code}" -X "${method}"
    -H "Authorization: Bearer ${TOKEN}"
    -H "Accept: application/vnd.github+json"
    -H "X-GitHub-Api-Version: 2022-11-28"
  )
  if [ -n "${data_file}" ]; then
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

# Parse CLI arguments
VERSION=""
FORCE=false
while [ "$#" -gt 0 ]; do
  case "$1" in
    -h|--help)
      usage
      exit 0
      ;;
    -f|--force)
      FORCE=true
      ;;
    -*)
      echo -e "\033[0;31mError: Opción desconocida: $1\033[0m" >&2
      usage >&2
      exit 1
      ;;
    *)
      if [ -z "$VERSION" ]; then
        VERSION="$1"
      else
        echo -e "\033[0;31mError: Argumento posicional inesperado: $1\033[0m" >&2
        usage >&2
        exit 1
      fi
      ;;
  esac
  shift
done

cd "${SCRIPT_DIR}"

require_command git
require_command curl
require_command ditto
require_command python3
require_command npm
require_command go
require_command wails

# 1. Check for Git repository
if [ ! -e "${SCRIPT_DIR}/.git" ]; then
  echo -e "\033[0;31mError: Este script debe ser ejecutado en la raíz del repositorio de Git.\033[0m" >&2
  exit 1
fi

# 2. Check for uncommitted changes
if [ -n "$(git status --porcelain)" ]; then
  echo -e "\033[0;31mError: Hay cambios locales sin commitear en el repositorio:\033[0m" >&2
  git status --porcelain >&2
  echo -e "\033[0;31mPor favor, haz commit o stash antes de continuar con el release.\033[0m" >&2
  exit 1
fi

# 3. Get current branch
BRANCH="$(git branch --show-current 2>/dev/null | tr -d '[:space:]' || true)"
if [ -z "$BRANCH" ]; then
  echo -e "\033[0;31mError: No se pudo determinar la rama actual (¿estás en estado HEAD separado?).\033[0m" >&2
  exit 1
fi

# 4. Parse Owner and Repo from remote origin URL
REMOTE_URL="$(git remote get-url origin 2>/dev/null | tr -d '[:space:]' || true)"
REMOTE_REGEX='github\.com[:/]([^/]+)/([^/]+)'
if [[ "$REMOTE_URL" =~ $REMOTE_REGEX ]]; then
  OWNER="${BASH_REMATCH[1]}"
  REPO="${BASH_REMATCH[2]%.git}"
else
  echo -e "\033[0;31mError: No se pudo determinar el propietario/repositorio de GitHub desde la URL de origin: $REMOTE_URL\033[0m" >&2
  exit 1
fi

# 5. Read latest Git version tag & calculate suggested next patch version
git fetch --tags origin >/dev/null 2>&1 || true

LATEST_TAG="$(git tag --sort=-v:refname 2>/dev/null | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+' | head -n 1 || true)"
if [ -z "$LATEST_TAG" ]; then
  LATEST_TAG="$(git describe --tags --abbrev=0 2>/dev/null || true)"
fi

SUGGESTED_VERSION=""
if [[ -n "$LATEST_TAG" ]] && [[ "$LATEST_TAG" =~ ^v([0-9]+)\.([0-9]+)\.([0-9]+)(.*)$ ]]; then
  MAJOR="${BASH_REMATCH[1]}"
  MINOR="${BASH_REMATCH[2]}"
  PATCH=$(( 10#${BASH_REMATCH[3]} + 1 ))
  SUGGESTED_VERSION="v${MAJOR}.${MINOR}.${PATCH}"
else
  SUGGESTED_VERSION="v1.0.0"
fi

# 6. Interactive prompt for version if not supplied as argument
if [ -z "$VERSION" ]; then
  echo -e "\033[0;36m=============================================\033[0m"
  echo -e "\033[0;36m   LANZAMIENTO DE NUEVA VERSIÓN (RELEASE)   \033[0m"
  echo -e "\033[0;36m   ${APP_NAME}                               \033[0m"
  echo -e "\033[0;36m=============================================\033[0m"
  if [ -n "$LATEST_TAG" ]; then
    echo -e "\033[0;90mTag / Versión actual más reciente: \033[0m\033[0;33m$LATEST_TAG\033[0m"
    echo -e "\033[0;90mSiguiente versión sugerida:        \033[0m\033[0;32m$SUGGESTED_VERSION\033[0m"
  else
    echo -e "\033[0;90mNo se encontraron tags previos. Sugerida inicial: \033[0m\033[0;32m$SUGGESTED_VERSION\033[0m"
  fi
  echo -e "\033[0;36m=============================================\033[0m"
  echo
  read -r -p "Introduce la versión a publicar [Default: $SUGGESTED_VERSION]: " USER_INPUT
  if [ -z "$USER_INPUT" ]; then
    VERSION="$SUGGESTED_VERSION"
  else
    VERSION="$(echo "$USER_INPUT" | xargs)"
  fi
fi

# 7. Normalize optional missing 'v' prefix and validate format (e.g., v1.0.0 or v1.0.0-beta.1)
if [[ "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9.]+)?$ ]]; then
  VERSION="v${VERSION}"
fi

VERSION_REGEX='^v[0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9.]+)?$'
if ! [[ "$VERSION" =~ $VERSION_REGEX ]]; then
  echo -e "\033[0;31mError: La versión debe tener el formato vX.Y.Z (ej. v1.0.6)\033[0m" >&2
  exit 1
fi

# 8. Check if tag already exists locally or remotely
OVERRIDE_TAG=false
TAG_EXISTS=false
if git tag -l "$VERSION" | grep -q "^${VERSION}$"; then
  TAG_EXISTS=true
fi
if [ "$TAG_EXISTS" = false ]; then
  if git ls-remote --tags origin "refs/tags/${VERSION}" 2>/dev/null | grep -q "${VERSION}"; then
    TAG_EXISTS=true
  fi
fi

if [ "$TAG_EXISTS" = true ]; then
  if [ "$FORCE" = true ]; then
    OVERRIDE_TAG=true
    echo -e "\033[0;33mAviso: El tag '$VERSION' ya existe. Se sobrescribirá (--force activo).\033[0m"
  else
    echo -e "\033[0;33mAviso: El tag / versión '$VERSION' ya existe.\033[0m"
    read -r -p "¿Deseas sobrescribir / pisar el tag existente y reemplazar el Release en GitHub? (y/n): " OVERRIDE_CONFIRM
    case "$OVERRIDE_CONFIRM" in
      y|Y|si|Si|SI|yes|Yes|YES)
        OVERRIDE_TAG=true
        ;;
      *)
        echo -e "\033[0;31mOperación cancelada.\033[0m" >&2
        exit 1
        ;;
    esac
  fi
fi

PREVIOUS_TAG="$(git tag --sort=-v:refname 2>/dev/null | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+' | grep -v -x "$VERSION" | head -n 1 || true)"

# 9. Request GitHub Token BEFORE running build (so no time is wasted if token is missing)
TOKEN="${GITHUB_TOKEN:-}"
if [ -z "$TOKEN" ]; then
  echo
  echo -e "\033[0;33mGitHub Personal Access Token (GITHUB_TOKEN) no detectado en el entorno.\033[0m"
  read -s -r -p "Por favor, introduce tu Token de GitHub (con permisos de repo/releases): " TOKEN
  echo
  if [ -z "$TOKEN" ]; then
    echo -e "\033[0;31mError: Se requiere un token de GitHub para subir el release.\033[0m" >&2
    exit 1
  fi
fi

ZIP_NAME="${APP_NAME}-${VERSION}.zip"
ZIP_PATH="${RELEASES_DIR}/${ZIP_NAME}"

echo
echo -e "\033[0;36m=============================================\033[0m"
echo -e "\033[0;36m   PREPARANDO LANZAMIENTO                    \033[0m"
echo -e "\033[0;36m=============================================\033[0m"
if [ -n "$PREVIOUS_TAG" ]; then
  echo -e "Tag previo:     \033[0;33m$PREVIOUS_TAG\033[0m"
fi
echo -e "Versión final:  \033[0;32m$VERSION\033[0m"
if [ "$OVERRIDE_TAG" = true ]; then
  echo -e "Modo:           \033[0;33mPISAR / REEMPLAZAR RELEASE EXISTENTE\033[0m"
else
  echo -e "Modo:           \033[0;32mNUEVA VERSIÓN\033[0m"
fi
echo "Repositorio:    $OWNER/$REPO"
echo "Rama origen:    $BRANCH"
echo "Archivo zip:    releases/${ZIP_NAME}"
echo -e "\033[0;36m=============================================\033[0m"
echo

read -r -p "¿Deseas continuar con la verificación, compilación y subida? (y/n): " CONFIRMATION
case "$CONFIRMATION" in
  y|Y|si|Si|SI|yes|Yes|YES) ;;
  *)
    echo -e "\033[0;33mOperación cancelada.\033[0m"
    exit 0
    ;;
esac

# 10. Run tests & vet first
echo
echo -e "\033[0;36m[1/5] Ejecutando tests unitarios y validación de código...\033[0m"
go vet ./...
go test -count=1 ./...

# 11. Build frontend, Wails macOS app bundle and package into releases/
echo
echo -e "\033[0;36m[2/5] Compilando ${APP_NAME}.app con Wails y empaquetando en releases/${ZIP_NAME}...\033[0m"
mkdir -p "${RELEASES_DIR}"

echo "Instalando dependencias de frontend..."
if [ ! -d "node_modules" ]; then
  npm install
else
  npm install --prefer-offline --no-audit
fi

echo "Compilando frontend..."
npm run build

echo "Compilando ${APP_NAME}.app con Wails..."
BUILD_COMMIT="$(git rev-parse --short HEAD 2>/dev/null || echo none)"
BUILD_DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
wails build -ldflags "-X main.Version=${VERSION} -X main.Commit=${BUILD_COMMIT} -X main.BuildDate=${BUILD_DATE}"

if [ ! -d "${APP_PATH}" ]; then
  echo -e "\033[0;31mError: No se encontró el bundle de la app en: ${APP_PATH}\033[0m" >&2
  exit 1
fi

# Wails reutiliza el bundle y solo reemplaza el binario interno; actualizamos la fecha para Finder.
touch "${APP_PATH}"

rm -f "${ZIP_PATH}"
ditto -c -k --sequesterRsrc --keepParent "${APP_PATH}" "${ZIP_PATH}"

if [ ! -f "${ZIP_PATH}" ]; then
  echo -e "\033[0;31mError: No se pudo crear el archivo zip en: ${ZIP_PATH}\033[0m" >&2
  exit 1
fi

ZIP_SIZE="$(du -h "${ZIP_PATH}" | cut -f1)"
echo -e "\033[0;32mArchivo zip creado: ${ZIP_PATH} (${ZIP_SIZE})\033[0m"

# 12. Everything built successfully — now tag and push to Git
echo
echo -e "\033[0;36m[3/5] Creando tag local y empujando a GitHub...\033[0m"
if [ "$OVERRIDE_TAG" = true ]; then
  git tag -f -a "$VERSION" -m "Release ${VERSION}"
else
  git tag -a "$VERSION" -m "Release ${VERSION}"
fi

cleanup_tag() {
  if [ "$OVERRIDE_TAG" = false ]; then
    echo -e "\033[0;31mError durante operaciones de Git. Borrando tag local $VERSION...\033[0m" >&2
    git tag -d "$VERSION" >/dev/null 2>&1 || true
  fi
}
trap cleanup_tag ERR

echo "Subiendo commits de la rama '$BRANCH' a origin..."
git push origin "$BRANCH"

echo "Subiendo tag '$VERSION' a origin..."
if [ "$OVERRIDE_TAG" = true ]; then
  git push origin --force "$VERSION"
else
  git push origin "$VERSION"
fi

trap - ERR

# 13. Create / Recreate Release in GitHub via API (with auto-generated Full Changelog)
echo
echo -e "\033[0;36m[4/5] Gestionando Release en la API de GitHub...\033[0m"

if [ "$OVERRIDE_TAG" = true ]; then
  EXISTING_BODY="$(make_tmp)"
  EXISTING_CODE="$(gh_request GET "${GITHUB_API}/repos/${OWNER}/${REPO}/releases/tags/${VERSION}" "${EXISTING_BODY}")"
  if [ "$EXISTING_CODE" = "200" ]; then
    EXISTING_REL_ID="$(json_get "${EXISTING_BODY}" id)"
    if [ -n "$EXISTING_REL_ID" ]; then
      echo -e "\033[0;33mEliminando release anterior en GitHub (ID: ${EXISTING_REL_ID})...\033[0m"
      DEL_BODY="$(make_tmp)"
      gh_request DELETE "${GITHUB_API}/repos/${OWNER}/${REPO}/releases/${EXISTING_REL_ID}" "${DEL_BODY}" >/dev/null || true
      sleep 1
    fi
  fi
fi

PAYLOAD_FILE="$(make_tmp)"
python3 - "${VERSION}" "${BRANCH}" "${APP_NAME}" >"${PAYLOAD_FILE}" <<'PY'
import json
import sys

version, branch, app_name = sys.argv[1], sys.argv[2], sys.argv[3]
print(json.dumps({
    "tag_name": version,
    "target_commitish": branch,
    "name": f"{app_name} {version}",
    "body": (
        f"## {app_name} {version}\n\n"
        "### Instalación\n"
        f"1. Descarga `{app_name}-{version}.zip` adjunto a esta release.\n"
        f"2. Descomprímelo y mueve `{app_name}.app` a tu carpeta `/Applications`.\n"
        "3. Ábrelo desde `/Applications` o actívalo como ítem de inicio en **Opciones**.\n"
    ),
    "draft": False,
    "prerelease": False,
    "generate_release_notes": True,
}))
PY

RELEASE_BODY="$(make_tmp)"
RELEASE_CODE="$(gh_request POST "${GITHUB_API}/repos/${OWNER}/${REPO}/releases" "${RELEASE_BODY}" "${PAYLOAD_FILE}")"

if [ "$RELEASE_CODE" != "201" ]; then
  echo -e "\033[0;31mError al crear el release en GitHub (HTTP ${RELEASE_CODE}):\033[0m" >&2
  cat "${RELEASE_BODY}" >&2 || true
  echo -e "\033[0;33mPor favor, borra el tag de git remoto si deseas reintentar: git push origin --delete $VERSION\033[0m" >&2
  exit 1
fi

HTML_URL="$(json_get "${RELEASE_BODY}" html_url)"
UPLOAD_URL_TMPL="$(json_get "${RELEASE_BODY}" upload_url)"

if [ -z "$HTML_URL" ] || [ -z "$UPLOAD_URL_TMPL" ]; then
  echo -e "\033[0;31mError: La respuesta de GitHub no incluyó html_url o upload_url:\033[0m" >&2
  cat "${RELEASE_BODY}" >&2 || true
  echo -e "\033[0;33mPor favor, borra el tag de git remoto si deseas reintentar: git push origin --delete $VERSION\033[0m" >&2
  exit 1
fi

UPLOAD_URL_BASE="${UPLOAD_URL_TMPL%\{*\}}"
echo -e "\033[0;32mRelease creado exitosamente en GitHub: ${HTML_URL}\033[0m"

# 14. Upload packaged .zip asset
echo
echo -e "\033[0;36m[5/5] Subiendo ${ZIP_NAME} como asset...\033[0m"
UPLOAD_BODY="$(make_tmp)"
UPLOAD_CODE="$(gh_request POST "${UPLOAD_URL_BASE}?name=${ZIP_NAME}" "${UPLOAD_BODY}" "${ZIP_PATH}" "application/zip")"
UPLOAD_STATE="$(json_get "${UPLOAD_BODY}" state)"

if [ "$UPLOAD_CODE" != "201" ] && [ "$UPLOAD_STATE" != "uploaded" ]; then
  echo -e "\033[0;31mError al subir el asset ${ZIP_NAME} (HTTP ${UPLOAD_CODE}):\033[0m" >&2
  cat "${UPLOAD_BODY}" >&2 || true
  exit 1
fi

ASSET_DOWNLOAD_URL="$(json_get "${UPLOAD_BODY}" browser_download_url)"
echo -e "\033[0;32m¡Subida exitosa: ${ZIP_NAME}!\033[0m"

echo
echo -e "\033[0;32m=============================================\033[0m"
echo -e "\033[0;32m¡Proceso de lanzamiento completado con éxito!\033[0m"
echo -e "\033[0;32m  • Release URL:  ${HTML_URL}\033[0m"
echo -e "\033[0;32m  • Descarga:     ${ASSET_DOWNLOAD_URL}\033[0m"
echo -e "\033[0;32m  • Archivo zip:  ${ZIP_PATH} (${ZIP_SIZE})\033[0m"
echo -e "\033[0;32m=============================================\033[0m"
