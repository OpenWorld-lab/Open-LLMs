#!/usr/bin/env bash
# Instala o Open-LLMs no Linux e no Mac (o programa do terminal e o app de janela):
#   curl -fsSL https://raw.githubusercontent.com/OpenWorld-lab/Open-LLMs/main/install.sh | bash
# Os dois se atualizam sozinhos depois: cada mudanca no codigo vira uma versao.
set -eu
case "$(uname -s)" in Linux) os=linux ;; Darwin) os=darwin ;; *) echo "Sistema nao suportado"; exit 1 ;; esac
case "$(uname -m)" in x86_64|amd64) arch=amd64 ;; arm64|aarch64) arch=arm64 ;; *) echo "Processador nao suportado"; exit 1 ;; esac
dir="${OPEN_LLMS_INSTALL_DIR:-${HOME}/.local/bin}"
base="https://github.com/OpenWorld-lab/Open-LLMs/releases/latest/download"
mkdir -p "$dir"

# baixa para um arquivo novo e troca: funciona mesmo com o programa aberto
get() {
  curl -fL --progress-bar "$base/$1" -o "$2.new"
  chmod +x "$2.new"
  mv -f "$2.new" "$2"
}

echo "Baixando o Open-LLMs ($os/$arch)..."
get "open-llms-$os-$arch" "$dir/open-llms"

app=""
if [ "$os" = darwin ] || [ "$arch" = amd64 ]; then
  echo "Baixando o app de janela..."
  get "open-llms-app-$os-$arch" "$dir/open-llms-app"
  app="$dir/open-llms-app"
  if [ "$os" = linux ]; then
    apps="${XDG_DATA_HOME:-$HOME/.local/share}/applications"
    mkdir -p "$apps"
    cat > "$apps/open-llms.desktop" <<DESK
[Desktop Entry]
Type=Application
Name=Open-LLMs
Comment=IAs rodando no seu computador
Exec=$app
Terminal=false
Categories=Development;Utility;
DESK
  fi
else
  echo "O app de janela ainda nao tem versao para Linux ARM; use o open-llms no terminal."
fi

case ":$PATH:" in *":$dir:"*) ;; *) echo "Adicione $dir ao PATH (ex.: echo 'export PATH=\"\$HOME/.local/bin:\$PATH\"' >> ~/.bashrc)" ;; esac
if [ -n "$app" ] && [ "$os" = linux ]; then
  echo "Pronto. Abra o Open-LLMs pelo menu de aplicativos, ou digite: open-llms app"
elif [ -n "$app" ]; then
  echo "Pronto. Digite: open-llms app (ou open-llms para a interface do terminal)"
else
  echo "Pronto. Digite: open-llms"
fi
