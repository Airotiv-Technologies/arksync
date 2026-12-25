#!/usr/bin/env bash
# One-liner entry point, meant to be fetched before cloning anything:
#
#   curl -fsSL https://raw.githubusercontent.com/Airotiv-Technologies/arksync/main/bootstrap.sh | bash
#
# Clones arksync (or updates an existing clone) and hands off to its own
# install.sh, which builds the binary and puts it on PATH.
set -euo pipefail

REPO_URL="https://github.com/Airotiv-Technologies/arksync.git"
CLONE_DIR="${ARKSYNC_SRC:-$HOME/.local/share/arksync-src}"

step() { printf '==> %s\n' "$1"; }

step "A verificar dependências (git, go)..."
for dep in git go; do
	if ! command -v "$dep" >/dev/null 2>&1; then
		echo "'$dep' não foi encontrado no PATH."
		pkg="$dep"
		[[ "$dep" == "go" ]] && pkg="golang-go"
		read -r -p "Instalar '$pkg' via apt agora? [y/N] " reply
		if [[ "$reply" =~ ^[Yy]$ ]]; then
			sudo apt install -y "$pkg"
		else
			echo "Instala '$pkg' manualmente e corre este comando outra vez."
			exit 1
		fi
	fi
done

step "A obter o código-fonte em $CLONE_DIR..."
if [ -d "$CLONE_DIR/.git" ]; then
	echo "Clone já existe, a atualizar..."
	git -C "$CLONE_DIR" pull --ff-only
else
	git clone "$REPO_URL" "$CLONE_DIR"
fi

step "A entregar o resto da instalação a install.sh..."
exec "$CLONE_DIR/install.sh"
