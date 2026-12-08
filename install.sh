#!/usr/bin/env bash
# Instala o Open-LLMs no Linux e no Mac:
#   curl -fsSL https://raw.githubusercontent.com/OpenWorld-lab/Open-LLMs/main/install.sh | bash
set -eu
case "$(uname -s)" in Linux) os=linux ;; Darwin) os=darwin ;; *) echo "Sistema nao suportado"; exit 1 ;; esac
case "$(uname -m)" in x86_64|amd64) arch=amd64 ;; arm64|aarch64) arch=arm64 ;; *) echo "Processador nao suportado"; exit 1 ;; esac
dir="${HOME}/.local/bin"
mkdir -p "$dir"
echo "Baixando o Open-LLMs ($os/$arch)..."
curl -fL --progress-bar "https://github.com/OpenWorld-lab/Open-LLMs/releases/latest/download/open-llms-$os-$arch" -o "$dir/open-llms"
chmod +x "$dir/open-llms"
case ":$PATH:" in *":$dir:"*) ;; *) echo "Adicione $dir ao PATH (ex.: echo 'export PATH=\"\$HOME/.local/bin:\$PATH\"' >> ~/.bashrc)" ;; esac
echo "Pronto. Digite: open-llms"
