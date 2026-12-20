# Desktop Control Pilot for Manifold Refactor

In the signed, enabled Refactor app (`MANIFOLD_FEATURE_COMPUTER_USE=1`), ask in a regular tool-enabled chat — for example “Use Calculator to work out six plus two and leave the answer on screen.” The agent can call `desktop_control` with an app and natural-language task. No slash command is required. The Desktop panel also accepts manual tasks and shows live status.

### Direct multi-turn vision execution

The active multimodal chat model (specialist or primary chat model) drives the embedded `CuaDriver.app` (`0.76.8`) directly over a private stdio MCP connection using `mcp --direct --embedded`. No Decisions selector route is required.

- Each turn uses the same fixed 17-action strict JSON schema (`desktop_action`) over a multi-turn conversation with a sliding window of the latest 3 screenshots.
- Snapshots capture the full resized window PNG (`max_dimension: 1440`) alongside compact accessibility markdown and element metadata (`max_elements: 500`, `timeout_ms: 3000`). Truncated accessibility trees are passed through as metadata so the model can narrow with `inspect(query)` or use window-local `(x, y)` coordinates and `zoom`.
- Actions default to `delivery_mode: "background"`. Transient self-activation during app launch or URL opening does not abort the run; physical user input while the target app is frontmost pauses immediately.
- Hard denylisting (`DeniedBundles`) blocks sensitive apps (Manifold itself, `cua-driver`, Keychain, password managers, System Settings, SecurityAgent, terminals). Visible `AXSecureTextField` / password control rects are redacted in PNGs and omitted from accessibility text.
- Only actually dispatched irreversible actions are tracked as `DispatchedEffects` and recorded in `desktop-operations.db`; driver refusals do not lock the app for subsequent tasks.

The optional local profile file `desktop-chat-mode` beside `desktop-operations.db` containing `direct` with a trailing newline enables immediate actions in authenticated native chat on launch. Sending, deletion, and replacement can execute without prompting when `direct` mode is active. Remove the file and relaunch for interactive approval review on irreversible actions.

### Inference retries

Transient inference failures allow two additional attempts with 400 ms and 800 ms backoff (honoring `Retry-After` up to 30 seconds). Only the model request and output decoding are retried; desktop actions are never replayed automatically. Cancellation, the operation deadline, and the desktop lease still apply.

## Run

1. Quit any running Manifold Refactor instance that owns the emergency stop hotkey.
2. Open `dist/desktop-pilot/Launch.command`. It verifies the signature and enables `MANIFOLD_FEATURE_COMPUTER_USE=1` for this launch.
3. In macOS Privacy & Security, enable Accessibility and Screen Recording for the signed `Manifold Refactor.app` in that directory. Because `CuaDriver.app` runs embedded inside `Contents/Helpers/CuaDriver.app`, it inherits Manifold's own macOS TCC grants — no separate standalone `CuaDriver.app` install is needed. Relaunch if macOS requests it.
4. Use the Desktop panel or ask in a tool-enabled chat. To stop immediately, use the Stop button, the Manifold tray, or Control–Option–Command–Escape (`⌃⌥⌘ Esc`).

## Storage and recovery

The profile lock protects `desktop-operations.db`, a separate SQLite journal storing `cu_operations` and `cu_effects`. On restart, any in-flight `dispatching` row is reconciled as `outcome_unknown` and never replayed. Launch without `MANIFOLD_FEATURE_COMPUTER_USE=1` to disable the UI and reconcile the journal.

## Build and test

Stage the unmodified signed `CuaDriver.app` (`0.76.8`) at `.cua-driver/CuaDriver.app` (gitignored).

- Standard build: `make build manifold` (outputs `dist/Manifold.app` with embedded `Contents/Helpers/CuaDriver.app`).
- Signed side-by-side pilot build: set `MANIFOLD_PILOT_SIGN_ID` to the signing certificate identity/fingerprint and run `make build-desktop-app-sidebyside` on Apple Silicon (outputs `dist/desktop-pilot/Manifold Refactor.app` and `Launch.command`).

Run unit and race tests:

```bash
go test -race ./internal/computeruse -skip TestVerifyInstalledCuaDriverReadOnly
go test -race ./internal/computeruse/controller
go test -race ./internal/desktop ./internal/agentd -run 'TestDesktopNative|TestDesktopDuplicate|TestDesktopRoutes|TestConfiguredDesktop'
```
