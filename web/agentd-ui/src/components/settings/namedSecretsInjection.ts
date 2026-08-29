import type { InjectionKey, Ref } from "vue";

import type { NamedSecret } from "@/api/secrets";

/**
 * Named secrets offered to config editors. ConfigValueField is recursive, so a
 * page provides the list once instead of threading it through every nested
 * field. Both keys are optional: an editor mounted without a provider (a unit
 * test, a standalone form) falls back to an empty list and still renders.
 */
export const namedSecretsKey: InjectionKey<Ref<NamedSecret[]>> =
  Symbol("namedSecrets");

export const namedSecretsLoadingKey: InjectionKey<Ref<boolean>> = Symbol(
  "namedSecretsLoading",
);
