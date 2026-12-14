const key = "manifold.speech.output.v1";
type SelectableContext = AudioContext & {
  setSinkId?: (id: string) => Promise<void>;
  sinkId?: unknown;
};

export function supportsOutput() {
  return (
    typeof AudioContext !== "undefined" &&
    typeof (AudioContext.prototype as SelectableContext).setSinkId ===
      "function"
  );
}
export function outputChoice() {
  try {
    return supportsOutput() ? localStorage.getItem(key) || "" : "";
  } catch {
    return "";
  }
}
export function saveOutput(id: string) {
  localStorage.setItem(key, id);
}
export async function routeSpeech(context: SelectableContext) {
  const choice = outputChoice();
  if (context.setSinkId && (context.sinkId ?? "") !== choice)
    await context.setSinkId(choice);
}
