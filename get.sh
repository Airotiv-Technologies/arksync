#!/usr/bin/env bash
# Downloads the latest (or a pinned, via ARKSYNC_VERSION) arksync release
# binary from GitHub and installs it — no Go, no git, no compiling needed.
#
#   curl -fsSL https://raw.githubusercontent.com/Airotiv-Technologies/arksync/main/get.sh | bash
#
# Pin a specific release (e.g. to test one before it's "real"):
#   curl -fsSL .../get.sh | ARKSYNC_VERSION=v0.0.0-test bash
set -euo pipefail

REPO="Airotiv-Technologies/arksync"
INSTALL_DIR="$HOME/.local/bin"
VERSION="${ARKSYNC_VERSION:-latest}"

step() { printf '==> %s\n' "$1"; }

case "$(uname -s)" in
Linux) os="linux" ;;
Darwin) os="darwin" ;;
*)
	echo "SO não suportado por este script: $(uname -s)"
	exit 1
	;;
esac

case "$(uname -m)" in
x86_64 | amd64) arch="amd64" ;;
aarch64 | arm64) arch="arm64" ;;
*)
	echo "Arquitetura não suportada: $(uname -m)"
	exit 1
	;;
esac

if [[ "$VERSION" == "latest" ]]; then
	api_url="https://api.github.com/repos/$REPO/releases/latest"
else
	api_url="https://api.github.com/repos/$REPO/releases/tags/$VERSION"
fi

step "A consultar a release ($VERSION) em $api_url..."
release_json="$(curl -fsSL "$api_url")"
tag="$(printf '%s' "$release_json" | grep -m1 '"tag_name"' | sed -E 's/.*"tag_name":\s*"([^"]+)".*/\1/')"
if [[ -z "$tag" ]]; then
	echo "Não encontrei essa release. Confirma ARKSYNC_VERSION e se já existe alguma release publicada."
	exit 1
fi

asset_name="arksync_${os}_${arch}.tar.gz"
asset_url="$(printf '%s' "$release_json" | grep "browser_download_url.*$asset_name" | sed -E 's/.*"browser_download_url":\s*"([^"]+)".*/\1/')"
if [[ -z "$asset_url" ]]; then
	echo "A release $tag não tem um asset chamado $asset_name."
	exit 1
fi

tmp_dir="$(mktemp -d)"
trap 'rm -rf "$tmp_dir"' EXIT

step "A descarregar $asset_name ($tag)..."
curl -fsSL -o "$tmp_dir/$asset_name" "$asset_url"

checksums_url="$(printf '%s' "$release_json" | grep "browser_download_url.*checksums.txt" | sed -E 's/.*"browser_download_url":\s*"([^"]+)".*/\1/')"
if [[ -n "$checksums_url" ]]; then
	step "A verificar checksum..."
	curl -fsSL -o "$tmp_dir/checksums.txt" "$checksums_url"
	expected="$(grep "$asset_name\$" "$tmp_dir/checksums.txt" | awk '{print $1}')"
	actual="$(sha256sum "$tmp_dir/$asset_name" | awk '{print $1}')"
	if [[ "$expected" != "$actual" ]]; then
		echo "Checksum não bate certo! esperado=$expected obtido=$actual"
		exit 1
	fi
	echo "Checksum OK."
else
	echo "Aviso: release sem checksums.txt, a saltar verificação."
fi

step "A instalar em $INSTALL_DIR..."
mkdir -p "$INSTALL_DIR"
tar -xzf "$tmp_dir/$asset_name" -C "$tmp_dir" arksync
mv "$tmp_dir/arksync" "$INSTALL_DIR/arksync"
chmod +x "$INSTALL_DIR/arksync"

if [[ ":$PATH:" != *":$INSTALL_DIR:"* ]]; then
	echo "Nota: $INSTALL_DIR não está no PATH desta sessão."
	echo "Acrescenta ao teu .bashrc/.zshrc: export PATH=\"$INSTALL_DIR:\$PATH\""
fi

step "Pronto: $("$INSTALL_DIR/arksync" version)"
