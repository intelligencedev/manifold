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

## Realtime voice & full-duplex multimodal models

Open **Realtime** for live voice conversations. Manifold supports two modes:

- **Cascaded (STT + Agent + TTS)** — Records locally with VAD, transcribes with
  Moonshine or a configured STT endpoint, runs your selected Agent/Team (works
  with every chat provider, including Anthropic Claude), and speaks replies
  through your configured TTS endpoint.
- **Native Full-Duplex Multimodal** — Streams continuous audio (and optional
  camera frames) directly to a native full-duplex WebSocket model through
  Manifold's authenticated desktop bridge. Supported protocol adapters:
  - **`llama.cpp-omni` (`comni`)** — local or LAN `/backend` WebSocket servers
    such as `openbmb/MiniCPM-o-5_5` (`ws://<host>:19095/backend`).
  - **OpenAI Realtime** — `wss://api.openai.com/v1/realtime` (uses a named
    secret from **Settings → Secrets**).
  - **OpenRouter Realtime (Alpha)** — `wss://openrouter.ai/api/alpha/realtime`.
  - **Google Gemini Live** — `BidiGenerateContent` WebSocket via `x-goog-api-key`.

### Configure a full-duplex profile

1. Open **Settings → Realtime** (under *Models and memory*).
2. Click a preset button (for example **`+ MiniCPM-o (llama.cpp-omni)`**).
3. Enter your **WebSocket endpoint** (e.g., `ws://<host>:19095/backend`) and,
   for cloud providers, select an **API key secret** from **Settings → Secrets**.
4. Review or customize the full-duplex parameters:
   - **Full-duplex system prompt** — dedicated spoken instructions owned by the
     profile.
   - **Duplex mode** (`full_duplex` / `half_duplex`), **Input modality**
     (`audio` or `audio_video`), **Audio chunk cadence (ms)**, **Sample rates**,
     and **Model load / init timeout (s)**.
   - **Use TTS**, **Generate audio**, **Function-calling duplex (`fc_duplex`)**,
     **Non-spoken budgets** (for `llama.cpp-omni`), and **Save spoken transcript
     to Chat**.
   - **Tools & Tool search** — choose **No tools**, **Allow any tool**, or
     **Allow list** (with searchable tool picker), and toggle **Tool search**
     to expose `tool_search` for on-demand schema discovery.
5. Click **Test connection** to verify reachability, optionally set **Default
   mode** to **Native Full-Duplex Multimodal**, and click **Save Realtime
   Settings** (applies on the next call without restarting).
6. Open **Realtime**, select your profile under **Engine**, optionally open
   **Model setup** to adjust parameters for that session, and click **Start
   conversation**. Only one native full-duplex session runs at a time;
   headphones are recommended to avoid acoustic feedback.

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
starts empty.
