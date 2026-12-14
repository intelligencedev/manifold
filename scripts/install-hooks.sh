#!/usr/bin/env bash
# Installs scripts/pre-commit for this clone and all of its worktrees.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."
hook="$(git rev-parse --git-path hooks)/pre-commit"
# Earlier versions of the hook carry this line and may be replaced.
if [[ -e "$hook" ]] && ! cmp -s scripts/pre-commit "$hook" && ! grep -q '^# Pre-commit hook for Manifold$' "$hook"; then
  echo "error: another pre-commit hook is installed at $hook" >&2
  echo "Move it away, then run this script again." >&2
  exit 1
fi
mkdir -p "$(dirname "$hook")"
install -m 755 scripts/pre-commit "$hook"
echo "Installed $hook"
