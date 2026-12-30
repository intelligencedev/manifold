# Manifold

Manifold is an experimental desktop app for one person on macOS or Windows.
Connect a language model, open a project, and work in a chat where you can
inspect tool requests, approve actions and follow a run through to its result.

[Install and start a conversation](QUICKSTART.md) ·
[Protect and recover local data](QUICKSTART.md#protect-your-work) ·
[Contribute](CONTRIBUTING.md)

## Find your way around

| Goal | Where to go |
| --- | --- |
| Connect a provider or change models | **Settings → Models** |
| Configure full-duplex multimodal voice | **Settings → Realtime**, then **Realtime** |
| Give a chat a workspace | **Projects**, then **Chat** |
| Assign a task to a agent or team | **Agents** |
| Build and validate a workflow | **Flow** |
| Review scheduled work and its last result | **Pulse** |
| Check progress after an interruption | **Durable tasks** and the original chat |
| Compare runs, first response times and measured usage | **Overview** |
| Review local diagnostic history and prepare a report | **Settings → Diagnostics** |
| Inspect storage, create a backup or preview a restore | **Settings → Workspace & data** |

Overview has a fixed layout. Use the time range and detail views to
investigate changes. A missing measurement means the value is unknown.

## Before granting access

Chats can send selected context to the provider you choose. Check the
project, model, tool permissions and requested changes before approving.
Try a disposable project first. Chrome access
is optional and requires a separate connection. Keep backups of important
files outside the app.

Closing the window can keep scheduled work running while the computer
is awake. Choose **Quit Manifold** to stop the app. After sleep or a
restart, inspect the last recorded result before repeating a task that
could change files or contact another service.
