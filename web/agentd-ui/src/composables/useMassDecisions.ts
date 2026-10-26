import { computed, type Ref } from "vue";
import { useMutation, useQuery, useQueryClient } from "@tanstack/vue-query";
import { getDecisionDefaults } from "@/api/decisions";
import { listNamedSecrets } from "@/api/secrets";
import {
  fetchMassEvents,
  saveMassDecision,
  type MassDecisionConfig,
} from "@/api/mass";

export function useMassDecisionOptions() {
  const endpoints = useQuery({
    queryKey: ["decision-defaults"],
    queryFn: getDecisionDefaults,
  });
  const secrets = useQuery({
    queryKey: ["named-secrets"],
    queryFn: listNamedSecrets,
  });
  return { endpoints, secrets };
}

export function useMassDecisions(id: Ref<string>, running: Ref<boolean>) {
  const client = useQueryClient();
  const events = useQuery({
    queryKey: computed(() => ["mass-decisions", id.value]),
    queryFn: () => fetchMassEvents(id.value),
    refetchInterval: computed(() => (running.value ? 3000 : false)),
  });
  const save = useMutation({
    mutationFn: (config: MassDecisionConfig) =>
      saveMassDecision(id.value, config),
    onSuccess: () =>
      client.invalidateQueries({ queryKey: ["mass-decisions", id.value] }),
  });
  return { events, save };
}
