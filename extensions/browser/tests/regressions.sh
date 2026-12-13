#!/bin/sh
# Offline fixtures only. No app launches, personal browser discovery or installation.
set -eu
cd "$(dirname "$0")/../../.."
export CHROME_PATH=/usr/bin/false BROWSER=/usr/bin/false GOTOOLCHAIN=local
unset MANIFOLD_TEST_BROWSER
go test -race -count=1 -timeout 90s ./internal/browser/...
go test -race -count=1 ./internal/agent ./internal/agentd ./internal/llm/openai -run '^Test(BrowserManagedTurn|BrowserSessionConsent|BrowserFragmentedArguments)$'
go test -race -count=1 ./cmd/browser-eval ./cmd/manifold-browser-host
go test -count=1 ./internal/config ./internal/tools/web ./internal/tools/cli ./internal/tools/discovery \
  ./internal/mcpclient ./internal/agent ./internal/agentd ./internal/llm ./internal/llm/openai \
  -run '^Test(BrowserRoutesDefaultOff|ScreenshotBackgroundLaunch|ScreenshotRejectsLegacyWait|ScreenshotScrollOffsets|StitchViewportScreenshots|OsaScriptRequiresInput|SafariCapture|DiscoveryRunIsolationAndRecovery|EmptyToolSearchTripsGuard|ClippedSearchResumesWithLoadedTools|ResponsesStreamCLIArgv|ImageProviderCredentialScope|ProviderRequestTokenMetricsPayload|BrowserVisionBudget|VisionBudgetAndScreenshotReplay|VisionOverflowRecovery|VisionReopenAfterPreparedCheckpoint|VisionPartialStreamIsNotRetried|SpecialistRecoversExactError|ArchivedResultRestoredOnToolCheckpointReplay|ScreenshotFallbackAndEngineOverflow)$'
node --test extensions/browser/tests/*.test.js
out=$(mktemp -d)
trap 'rm -f "$out/host"; rmdir "$out"' EXIT
go build -o "$out/host" ./cmd/manifold-browser-host
if [ "$(uname -s)" = Darwin ]; then
  codesign --force --sign - --timestamp=none "$out/host"
  codesign --verify --strict "$out/host"
fi
node extensions/browser/tests/native.cjs "$out/host"
python3 extensions/browser/package_probe.py "$out/host"
if [ -n "${MANIFOLD_TEST_HEADLESS_SHELL:-}" ]; then
  go test -count=1 ./internal/tools/web -run '^TestBackgroundFrameWarmup$' -v
else
  echo 'SKIP frame-warmup (no explicit chrome-headless-shell)'
fi
