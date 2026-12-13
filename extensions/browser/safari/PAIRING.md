# Safari profile pairing lab

The development companion binds one normal Safari profile at a time. Pairing alone grants no agent privileges. Build 4 adds separately authorized aggregate counts. A profile binding and a successful native wake are separate results.

## Build on the signing Mac

From extensions/browser/safari, export DEVELOPMENT_TEAM for the intended development team. Run `bash signed-build.sh` with a private PROBE_DERIVED_DATA directory. Use the printed app path for `bash verify-development.sh "$app"` and `bash ../tests/signed-mailbox.sh "$app"`. Run `sh build.sh` for standalone Swift tests and `node --test ../tests/safari-pairing.test.js ../tests/probe.test.js` for the worker and regression suite. The standalone build is ad hoc and cannot pair.

Archive only the signed ManifoldProbe.app with ditto -c -k --keepParent. Verify a round-trip extraction with codesign --verify --deep --strict. Transfer the archive on a read-only ISO. Keep the development identity, source checkout and host browser profiles outside the guest. Remove older copies of the probe from guest LaunchServices registration to avoid overlapping bundle IDs.

## Exercise in an offline guest

1. Extract and launch the signed app. Keep unsigned loading, private browsing access and website grants off. Create two named test profiles, A and B. Enable the Manifold Safari health probe in both.
2. Request a code in the companion and type it directly into the popup in A. Never put the code in logs or screenshots. The eight-digit invitation expires after three minutes or five incorrect submissions. A new code replaces the previous one.
3. Verify A reports paired. Click Test connection within 25 seconds of opening A’s popup. Verified • native push indicates direct wake. Verified • profile pull indicates the paired worker retrieved the outstanding challenge via the signed handler after the first second. The check runs only briefly after user interaction and does not promise unattended wake. Require a verified acknowledgement. With the app open, the CLI equivalent from a terminal is `ManifoldProbe.app/Contents/MacOS/Companion --test-pairing`. The legacy --lab-health UUID option also requires the existing binding.
4. Open B's popup. Require a different-profile denial. A successful companion test while both profiles are open cannot prove which window was active. Safari can deliver the wake to multiple workers. The signed handler uses only the native SFExtensionProfileKey to authorize the response.
5. Quit and reopen Safari, verify A remains paired and test again. Revoke in the companion. Reopen A's popup and check it is unpaired. Issue another code, pair B, test B and verify A now reports denial. Revoke and turn off the probe after testing.

## Scope

Only the extension popup may submit a pairing code. The native handler receives the Safari profile ID independently of JavaScript. Shared state uses the sandboxed team App Group, a file lock and atomic updates. A bound challenge contains a fresh generation, identity and five-second expiry. Revoke invalidates pending codes and acknowledgements, including after pairing the same profile again. Synthetic mailbox tests use a separate unbound path for transport checks. This is a test harness. It trusts the signed group members and does not provide a production broker credential.

## BrowserLab results • 2026-12-12

The guest ran offline, with the existing guest account and two named profiles. The initial signed build persisted Lab A's binding and denied Lab B, but returned no matching acknowledgement. The cause of that first failure was not isolated. Build 3 retains the native port, refreshes a disconnected port on popup use, accepts a plain UUID wake as well as dictionary forms and supports bounded challenge retrieval. Do not attribute the fix to any single change without an isolated comparison.

Version 0.2.1 build 3, guest session 4923B511-0684-470C-AFEA-17F1EA4EAC8E. Signed ZIP SHA-256 `211d3d54b6d71a51d9176748ae9d41e1c48116a1f024d4dddfc3345096791e4c`. ISO SHA-256 `2c2f05433935c4e24cf591f5c60307c64ae62702e6bc7942ee24dfe1b6543ef9`.

| Exercise | Observed result |
|---|---|
| Upgrade and guest reboot | Existing Lab A binding retained, Lab B denied |
| Test connection in A | Verified • native push, including a repeat with popup closed |
| Revoke A | Companion and A popup both unpaired |
| Pair B with fresh code | Verified • native push, Lab A denied |
| Quit Safari and test | needs_connection browser_closed |
| Relaunch Safari with only A open | No matching reply within the deadline |
| Open B after restart, without clicking the extension | Verified • native push |
| Revoke B | Companion and B popup both unpaired |
| Permissions and teardown | Safari reported no website access. Disabled probe separately in both profiles. Confirmed inactive in every profile. |

The guest was controlled through a fullscreen VM viewer. This was an interactive foreground experiment. No remote login or host directory sharing was required. The live passing checks used native push. The pull path, private-mode handling, replay and expiry were checked in fixtures, not independently demonstrated in live Safari. No production action or specialist integration is claimed.

## Manifold desktop health check

The single-user macOS desktop can run a one-shot check in Settings → Browser → Test Safari connection. There is no background polling. Chromium can remain disabled. A successful result describes the last challenge only. Agents cannot use it as a connection, lease or permission.

1. Verify the trusted build output using the signing steps above. Record its code directory hash from that verified build before copying the app. From the same terminal, set the pin for the Manifold process with `export MANIFOLD_SAFARI_CDHASH="$(codesign -dv --verbose=4 "$app" 2>&1 | sed -n 's/^CDHash=//p')"`. Launch the desktop executable directly from that environment. A Dock launch does not inherit a terminal export.
2. Use the identical signed bundle at `~/Applications/ManifoldProbe.app` without symlinks. A replacement build needs its own independently verified fingerprint. Enable both `browser.enabled` and `browser.safari.enabled` in the host configuration. Leave hosted authentication disabled only in an existing local single-user setup. Do not change a shared server's authentication for this test.
3. Pair a normal profile using the companion. Keep unsigned loading disabled. Open the paired profile and click the test button. Expect native push or profile pull. Revoke in the companion and check again. Expect an unpaired response when the extension is enabled and Safari is running.

The desktop proxy authenticates a bodyless POST to `/api/browser/safari/health` with the desktop process token and `X-Manifold-Browser: 1`. The server rejects standalone web sessions. The broker checks Apple's signature, the bundle identifier and the pinned code directory hash before and after running the fixed companion command. It accepts only exact replies on the child pipe with a matching exit status. The companion checks the binding generation and five-second acknowledgement. The broker allows one check at a time with an eight-second deadline. No profile ID, codes, raw errors or website data are returned.

For an offline test, run `bash ../tests/signed-broker.sh "$app"` from the Safari source directory with DEVELOPMENT_TEAM exported. This verifies the real app without launching it and drives an independently signed fixture through the broker using a temporary mailbox. Run the signed mailbox test separately for cross-process App Group coverage. Neither test exercises a live Safari window. This development check assumes the local user controls the install directory. A production action channel still needs authenticated live peer identity and per-session grants.

## Build 4 · one-run counts

In a paired profile, select Share counts in ManifoldProbe. Enter that separate eight-digit code in Safari counts on the intended chat, then select Allow this run. The code expires after 90 seconds or five failed attempts. Issuing a new code invalidates the previous native grant. The desktop sends a random 256-bit secret over the signed child's stdin. Only its digest is stored by the companion. Never put either value in a prompt, log or URL.

Only the browser tool on the first qualifying orchestrator run for that user, chat and project can request these operations.

- `{"action":"safari_count_tabs"}` returns the number of non-private tabs in normal windows.
- `{"action":"safari_count_windows"}` returns the number of distinct windows represented by those tabs.

The native handler checks the profile and pairing generation. The extension receives a fixed operation and an opaque request ID. It never returns tab IDs, window IDs, URLs, titles or page content. No new manifest permissions are required. Unknown privacy state fails closed. Results use the existing one-use browser receipt path.

The broker permits up to 16 requests over five minutes, expires access at run completion, and cancels pending reads on Stop sharing, project reassignment or chat deletion. Stop sharing drops the local capability. Its digest may remain in the companion until replacement, expiry or pairing revocation. Revoke in ManifoldProbe clears the binding and native permission together. The chat indicator reflects the local grant only. Each operation requires a fresh acknowledgement.

The development trust model assumes a trusted local account and signed installation. A code authenticates its holder. It does not attest the requesting desktop process to the companion. A stronger bidirectional identity channel and explicit tab and origin grants are still required for page reads or writes.

### Verification status

Signed fixture IPC, synthetic mailbox authorization and revocation, worker filtering, Go race tests, SQLite route tests and Vue tests have passed. The live Settings button and build 4 commands in BrowserLab still require guest verification. Keep the guest offline and do not substitute personal host Safari. Use known counts in Lab A and different counts in Lab B. Check the Settings button before and after revocation. Confirm that a second chat and a later run require fresh permission.
