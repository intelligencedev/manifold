<template>
  <section class="native-view flex h-full min-h-0 flex-col overflow-hidden">
    <AppToolbar
      :title="toolbarTitle"
      :scope="toolbarScope"
      :show-sidebar-toggle="false"
    >
      <template #actions>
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
              title="Graph"
              phase="Phase 2"
              note="The typed-port node canvas that owns signal flow."
            />
          </template>

          <div class="flex h-full min-h-0 flex-col">
            <StudioPlaceholderPanel
              class="min-h-0 flex-1"
              title="Arrange"
              phase="Phase 5"
              note="The GPU-rendered timeline of clips, markers and sections."
            />
            <StudioPlaceholderPanel
              class="min-h-[180px] shrink-0 border-t border-border"
              title="Mixer"
              phase="Phase 6"
              note="Channel strips, sends and metering."
            />
          </div>
        </SplitView>

        <InspectorPane title="Inspector">
          <StudioPlaceholderPanel
            title="Inspector"
            phase="Phase 3"
            note="Manifest-driven widgets for the current selection."
          />
        </InspectorPane>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { useQuery } from "@tanstack/vue-query";
import { computed } from "vue";
import { useRoute, useRouter } from "vue-router";

import { getStudioProject, isStudioNotFound } from "@/api/studio";
import AppButton from "@/components/ui/AppButton.vue";
import AppToolbar from "@/components/ui/AppToolbar.vue";
import InspectorPane from "@/components/ui/InspectorPane.vue";
import MAlert from "@/components/ui/MAlert.vue";
import SplitView from "@/components/ui/SplitView.vue";
import StudioTransportBar from "@/components/studio/transport/StudioTransportBar.vue";
import StudioPlaceholderPanel from "@/components/studio/StudioPlaceholderPanel.vue";

const route = useRoute();
const router = useRouter();

const projectId = computed(() => String(route.params.projectId ?? ""));

const { data, isLoading, isError, error } = useQuery({
  queryKey: computed(() => ["studio", "project", projectId.value]),
  queryFn: () => getStudioProject(projectId.value),
  enabled: computed(() => projectId.value !== ""),
  retry: false,
});

// A deleted or mistyped id is an ordinary outcome of a shareable URL, so it
// reads as its own state rather than as a failure.
const notFound = computed(() => isError.value && isStudioNotFound(error.value));

const errorMessage = computed(() =>
  error.value instanceof Error ? error.value.message : "",
);

const toolbarTitle = computed(() => data.value?.name ?? "Studio");

const toolbarScope = computed(() =>
  data.value ? `v${data.value.version}` : undefined,
);

async function backToBrowser() {
  await router.push({ name: "studio" });
}
</script>
