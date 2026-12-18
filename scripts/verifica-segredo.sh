#!/usr/bin/env bash
# Primeira barreira local contra segredo commitado.
#
# 1. gitleaks, quando disponível: regras amplas (provedores, chaves, tokens genéricos).
# 2. fallback: prefixos conhecidos, para máquina sem gitleaks.
#
# A garantia real é o job `segredo` da CI. Este script roda em < 1s.
set -euo pipefail

if command -v gitleaks >/dev/null 2>&1; then
  if ! gitleaks protect --staged --redact --no-banner; then
    echo "" >&2
    echo "Segredo detectado no que está staged. Remova do arquivo, use variável de ambiente" >&2
    echo "e rotacione a credencial se ela já foi usada em algum lugar." >&2
    exit 1
  fi
  exit 0
fi

echo "gitleaks não encontrado; usando verificação por prefixo (a CI cobre o resto)." >&2

padroes='ghp_[0-9A-Za-z]{36}|gho_[0-9A-Za-z]{36}|github_pat_[0-9A-Za-z_]{20,}|ps_[0-9A-Za-z]{20,}|sk-[0-9A-Za-z]{20,}|AKIA[0-9A-Z]{16}|xox[baprs]-[0-9A-Za-z-]{10,}|-----BEGIN [A-Z ]*PRIVATE KEY-----'

achados=$(git diff --cached -U0 | grep -E "^\+" | grep -vE "^(\+\+\+ )" | grep -nE "$padroes" || true)

if [ -n "$achados" ]; then
  echo "Segredo detectado no que está staged:" >&2
  echo "$achados" >&2
  exit 1
fi

exit 0
