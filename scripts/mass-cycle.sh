#!/usr/bin/env bash
# mass-cycle.sh — one full MASS generation cycle:
#   plan -> search -> collect -> rank -> select -> render -> export -> train
# then prints the model-registration step that starts generation L(k+1).
#
# Usage:
#   scripts/mass-cycle.sh <study-dir> <study-id> <task-prompt> <model> [export-dir]
set -euo pipefail

STUDY_DIR=${1:?usage: mass-cycle.sh <study-dir> <study-id> <task-prompt> <model> [export-dir]}
STUDY_ID=${2:?usage: mass-cycle.sh <study-dir> <study-id> <task-prompt> <model> [export-dir]}
TASK=${3:?usage: mass-cycle.sh <study-dir> <study-id> <task-prompt> <model> [export-dir]}
MODEL=${4:?usage: mass-cycle.sh <study-dir> <study-id> <task-prompt> <model> [export-dir]}
EXPORT_DIR=${5:-mass-export/$STUDY_ID}

BIN=${MASS_BIN:-./bin/mass}
COMMON=(-study-dir "$STUDY_DIR" -study "$STUDY_ID" -task "$TASK" -model "$MODEL")

step() {
  echo ""
  echo "=== mass-cycle: $* ==="
  "$BIN" "$@" "${COMMON[@]}"
}

step plan
step search
step collect
step rank
step select
step render
"$BIN" export "${COMMON[@]}" -out "$EXPORT_DIR"
step report

echo ""
echo "=== mass-cycle: training handoff ==="
echo "Run: scripts/mass-train.sh $EXPORT_DIR $EXPORT_DIR/merged $MODEL"
echo "Then register the merged model as provider model L<N+1> and re-run:"
echo "  scripts/mass-cycle.sh $STUDY_DIR $STUDY_ID '<task>' <L<N+1>-model> mass-export/$STUDY_ID-g2"