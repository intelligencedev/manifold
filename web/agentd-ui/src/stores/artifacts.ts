import { defineStore } from "pinia";
import { ref } from "vue";

export interface ArtifactItem {
  id: string;
  title: string;
  source: string;
}

export const useArtifactStore = defineStore("artifacts", () => {
  const open = ref(false);
  const active = ref<ArtifactItem | null>(null);
  const hostAvailable = ref(false);

  function setHostAvailable(available: boolean) {
    hostAvailable.value = available;
  }

  function openArtifact(item: ArtifactItem) {
    active.value = { ...item };
    open.value = true;
  }

  function closeArtifact() {
    open.value = false;
  }

  function clearArtifact() {
    open.value = false;
    active.value = null;
  }

  return {
    open,
    active,
    hostAvailable,
    setHostAvailable,
    openArtifact,
    closeArtifact,
    clearArtifact,
  };
});
