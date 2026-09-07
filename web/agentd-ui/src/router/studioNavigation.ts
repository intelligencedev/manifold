import { onBeforeUnmount, onMounted, type Ref } from "vue";
import { onBeforeRouteLeave, onBeforeRouteUpdate } from "vue-router";

/** Keep the current song open when saving fails, rather than losing edits. */
export function useStudioNavigation(
  studio: {
    save: () => Promise<void>;
    close: () => Promise<void>;
    hasUnsaved: () => boolean;
  },
  error: Ref<string>,
): void {
  async function saveBeforeNavigation(): Promise<boolean> {
    try {
      await studio.save();
      error.value = "";
      return true;
    } catch (cause) {
      error.value = `Could not save this song. Navigation cancelled. ${cause instanceof Error ? cause.message : String(cause)}`;
      return false;
    }
  }
  onBeforeRouteLeave(saveBeforeNavigation);
  onBeforeRouteUpdate(
    async (to, from) =>
      to.params.projectId === from.params.projectId ||
      (await saveBeforeNavigation()),
  );

  function beforeUnload(event: BeforeUnloadEvent): void {
    if (!studio.hasUnsaved()) return;
    event.preventDefault();
    event.returnValue = "";
  }
  onMounted(() => window.addEventListener("beforeunload", beforeUnload));
  onBeforeUnmount(() => {
    window.removeEventListener("beforeunload", beforeUnload);
    // Guards save before unmount. Unexpected host teardown cannot await this,
    // but close still retains unsaved state on failure instead of discarding it.
    void studio.close().catch((cause) => {
      error.value = String(cause);
    });
  });
}
