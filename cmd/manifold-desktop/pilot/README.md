# Desktop Lab for Manifold Refactor

In the signed, enabled Refactor app, ask in a regular tool-enabled chat, for example “Use Calculator to work out six plus two and leave the answer on screen.” The agent can call `desktop_control` with an app and natural-language task. No slash command is required. The Desktop panel still accepts manual tasks and shows status. The isolated fixture lab keeps its step-by-step approvals.

### Hybrid desktop execution

The chat run's current vision model inspects the foreground window and returns a short strategy and literal inputs. It can answer an inspection immediately. The saved Decisions route chooses a complete routine action from fresh accessibility controls, field state, available inputs and the history of observed effects. Each choice is bound to one observation. Text entry uses values stored in the running operation. The selector sees input purposes and control labels, without screenshots. No general-purpose model call or screenshot capture is needed for an ordinary delegated step.

Vision handles low confidence, unfamiliar controls, stalled navigation and new windows. Only initial planning can delegate. After Decisions escalates or requests verification, vision owns the current view until a fresh observation changes the window state. It can act directly, wait once for a pending change, or report evidence or a blocker. A wait or ineffective action on the same view cannot hand control back. For a possible submission it inspects the target before execution. A terminal attempt switches the operation to read-only verification with before and after evidence. The driver receipt alone does not establish success. A missing or unchanged view can leave the result uncertain. The operation cannot submit again. The active lease, cancellation checks and journal apply to both models.

Images use the scoped foreground window with protected surfaces excluded. Matching task text and prior inputs can be visible in fields and non-editable results. Other content is masked, so arbitrary visual questions can have incomplete answers. Both endpoints can be remote. The desktop panel and the tool result report vision and Decisions counts separately.

Try “Open TextEdit and write a short greeting in a new document.” The optional local profile file desktop-chat-mode beside desktop-operations.db containing direct with a trailing newline enables immediate actions in authenticated native chat on launch. Sending, deletion and replacement can execute without prompting. A dispatched result confirms driver acceptance only. Remove the file and relaunch for interactive review. Manual panel and fixture approvals are independent. The host does not validate addresses against task prose. Protected windows and unavailable accessibility controls can prevent completion. Only local interactive chat turns can use the tool.

### Inference retries

For each live desktop plan, vision probe or target selection, transient inference failures allow two additional attempts. The usual delays are 400 ms and 800 ms. A longer Retry-After is honored up to 30 seconds. Longer waits end the request. A truncated planner completion can use up to 4096 output tokens on retry. Cancellation, the operation deadline and the desktop lease still apply.

Only the model request and output decoding are retried. No desktop action, previous step or chat task runs again. Dispatch requires a fresh matching window. The panel shows the retry reason. If attempts fail, chat receives the stage, attempt count and error detail. Raw provider bodies, URLs, credentials and model output stay out of diagnostics.

### Local commands

Leave model planning unchecked and choose **Run on Mac** for deterministic commands without inference.

- `/desktop Calculator: 2+3` uses basic mode and positive integer operands. Division must give an integer.
- `/desktop TextEdit: type "Meeting notes"` uses a new document.
- `/desktop Mail: draft "Subject" "Message body"` opens an unsent, unaddressed composer in Mail using a URL with subject and body only. Mail may autosave the draft.
- `/desktop Calendar: inspect` lists supported controls. For another running app, use its unique display name or bundle identifier. Try `click "Today"`, `type "sample" in "Search"`, or `read "Search"` after the colon. Separate steps with newlines. Read is terminal.

Review any uncertain result before starting another operation.

## Run

1. Quit any running Manifold Refactor instance and any earlier Candidate pilot that owns the emergency shortcut.
2. Open `dist/desktop-pilot/Launch.command`. It verifies the signature and enables `MANIFOLD_FEATURE_COMPUTER_USE=1` for this launch. This build uses the normal Refactor profile.
3. In macOS Privacy & Security, enable Accessibility for the signed `Manifold Refactor.app` in that directory. Screen Recording is also required for vision-first and hybrid. Relaunch if macOS requests it.
4. In a regular chat, choose **Desktop**, **scratch**, then **Accessibility only**. Check the displayed model and destination. A remote selector needs permission to receive the synthetic options for this run. Click **Run in fixture** and leave the mouse and keyboard still until review.
5. Review the exact effect before approving. Approvals expire in 60 seconds. To stop, use the dialog, the Manifold tray or Control–Option–Command–Escape. Switching away from the chat unmounts the control and requests cancellation.

The selector uses the saved Decisions settings, including System One, OpenRouter Decisions and the OpenAI Decisions format. A session with no active specialist uses the primary chat model. The app checks the routes before resuming an approval. Credentials remain in the backend.

## Storage and recovery

The profile lock protects `desktop-operations.db`, a separate SQLite journal. No migration of the conversation store is needed. The controller closes the private helper and releases the lease before awaiting an answer. On resume it checks consent and the fresh target, then consumes the approval in the same transaction that records dispatch. Historical outcomes never block new operations. The active desktop lease still serializes live input. A restart never repeats a pending effect. Launch without the feature flag to disable the UI and reconcile the journal.

## Build and test

Use the normal frontend and Chrome archive prerequisites from CONTRIBUTING.md. Set `MANIFOLD_PILOT_SIGN_ID` to the signing certificate fingerprint and run `make build-desktop-app-sidebyside` on Apple Silicon. The signed fixture is embedded and pinned by hash, identifier and Team ID. Regular builds keep their previous packaging.

Run `go test -race ./internal/computeruse/... ./internal/procsup ./internal/desktop ./cmd/manifold-desktop`. Add `MANIFOLD_TEST_CUA_HANDSHAKE=1` for an installed-driver metadata check. Driver 0.76.8 must match the pinned release. Live input tests require a separate disposable session.

`python3 cmd/manifold-desktop/pilot/evaluate.py` emits the 450-trial schedule. Add `--shared` and the agreed case names for Python comparisons. The script analyzes recorded results with `--results path.jsonl`. It does not initiate GUI actions. Synthetic task success does not establish general application support.
