#!/usr/bin/env bash
set -euo pipefail
exec make -C "$(dirname "${BASH_SOURCE[0]}")/.." lint
