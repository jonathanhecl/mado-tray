#!/usr/bin/env bash
set -euo pipefail

# Asegurar que las rutas de Go y binarios locales estén disponibles
export PATH="$PATH:$HOME/go/bin:/usr/local/go/bin:/opt/homebrew/bin"

APP_NAME="Mado-Tray"
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
APP_PATH="${ROOT_DIR}/build/bin/${APP_NAME}.app"

log() {
  printf "\n\033[1;34m==>\033[0m \033[1m%s\033[0m\n" "$1"
}

error() {
  printf "\n\033[1;31mError:\033[0m %s\n" "$1" >&2
}

require_command() {
  if ! command -v "$1" >/dev/null 2>&1; then
    error "No se encontró el comando: $1"
    if [ "$1" = "wails" ]; then
      printf "Puedes instalarlo ejecutando:\n  go install github.com/wailsapp/wails/v2/cmd/wails@latest\n\n"
    fi
    exit 1
  fi
}

cd "${ROOT_DIR}"

require_command go
require_command npm
require_command wails

log "Instalando dependencias de frontend"
if [ ! -d "node_modules" ]; then
  npm install
else
  npm install --prefer-offline --no-audit
fi

log "Compilando frontend (Vite + TypeScript)"
npm run build

log "Compilando aplicación con Wails (${APP_NAME}.app)"
BUILD_VERSION="$(git describe --tags --always --dirty 2>/dev/null || echo dev)"
BUILD_COMMIT="$(git rev-parse --short HEAD 2>/dev/null || echo none)"
BUILD_DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
wails build -ldflags "-X main.Version=${BUILD_VERSION} -X main.Commit=${BUILD_COMMIT} -X main.BuildDate=${BUILD_DATE}" "$@"

if [[ ! -d "${APP_PATH}" ]]; then
  error "La compilación finalizó pero no se encontró la app en: ${APP_PATH}"
  exit 1
fi

# Wails reutiliza el bundle y solo reemplaza el binario interno, así que la
# fecha de la carpeta .app queda vieja y confunde en Finder. La actualizamos.
touch "${APP_PATH}"

# Dejamos el script de permisos junto a la app para llevarlo al Mac de pruebas.
cp "${ROOT_DIR}/scripts/fix-permissions.sh" "${ROOT_DIR}/build/bin/"
chmod +x "${ROOT_DIR}/build/bin/fix-permissions.sh"

log "Compilación exitosa 🎉"
printf "\nApp generada en: \033[1;32m%s\033[0m\n" "${APP_PATH}"

if [ -t 0 ]; then
  printf "\n"
  read -r -p "¿Deseas ejecutar Mado-Tray ahora mismo? [y/*]: " response
  case "${response}" in
    [yY]|[yY][eE][sS]|[sS]|[sS][iI])
      log "Iniciando Mado-Tray..."
      open "${APP_PATH}"
      ;;
    *)
      printf "Terminado.\n\n"
      ;;
  esac
else
  printf "\nPara ejecutarla directamente:\n"
  printf "  open \"%s\"\n\n" "${APP_PATH}"
fi
