# Native desktop tests

These tests launch the compiled app and use it through the operating system's
accessibility API: Accessibility on macOS, UI Automation on Windows. They do
not talk to the app's HTTP server, so they keep working when that changes.
A browser preview is never a substitute for a native pass.

## Run them

Run from a signed-in desktop session. The tests open windows and take keyboard
focus. Each run uses a new temporary profile and a fake model.

    make test-desktop-native

On Windows, build the frontend and then run:

    $env:MANIFOLD_DESKTOP_NATIVE = "1"
    go test -count=1 -artifacts -run TestNative -v ./tests/desktop

macOS must allow the app that runs the tests (Terminal, or the CI agent) under
System Settings > Privacy & Security > Accessibility. Without that permission
the tests fail. Without `MANIFOLD_DESKTOP_NATIVE` they are skipped, which is
not a pass.

Each run leaves `report.json` with the source revision, build tags, scenario,
processes, timings and result. A failed phase adds a screenshot of the app's
own window, its controls and a redacted log. `-artifacts` keeps these files.

The model scenario verifies the loopback fixture in Settings, sends one
synthetic chat, reopens the profile, schedules a disconnect and checks that
the next launch returns to setup. The navigation scenario checks storage,
diagnostics, execution policy, browser restrictions, projects, specialists,
Pulse, Flow, Code QA and Beliefs. It must generate no inference traffic. It does not pair a
browser, authorize a site, mount a folder or execute a scheduled task.

## The test build

The `desktoptest` build tag replaces
`cmd/manifold-desktop/identity.go` with `identity_desktoptest.go`. That build has its own
bundle and single-instance identity and reads three variables at startup:

| Variable | Meaning |
| --- | --- |
| `MANIFOLD_TEST_SCENARIO` | `first-run`, `chat`, `delegation` or `recovery`. Anything else stops the launch. |
| `MANIFOLD_TEST_ROOT` | A `manifold-desktop-test-*` directory directly under the temporary directory. Any other path stops the launch. |
| `MANIFOLD_TEST_PROVIDER` | The fake model's loopback URL. |

It drops the rest of the environment. The router, stores, worker and UI are the
product's own. The fake model runs in the test process.

Release builds contain none of this. `TestReleaseBuildExcludesTestSupport`
checks the package graph. The packaging scripts refuse the tag.

## Checking a packaged app

    make check-desktop-package

inspects `dist/Manifold.app` or `dist/Manifold.exe`. It fails when the app was
built with the test tag or without `production`, when it lacks the UI page and
entry script now in `internal/webui/dist`, a bundled skill or a Chrome
extension file, when it contains the placeholder page, or when a macOS bundle
lacks the extension archive. A `production` build without a built UI does not
compile at all.

    make check-desktop-package DESKTOP_PACKAGE_START=1

also starts the app on an empty temporary home and waits until it has
installed a bundled skill and owns its profile, then ends it. A release build
hands a second launch over to the first, so run this only where no other
Manifold is running. The release workflow runs both on macOS and Windows.

## How controls are found

Tests name a control by role and accessible name, ignoring case: webviews
report a label the way CSS draws it, so an uppercase style changes it. Give every Vue control a
visible label or `aria-label`, and prefer changing the label to changing the
driver.

| Role | macOS | Windows |
| --- | --- | --- |
| `window` | `AXWindow` | `Window` |
| `button` | `AXButton` | `Button` |
| `textbox` | `AXTextField`, `AXTextArea` | `Edit` |
| `select` | `AXPopUpButton` | `ComboBox` |
| `checkbox` | `AXCheckBox` | `CheckBox` |
| `link` | `AXLink` | `Hyperlink` |
| `heading` | `AXHeading` | an element with a heading level |
| `text` | `AXStaticText` | `Text` |

| In the app | Control |
| --- | --- |
| Setup | heading `Welcome`, select `Provider`, textboxes `API key`, `Model`, `Base URL`, button `Continue` |
| Chat | textbox `Message`, button `Send message` or `Stop generating` |
| Quit | macOS: application menu, `Quit Manifold Test`. Windows: Ctrl+Q on the focused test window. Close keeps Pulse alive |

Password fields never report their value.

## Not covered

- System permission prompts, sign-in pages in the browser, and real sleep and
  wake need a person.
- WebKit's helper processes belong to the system, so the report lists only the
  app's own children.

### Private delegation

The native test build ignores external backend overrides and never writes a
discovery record. The editor fixture requests an `ask_agent` call, observes
the specialist's model request and checks for its tool result in the next
parent request. The UI must display the final reply while the discovery file
is still absent. Run `go test -run TestPrivateBridge ./tests/desktop` for the
same provider exchange with the asset proxy and backend in a disposable
process. Only the native suite also drives the packaged webview.
