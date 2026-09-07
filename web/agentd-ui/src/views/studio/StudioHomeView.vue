<template>
  <section class="native-view flex h-full min-h-0 flex-col overflow-hidden">
    <AppToolbar
      title="Studio"
      :scope="capabilityLine"
      :show-sidebar-toggle="false"
    >
      <template #actions>
        <AppButton
          size="sm"
          :loading="createMutation.isPending.value"
          @click="createProject"
        >
          New song
        </AppButton>
      </template>
    </AppToolbar>

    <div class="min-h-0 flex-1 overflow-auto p-4">
      <p v-if="isLoading" class="text-sm text-subtle-foreground">
        Loading projects…
      </p>

      <MAlert v-else-if="isError" state="fail" label="ERROR">
        Could not load Studio projects. {{ errorMessage }}
      </MAlert>

      <div
        v-else-if="projects.length === 0"
        class="mx-auto mt-16 max-w-md rounded-4 border border-border/70 bg-surface p-8 text-center"
      >
        <h2 class="text-base font-semibold text-foreground">No songs yet</h2>
        <p class="mt-2 text-sm text-subtle-foreground">
          A song holds its arrangement, graph and assets in one document. Create
          one to open the workstation.
        </p>
        <AppButton class="mt-4" size="sm" @click="createProject">
          Create your first song
        </AppButton>
      </div>

      <ul v-else class="grid gap-2" data-testid="studio-project-list">
        <li
          v-for="project in projects"
          :key="project.id"
          class="flex items-center gap-3 rounded-4 border border-border/70 bg-surface px-4 py-3"
        >
          <button
            type="button"
            class="halo-focus min-w-0 flex-1 text-left"
            @click="openProject(project.id)"
          >
            <span class="block truncate text-sm font-semibold text-foreground">
              {{ project.name }}
            </span>
            <span
              class="mt-0.5 block truncate font-mono text-[10px] uppercase tracking-[0.1em] text-faint-foreground"
            >
              v{{ project.version }} · updated
              {{ formatTimestamp(project.updated_at) }}
            </span>
          </button>
          <AppButton
            size="sm"
            variant="ghost"
            :aria-label="`Delete ${project.name}`"
            @click="deleteProject(project)"
          >
            Delete
          </AppButton>
        </li>
      </ul>
    </div>
  </section>
</template>

<script setup lang="ts">
import { useMutation, useQuery, useQueryClient } from "@tanstack/vue-query";
import { computed } from "vue";
import { useRouter } from "vue-router";

import {
  createStudioProject,
  deleteStudioProject,
  getStudioStatus,
  listStudioProjects,
} from "@/api/studio";
import AppButton from "@/components/ui/AppButton.vue";
import AppToolbar from "@/components/ui/AppToolbar.vue";
import MAlert from "@/components/ui/MAlert.vue";
import { confirmDialog, promptDialog } from "@/lib/dialogs";
import type { StudioProjectSummary } from "@/types/studio";

const router = useRouter();
const queryClient = useQueryClient();

const {
  data: projectData,
  isLoading,
  isError,
  error,
} = useQuery({
  queryKey: ["studio", "projects"],
  queryFn: listStudioProjects,
});

// The status endpoint is what proves the host is actually capable of the work
// this view leads into, so its answer is surfaced rather than logged. A failure
// here must not blank the project list, so it is queried separately.
const { data: statusData } = useQuery({
  queryKey: ["studio", "status"],
  queryFn: getStudioStatus,
  retry: false,
});

const projects = computed<StudioProjectSummary[]>(
  () => projectData.value ?? [],
);

const errorMessage = computed(() =>
  error.value instanceof Error ? error.value.message : "",
);

const capabilityLine = computed(() => {
  const status = statusData.value;
  if (!status) return undefined;
  const parts = [
    status.gpu?.available
      ? `GPU ${status.gpu.adapter || status.gpu.backend || "available"}`
      : `GPU unavailable${status.gpu?.reason ? ` (${status.gpu.reason})` : ""}`,
    status.ffmpeg_available ? "ffmpeg ready" : "ffmpeg missing",
  ];
  return parts.join(" · ");
});

const createMutation = useMutation({
  mutationFn: (name: string) => createStudioProject(name),
  onSuccess: async (project) => {
    await queryClient.invalidateQueries({ queryKey: ["studio", "projects"] });
    await openProject(project.id);
  },
});

const deleteMutation = useMutation({
  mutationFn: (id: string) => deleteStudioProject(id),
  onSuccess: () =>
    queryClient.invalidateQueries({ queryKey: ["studio", "projects"] }),
});

async function createProject() {
  const name = await promptDialog("Name your song", {
    title: "New song",
    confirmLabel: "Create",
    defaultValue: "Untitled song",
  });
  const trimmed = name?.trim();
  if (!trimmed) return;
  await createMutation.mutateAsync(trimmed);
}

async function deleteProject(project: StudioProjectSummary) {
  const confirmed = await confirmDialog(
    `Delete "${project.name}"? This removes the song document.`,
    { title: "Delete song", confirmLabel: "Delete", destructive: true },
  );
  if (!confirmed) return;
  await deleteMutation.mutateAsync(project.id);
}

async function openProject(projectId: string) {
  await router.push({ name: "studio-project", params: { projectId } });
}

function formatTimestamp(value: string) {
  const parsed = new Date(value);
  return Number.isNaN(parsed.getTime()) ? value : parsed.toLocaleString();
}
</script>
