#!/usr/bin/env bash
# Primeira barreira local contra segredo commitado.
#
# Escopo deliberadamente estreito: prefixos conhecidos de provedores. A garantia real é
# o job `segredo` da CI (gitleaks); este script roda em < 1s e pega o erro comum.
set -euo pipefail

padroes='ghp_[0-9A-Za-z]{36}|gho_[0-9A-Za-z]{36}|github_pat_[0-9A-Za-z_]{20,}|ps_[0-9A-Za-z]{20,}|sk-[0-9A-Za-z]{20,}|AKIA[0-9A-Z]{16}|xox[baprs]-[0-9A-Za-z-]{10,}|-----BEGIN [A-Z ]*PRIVATE KEY-----'
permitidos='^(.*)\.env\.example:(.*)$'

achados=$(git diff --cached -U0 | grep -E "^\+" | grep -vE "^(\+\+\+ )" | grep -nE "$padroes" || true)

if [ -n "$achados" ]; then
  echo "Segredo detectado no que está staged:" >&2
  echo "$achados" >&2
  echo "" >&2
  echo "Remova do arquivo, use variável de ambiente e rotacione a credencial se já foi usada." >&2
  exit 1
fi

exit 0
