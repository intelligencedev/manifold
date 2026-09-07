import { computed, ref, watch, type Ref } from "vue";

import { listSkills, type SkillSummary } from "@/api/skills";

/**
 * Tracks which skill the composer will run. Only state-mode skills are offered:
 * an ordinary skill is discovered by the model through the prompt catalog and
 * naming one here would change nothing about the run.
 *
 * The selection is per project. Switching projects clears it, because a skill
 * id resolves against the project directory and would not exist elsewhere.
 */
export function useChatSkillSelection(
  selectedProjectId: Ref<string>,
  fetchImpl: typeof fetch = fetch,
) {
  const skills = ref<SkillSummary[]>([]);
  const selectedSkillId = ref("");
  const loading = ref(false);
  const error = ref("");

  const stateSkills = computed(() =>
    skills.value.filter((skill) => skill.executionMode === "state"),
  );

  const selectedSkill = computed(() =>
    stateSkills.value.find((skill) => skill.skillId === selectedSkillId.value),
  );

  /** Available only when the project actually offers a state-mode skill. */
  const available = computed(() => stateSkills.value.length > 0);

  async function refresh() {
    const projectId = (selectedProjectId.value || "").trim();
    if (!projectId) {
      skills.value = [];
      selectedSkillId.value = "";
      error.value = "";
      return;
    }
    loading.value = true;
    error.value = "";
    try {
      skills.value = await listSkills(projectId, fetchImpl);
      // A selection that no longer resolves would silently run as a normal
      // chat, so drop it rather than send an id the backend will ignore.
      if (
        selectedSkillId.value &&
        !stateSkills.value.some(
          (skill) => skill.skillId === selectedSkillId.value,
        )
      ) {
        selectedSkillId.value = "";
      }
    } catch (err) {
      skills.value = [];
      selectedSkillId.value = "";
      error.value =
        err instanceof Error ? err.message : "failed to load skills";
    } finally {
      loading.value = false;
    }
  }

  function setSelectedSkillId(value: string) {
    selectedSkillId.value = (value || "").trim();
  }

  watch(
    selectedProjectId,
    () => {
      selectedSkillId.value = "";
      void refresh();
    },
    { immediate: true },
  );

  return {
    skills,
    stateSkills,
    selectedSkillId,
    selectedSkill,
    available,
    loading,
    error,
    refresh,
    setSelectedSkillId,
  };
}
