# Desktop Control Pilot for Manifold Refactor

In the signed, enabled Refactor app (`MANIFOLD_FEATURE_COMPUTER_USE=1`), turn on **Control other apps** on the agent's page (it is off for every agent at first), then ask in a regular chat with that agent — for example “Use Calculator to work out six plus two and leave the answer on screen.” The agent can call `desktop_control` with an app and natural-language task. No slash command is required. Teams, schedules and agents without the switch never get the tool. The Desktop panel also accepts manual tasks and shows live status.

### Direct multi-turn vision execution

The active multimodal chat model (agent or primary chat model) drives the embedded `CuaDriver.app` (`0.76.8`) directly over a private stdio MCP connection using `mcp --direct --embedded`. No Decisions selector route is required.

- Each turn uses the same fixed 18-action strict JSON schema (`desktop_action`) over a multi-turn conversation with a sliding window of the latest 2 screenshots.
- Snapshots capture the full resized window PNG (`max_dimension: 1280`) alongside compact accessibility markdown and element metadata (`max_elements: 500`, or 2500 for Safari, and `timeout_ms: 3000`). Truncated accessibility trees are passed through as metadata so the model can narrow with `inspect(query)` or use window-local `(x, y)` coordinates and `zoom`.
- When the answer for a turn that used another app is complete, Manifold comes to the front and shows that chat. It waits for a pause in typing, and moves nothing when it is in front already.
- Actions default to `delivery_mode: "background"`. Transient self-activation during app launch or URL opening does not abort the run; physical user input while the target app is frontmost pauses immediately. Input counts from the moment the app is bound, so starting a task or bringing the app forward does not pause it. The journal keeps only the kinds of input, for example `binding:click takeover:key`.
- Hard denylisting (`DeniedBundles`) blocks sensitive apps (Manifold itself, `cua-driver`, Keychain, password managers, System Settings, SecurityAgent, terminals). Visible `AXSecureTextField` / password control rects are redacted in PNGs and omitted from accessibility text.
- A result counts as verified only if the model confirms the goal from a screenshot of the last observation. Without one the task ends as `unverified`. A dry run ends as `previewed`.
- An action needs approval when the model marks it irreversible or when Manifold recognizes it: a control or menu item named like Send, Delete, Submit or Buy, or a shortcut that sends or deletes. This check knows English names and cannot name unlabeled controls or points in a zoomed picture. Those depend on the model.
- Only actually dispatched irreversible actions are tracked as `DispatchedEffects` and recorded in `desktop-operations.db`; driver refusals do not lock the app for subsequent tasks.

The optional local profile file `desktop-chat-mode` beside `desktop-operations.db` containing `direct` with a trailing newline enables immediate actions in authenticated native chat on launch. Sending, deletion, and replacement can execute without prompting when `direct` mode is active. Remove the file and relaunch for interactive approval review on irreversible actions.

### Inference retries

Transient inference failures allow two additional attempts with 400 ms and 800 ms backoff (honoring `Retry-After` up to 30 seconds). Only the model request and output decoding are retried; desktop actions are never replayed automatically. Cancellation, the operation deadline, and the desktop lease still apply.

## Run

1. Quit any running Manifold Refactor instance that owns the emergency stop hotkey.
2. Open `dist/desktop-pilot/Launch.command`. It verifies the signature and enables `MANIFOLD_FEATURE_COMPUTER_USE=1` for this launch.
3. Turn on **Let agents control the screen** in Settings, Reach. The rows below it lead through macOS one step at a time: control of other apps, then screen recording, a restart, and a test picture. On macOS 27.3 the first page is called **System & App Protection Override**: press **+**, choose `Manifold Refactor`, then choose the apps. Manifold checks the target app before each task. The test picture is the moment macOS may ask about direct screen access. It counts only after that question is answered. Until then, tasks run without pictures and the chat says so. Because `CuaDriver.app` runs embedded inside `Contents/Helpers/CuaDriver.app`, it inherits Manifold's own macOS TCC grants — no separate standalone `CuaDriver.app` install is needed. Relaunch if macOS requests it.
4. Use the Desktop panel or ask in a tool-enabled chat. To stop immediately, use the Stop button, the Manifold tray, or Control–Option–Command–Escape (`⌃⌥⌘ Esc`).

## Storage and recovery

The profile lock protects `desktop-operations.db`, a separate SQLite journal storing `cu_operations` and `cu_effects`. Every action is written as `dispatching` before it is sent, and is not sent if that fails. On restart, any row still `dispatching` is reconciled as `outcome_unknown`, any still `awaiting_approval` as `cancelled_before_dispatch`, and neither is replayed. If the driver does not stop in time, desktop control locks until its process has exited, then unlocks by itself. Launch without `MANIFOLD_FEATURE_COMPUTER_USE=1` to disable the UI and reconcile the journal.

## Build and test

Stage the unmodified signed `CuaDriver.app` (`0.76.8`) at `.cua-driver/CuaDriver.app` (gitignored). The build checks its SHA-256, signature and team against `internal/computeruse/config.go` and fails if the only driver it finds is a different one. Without any driver it warns, and `make release-desktop-macos` fails.

- Standard build: `make build manifold` (outputs `dist/Manifold.app` with embedded `Contents/Helpers/CuaDriver.app`).
- Signed side-by-side pilot build: set `MANIFOLD_PILOT_SIGN_ID` to the signing certificate identity/fingerprint and run `make build-desktop-app-sidebyside` on Apple Silicon (outputs `dist/desktop-pilot/Manifold Refactor.app` and `Launch.command`).

Run unit and race tests:

```bash
go test -race ./internal/computeruse -skip TestVerifyInstalledCuaDriverReadOnly
go test -race ./internal/computeruse/controller
go test -race ./internal/desktop ./internal/agentd -run 'TestDesktopNative|TestDesktopDuplicate|TestDesktopRoutes|TestConfiguredDesktop'
```
