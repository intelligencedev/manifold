#!/bin/zsh
set -eu
cd "${0:A:h}"
app="$PWD/Manifold Refactor.app"
codesign --verify --strict --deep "$app"
open -n --env MANIFOLD_FEATURE_COMPUTER_USE=1 "$app"
