import { ref } from "vue";
import { StorageCheck } from "@/lib/native";

type Source = "profile" | "copy";
type Action = Source | "save";

// The native service exports its last inspection. Keep the guard across
// Settings remounts so an older check cannot replace a newer report.
const busy = ref<Action>();

const messages = {
  ok: "The database is readable. Text search and vector search passed.",
  missing:
    "Manifold could not find the database. Check that the drive is connected or choose another copy.",
  locked: "The database is locked. Close other apps using it and try again.",
  incompatible: "Choose a Manifold database. This file is incompatible.",
  damaged:
    "SQLite found damage. Keep the original safe and check a backup before making changes.",
  timeout:
    "The check timed out. Try again when the drive is less busy or check a local copy.",
  failed: "The check could not finish. Verify read permission and try again.",
};

export function useStorageCheck() {
  const result = ref<{ source: Source; message: string; summary: string }>();
  const error = ref("");
  const saved = ref(false);

  async function run(action: Action) {
    if (busy.value) return;
    busy.value = action;
    error.value = "";
    saved.value = false;
    try {
      if (action === "save") {
        saved.value = Boolean(await StorageCheck.SaveReport());
        return;
      }
      const check =
        action === "profile"
          ? await StorageCheck.CheckProfile()
          : await StorageCheck.CheckCopy();
      if (!check) return; // Native picker cancelled. The last report is still valid.
      result.value = {
        source: action,
        message: (check.state && messages[check.state]) || messages.failed,
        summary:
          check.state === "ok"
            ? `${check.sizeBytes.toLocaleString()} bytes · ${check.tables} tables · ${check.migrations} migrations · ${check.journalMode?.toUpperCase()} journal`
            : "",
      };
    } catch {
      if (action === "save") {
        error.value =
          "Could not save the report. Choose a new .json file in a writable folder and try again.";
      } else {
        result.value = undefined;
        error.value =
          "Could not check storage. Check file access and try again.";
      }
    } finally {
      busy.value = undefined;
    }
  }

  return { busy, result, error, saved, run };
}
