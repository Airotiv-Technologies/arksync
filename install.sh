#!/usr/bin/env bash
# Installs arksync as a plain `arksync` command on the local PATH.
set -euo pipefail

INSTALL_DIR="$HOME/.local/bin"
BIN_NAME="arksync"
REPO_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

step() { printf '==> %s\n' "$1"; }

step "A verificar se o Go está instalado..."
if ! command -v go >/dev/null 2>&1; then
	echo "Go não foi encontrado no PATH."
	read -r -p "Instalar 'golang-go' via apt agora? [y/N] " reply
	if [[ "$reply" =~ ^[Yy]$ ]]; then
		step "A instalar golang-go (pode pedir a password de sudo)..."
		sudo apt install -y golang-go
	else
		echo "Sem Go não é possível compilar. Instala-o manualmente e corre este script outra vez:"
		echo "  sudo apt install golang-go"
		exit 1
	fi
fi
echo "Go encontrado: $(go version)"

step "A compilar o binário a partir de $REPO_DIR..."
cd "$REPO_DIR"
go build -o "$BIN_NAME" ./cmd/arksync
echo "Compilado: $REPO_DIR/$BIN_NAME"

step "A instalar em $INSTALL_DIR..."
mkdir -p "$INSTALL_DIR"
mv "$BIN_NAME" "$INSTALL_DIR/$BIN_NAME"
chmod +x "$INSTALL_DIR/$BIN_NAME"
echo "Instalado: $INSTALL_DIR/$BIN_NAME"

step "A verificar se $INSTALL_DIR está no PATH..."
shell_rc=""
if [[ ":$PATH:" == *":$INSTALL_DIR:"* ]]; then
	echo "Já está no PATH."
else
	shell_rc="$HOME/.bashrc"
	[[ -n "${ZSH_VERSION:-}" ]] && shell_rc="$HOME/.zshrc"
	if ! grep -qF "$INSTALL_DIR" "$shell_rc" 2>/dev/null; then
		echo "export PATH=\"$INSTALL_DIR:\$PATH\"" >>"$shell_rc"
		echo "Adicionado ao $shell_rc. Corre 'source $shell_rc' ou abre um terminal novo."
	else
		echo "$shell_rc já referencia $INSTALL_DIR, mas a sessão atual ainda não tem isso carregado."
	fi
fi

step "A instalar o atalho gráfico (arksync gui) no menu de aplicações..."
DESKTOP_DIR="$HOME/.local/share/applications"
ICON_DIR="$HOME/.local/share/icons/hicolor/scalable/apps"
DESKTOP_TEMPLATE="$REPO_DIR/assets/linux/arksync-gui.desktop.in"
ICON_SRC="$REPO_DIR/assets/linux/arksync.svg"
if [[ -f "$DESKTOP_TEMPLATE" && -f "$ICON_SRC" ]]; then
	mkdir -p "$DESKTOP_DIR" "$ICON_DIR"
	sed "s|__ARKSYNC_BIN__|$INSTALL_DIR/$BIN_NAME|" "$DESKTOP_TEMPLATE" >"$DESKTOP_DIR/arksync.desktop"
	chmod +x "$DESKTOP_DIR/arksync.desktop"
	cp "$ICON_SRC" "$ICON_DIR/arksync.svg"
	# Refreshing the menu/icon caches is a nice-to-have, not required for the
	# .desktop file to work on the next login — never fail the install over it.
	command -v update-desktop-database >/dev/null 2>&1 && update-desktop-database "$DESKTOP_DIR" >/dev/null 2>&1 || true
	command -v gtk-update-icon-cache >/dev/null 2>&1 && gtk-update-icon-cache "$HOME/.local/share/icons/hicolor" >/dev/null 2>&1 || true
	echo "Atalho instalado: $DESKTOP_DIR/arksync.desktop (deve aparecer no menu de aplicações, com o nome \"arksync\")."
else
	echo "Aviso: ficheiros do atalho gráfico não encontrados em $REPO_DIR/assets/linux/; a saltar este passo."
fi

step "Vigilante de inserção automática (opcional)..."
echo "O vigilante deteta quando insere o cartão EASYROMS e sugere sincronizar."
read -r -p "Ativar o vigilante agora, a correr em segundo plano (systemd --user)? [y/N] " reply
if [[ "$reply" =~ ^[Yy]$ ]]; then
	read -r -p "Ao detetar o cartão: abrir a (g)ui ou correr (s)ync direto? [g/s] " onInsertReply
	onInsert="gui"
	[[ "$onInsertReply" =~ ^[Ss]$ ]] && onInsert="sync"
	if "$INSTALL_DIR/$BIN_NAME" watch install --on-insert="$onInsert"; then
		echo "Vigilante instalado e ativado."
	else
		echo "Aviso: não foi possível instalar o vigilante agora; podes tentar depois com 'arksync watch install'."
	fi
else
	echo "A saltar. Podes ativar mais tarde com 'arksync watch install'."
fi

step "Pronto."
if [[ -n "$shell_rc" ]]; then
	echo "Experimenta num terminal novo (ou depois de 'source $shell_rc'):"
else
	echo "Experimenta num terminal novo:"
fi
echo "  arksync version"
echo "  arksync config init"
echo "  arksync sync --dry-run"
echo "  arksync gui          (abre a interface gráfica)"
echo "Ou procura por \"arksync\" no menu de aplicações do teu ambiente de trabalho."
