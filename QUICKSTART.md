# First conversation in Manifold

## Install the desktop app

Use a trusted desktop package for your computer. This development branch
produces test packages. It does not publish signed releases. Avoid installing
a test build over a working copy or pointing it at your everyday profile.

- **macOS** — Open the universal disk image, drag **Manifold** to
  **Applications**, then open it from Applications.
- **Windows x64** — Open the Manifold installer, follow its prompts and
  start **Manifold** from the Start menu.

If the operating system blocks the package, obtain a trusted build before
continuing. Keep the previous version and a backup if you are upgrading.

## Connect a model

1. On **Welcome**, choose a provider. For an existing profile, open
   **Settings → Models** and choose **Connect a provider** or **Change provider**.
2. Enter the provider's key if required. For a compatible local model,
   select its connection and check **Base URL**. Use the address supplied
   by your model runtime. Make sure the model is running.
3. Choose a model or enter its exact ID. Choose **Verify and save**.
   If verification needs a test prompt, review the request first.
   Your provider may charge for it.
4. Choose **Start chat**. Try “What are three questions I should ask
   before starting a project?” Wait for a complete answer. You can add
   files, tools, browser access and speech later.

If setup fails, check the model ID, key and provider address, then retry.
A successful connection check can still be followed by a provider error.
Use **Overview** to find the run and **Settings → Diagnostics** to check
whether history is available. Choose **Preview report** and review the
contents before **Save report…**. You decide whether to share the file.

## Leave and return

If prompted when closing the window, **Hide Manifold** stops microphone
capture and leaves scheduled tasks running while the computer is awake.
Use the Dock or menu bar on macOS, or the system tray on Windows, to
show the window again. **Quit Manifold** stops background work. After
sleep or relaunch, check **Pulse** and **Durable tasks** for interrupted
or overdue work. Confirm the last result before retrying.

## Protect your work

Open **Settings → Workspace & data** to check storage and make a backup.
Keep the original profile and its key. Back up project folders separately.
If the app cannot start, use **Check Storage** to inspect a local database.
Use **Recover Data…** when offered to preview a restore or return to the
previous database. If you see **Migration required**, quit and keep the
original profile for the earlier version. Creating a separate local profile
starts empty. See the [recovery guide](docs/migration/recovery.md).
