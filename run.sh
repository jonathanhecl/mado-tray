#!/usr/bin/env bash
# run.sh — prueba local de Mado-Tray.
#
#   ./run.sh           mata la instancia anterior y corre el build existente
#                      en primer plano (los logs del hot-reload se ven acá).
#   ./run.sh --build   rebuild con build.sh (estampa versión) y después corre.
#   ./run.sh --open    abre con `open` (sin logs en la terminal).
#
# Ctrl+C para detener.
set -euo pipefail

APP_NAME="Mado-Tray"
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
APP_PATH="${ROOT_DIR}/build/bin/${APP_NAME}.app"
BIN_PATH="${APP_PATH}/Contents/MacOS/${APP_NAME}"

BUILD_FIRST=false
DETACHED=false

for arg in "$@"; do
  case "${arg}" in
    --build) BUILD_FIRST=true ;;
    --open) DETACHED=true ;;
    -h|--help)
      sed -n '2,9p' "$0" | sed 's/^# \?//'
      exit 0
      ;;
    *)
      printf "Flag desconocido: %s (usá --help)\n" "${arg}" >&2
      exit 1
      ;;
  esac
done

if [[ "${BUILD_FIRST}" == "true" ]]; then
  printf "\n==> Rebuilding con build.sh\n"
  bash "${ROOT_DIR}/build.sh" < /dev/null
fi

if [[ ! -x "${BIN_PATH}" ]]; then
  printf "No hay build en %s; compilando...\n" "${APP_PATH}" >&2
  bash "${ROOT_DIR}/build.sh" < /dev/null
fi

if pgrep -f "${BIN_PATH}" >/dev/null 2>&1; then
  printf "==> Deteniendo instancia anterior de %s\n" "${APP_NAME}"
  pkill -f "${BIN_PATH}" || true
  sleep 1
fi

if [[ "${DETACHED}" == "true" ]]; then
  printf "==> Abriendo %s\n" "${APP_PATH}"
  open "${APP_PATH}"
  exit 0
fi

printf "==> Corriendo %s (Ctrl+C para detener)\n" "${BIN_PATH}"
exec "${BIN_PATH}"
