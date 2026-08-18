<template>
  <section class="native-view flex h-full min-h-0 flex-col overflow-hidden">
    <AppToolbar
      :title="toolbarTitle"
      :scope="toolbarScope"
      :show-sidebar-toggle="false"
    >
      <template #actions>
        <MStatus :state="syncStatus.state" :label="syncStatus.label" />
        <AppButton
          size="sm"
          variant="ghost"
          :disabled="!studio.canUndo"
          :title="
            studio.undoLabel ? `Undo ${studio.undoLabel}` : 'Nothing to undo'
          "
          @click="studio.undo()"
        >
          Undo
        </AppButton>
        <AppButton
          size="sm"
          variant="ghost"
          :disabled="!studio.canRedo"
          :title="
            studio.redoLabel ? `Redo ${studio.redoLabel}` : 'Nothing to redo'
          "
          @click="studio.redo()"
        >
          Redo
        </AppButton>
        <AppButton size="sm" variant="ghost" @click="backToBrowser">
          All songs
        </AppButton>
      </template>
    </AppToolbar>

    <p v-if="isLoading" class="p-4 text-sm text-subtle-foreground">
      Loading song…
    </p>

    <div v-else-if="notFound" class="p-4">
      <MAlert state="warn" label="MISSING">
        No song with id "{{ projectId }}". It may have been deleted.
      </MAlert>
    </div>

    <div v-else-if="isError" class="p-4">
      <MAlert state="fail" label="ERROR">
        Could not load this song. {{ errorMessage }}
      </MAlert>
    </div>

    <div v-else class="flex min-h-0 flex-1 flex-col overflow-hidden">
      <StudioTransportBar />

      <div class="flex min-h-0 flex-1 overflow-hidden">
        <SplitView class="min-w-0 flex-1" :secondary="true" :primary-size="260">
          <template #secondary>
            <StudioPlaceholderPanel
              title="Tracks"
              phase="Phase 5"
              note="Track list, routing and record arming."
            />
          </template>

          <!-- The graph is the main surface: in a DAG-first workstation it is
               where the song is built, not a side panel. -->
          <div class="flex h-full min-h-0 flex-col">
            <GraphCanvas
              class="min-h-0 flex-1"
              :view="studio.graph"
              :runtime="engineDiagnostics"
            />
            <StudioPlaceholderPanel
              class="min-h-[180px] shrink-0 border-t border-border"
              title="Arrange"
              phase="Phase 5"
              note="The GPU-rendered timeline of clips, markers and sections."
            />
          </div>
        </SplitView>

        <InspectorPane title="Inspector">
          <NodeInspector :view="studio.graph" :doc="studio.doc" />
        </InspectorPane>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";

import { isStudioNotFound } from "@/api/studio";
import { useStudioStore } from "@/stores/studio/studioStore";
import AppButton from "@/components/ui/AppButton.vue";
import AppToolbar from "@/components/ui/AppToolbar.vue";
import InspectorPane from "@/components/ui/InspectorPane.vue";
import MAlert from "@/components/ui/MAlert.vue";
import MStatus from "@/components/ui/MStatus.vue";
import SplitView from "@/components/ui/SplitView.vue";
import GraphCanvas from "@/components/studio/graph/GraphCanvas.vue";
import NodeInspector from "@/components/studio/graph/NodeInspector.vue";
import StudioTransportBar from "@/components/studio/transport/StudioTransportBar.vue";
import StudioPlaceholderPanel from "@/components/studio/StudioPlaceholderPanel.vue";

const route = useRoute();
const router = useRouter();

const projectId = computed(() => String(route.params.projectId ?? ""));

// The song is owned by the store rather than by Vue Query: it is mutable
// client state kept in step with the server by the sync loop, not a cached
// server response. Vue Query still backs the read-only project lists.
const studio = useStudioStore();

/**
 * Engine and sync problems, for the canvas's diagnostics strip.
 *
 * Passed down rather than read by the canvas, which has no business reaching
 * into the audio engine to ask how it is doing.
 */
const engineDiagnostics = computed(() => ({
  engineError: studio.engineError,
  unsupported: studio.unsupportedNodes,
  overruns: studio.engineOverruns,
  load: studio.engineLoad,
  syncError: studio.lastError,
  renderError: studio.renderError,
}));

const isLoading = ref(false);
const openError = ref<unknown>(null);

watch(
  projectId,
  async (id) => {
    if (!id) return;
    isLoading.value = true;
    openError.value = null;
    try {
      await studio.open(id);
    } catch (error) {
      openError.value = error;
    } finally {
      isLoading.value = false;
    }
  },
  { immediate: true },
);

// Closing detaches the event stream; leaving it attached would keep a server
// subscriber alive for a song the user is no longer looking at.
onBeforeUnmount(() => studio.close());

const isError = computed(() => openError.value !== null);

// A deleted or mistyped id is an ordinary outcome of a shareable URL, so it
// reads as its own state rather than as a failure.
const notFound = computed(() => isStudioNotFound(openError.value));

const errorMessage = computed(() =>
  openError.value instanceof Error ? openError.value.message : "",
);

const toolbarTitle = computed(() => studio.name || "Studio");

const toolbarScope = computed(() =>
  studio.isOpen ? `v${studio.version}` : undefined,
);

// The sync state is the honest answer to "is my work saved?", so it is shown
// rather than hidden behind an optimistic checkmark.
const syncStatus = computed(() => {
  switch (studio.syncState) {
    case "saving":
      return { state: "run" as const, label: "SAVING" };
    case "conflict":
      return { state: "warn" as const, label: "MERGING" };
    case "offline":
      return { state: "warn" as const, label: "OFFLINE" };
    case "error":
      return { state: "danger" as const, label: "UNSAVED" };
    default:
      return { state: "ok" as const, label: "SAVED" };
  }
});

async function backToBrowser() {
  await router.push({ name: "studio" });
}
</script>
