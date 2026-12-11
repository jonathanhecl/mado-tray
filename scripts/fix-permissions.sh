#!/usr/bin/env bash
# fix-permissions.sh — deja Mado-Tray.app listo para usar en un Mac de pruebas.
#
# Uso: copiá este script JUNTO a Mado-Tray.app (misma carpeta) y hacé
# doble click (se abre en Terminal). Hace todo solo:
#   1. Quita la cuarentena de Gatekeeper (el "freno" de apps descargadas).
#   2. Asegura el permiso de ejecución del binario.
#   3. Mueve la app a /Applications (pide tu contraseña).
#   4. La abre para que confirmes que arranca.
#
# Si preferís terminal:  bash fix-permissions.sh
set -uo pipefail

APP_NAME="Mado-Tray"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
APP_PATH="${SCRIPT_DIR}/${APP_NAME}.app"
BIN_PATH="${APP_PATH}/Contents/MacOS/${APP_NAME}"
DEST_PATH="/Applications/${APP_NAME}.app"

ok()   { printf "  ✅ %s\n" "$1"; }
info() { printf "  ℹ️  %s\n" "$1"; }
fail() { printf "  ❌ %s\n" "$1" >&2; exit 1; }

printf "\n🔧 Reparando permisos de %s\n\n" "${APP_NAME}"

[[ -d "${APP_PATH}" ]] || fail "No encuentro ${APP_NAME}.app junto a este script (${SCRIPT_DIR})."
[[ -f "${BIN_PATH}" ]] || fail "Copia incompleta: falta Contents/MacOS/${APP_NAME}. Volvé a copiar la app (mejor con el .zip)."

printf "1) Quitando cuarentena de Gatekeeper...\n"
xattr -cr "${APP_PATH}" 2>/dev/null || true
if xattr -p com.apple.quarantine "${APP_PATH}" >/dev/null 2>&1; then
  fail "No se pudo quitar la cuarentena."
fi
ok "cuarentena eliminada"

printf "2) Asegurando permiso de ejecución...\n"
chmod +x "${BIN_PATH}"
[[ -x "${BIN_PATH}" ]] || fail "No se pudo dar permiso de ejecución."
ok "binario ejecutable"

printf "3) Moviendo a /Applications (te va a pedir tu contraseña)...\n"
if [[ -d "${DEST_PATH}" ]]; then
  info "ya existe en /Applications, se reemplaza"
  sudo rm -rf "${DEST_PATH}" || fail "No se pudo reemplazar la versión anterior."
fi
sudo ditto --rsrc "${APP_PATH}" "${DEST_PATH}" || fail "No se pudo copiar a /Applications."
sudo xattr -cr "${DEST_PATH}" 2>/dev/null || true
ok "instalada en ${DEST_PATH}"

printf "4) Abriendo la app...\n"
open "${DEST_PATH}"
ok "listo 🎉"
printf "\nSi macOS pregunta, elegí “Abrir”. En Mado-Tray > Opciones podés activarla al inicio.\n\n"
