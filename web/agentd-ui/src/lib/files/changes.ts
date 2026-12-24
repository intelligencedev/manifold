import type { FileChange, FileEdit } from "@/api/runs";

/** Everything the newest run did to one file. */
export interface ChangedPath {
  path: string;
  agent: string;
  run: string;
  runId: string;
  at: string;
  /** Oldest first. */
  steps: FileChange[];
}

/** A path inside the project, or nothing for a file somewhere else. */
export function insideProject(path: string, root = ""): string {
  let clean = path.replaceAll("\\", "/");
  const base = root.replaceAll("\\", "/").replace(/\/+$/, "");
  if (base && clean.startsWith(`${base}/`))
    clean = clean.slice(base.length + 1);
  if (/^(\/|[A-Za-z]:\/|~)/.test(clean)) return "";
  const parts: string[] = [];
  for (const part of clean.split("/")) {
    if (!part || part === ".") continue;
    if (part !== "..") parts.push(part);
    else if (!parts.pop()) return "";
  }
  return parts.join("/");
}

/** Groups changes by file, for the newest run that touched it. */
export function byPath(changes: FileChange[], root = ""): ChangedPath[] {
  const files = new Map<string, ChangedPath>();
  for (const change of changes) {
    const path = insideProject(change.path, root);
    if (!path) continue;
    const known = files.get(path);
    if (!known)
      files.set(path, {
        path,
        agent: change.agent || "an agent",
        run: change.run,
        runId: change.runId,
        at: change.at,
        steps: [change],
      });
    else if (known.runId === change.runId) known.steps.unshift(change);
  }
  return [...files.values()];
}

/** "Changed by debugger in “Fix the export”". */
export function changeWords(file: ChangedPath): string {
  const last = file.steps.at(-1)!.did;
  const did =
    last !== "deleted" && file.steps.some((step) => step.did === "added")
      ? "added"
      : last;
  const word = {
    added: "Added",
    wrote: "Written",
    changed: "Changed",
    moved: "Moved",
    deleted: "Deleted",
  }[did];
  return `${word} by ${file.agent} in “${file.run}”`;
}

export const isDeleted = (file: ChangedPath) =>
  file.steps.at(-1)?.did === "deleted";

/** Whether every step carries the text it replaced. */
export const canPutBack = (file: ChangedPath) =>
  file.steps.every((step) => step.undo);

/**
 * The file as it was before the run: its text, "delete" for a file the run
 * added, or nothing when the file has moved on since.
 */
export function putBack(
  text: string,
  file: ChangedPath,
): { text: string } | "delete" | undefined {
  let now = text;
  for (const step of [...file.steps].reverse()) {
    if (!step.undo) return undefined;
    for (const { before, after } of [...(step.edits ?? [])].reverse()) {
      if (step.did === "added")
        return now === after || now + "\n" === after ? "delete" : undefined;
      const at = after ? now.indexOf(after) : -1;
      if (at < 0 || now.indexOf(after, at + 1) >= 0) return undefined;
      now = now.slice(0, at) + before + now.slice(at + after.length);
    }
  }
  return { text: now };
}

export interface DiffLine {
  kind: "same" | "gone" | "new" | "more";
  text: string;
}

/** The changed lines of one edit, with at most two lines around them. */
export function diffLines(edit: FileEdit, most = 60): DiffLine[] {
  const split = (text: string) =>
    text ? text.replace(/\n$/, "").split("\n") : [];
  const before = split(edit.before);
  const after = split(edit.after);
  let head = 0;
  while (
    head < Math.min(before.length, after.length) &&
    before[head] === after[head]
  )
    head++;
  let tail = 0;
  while (
    tail < Math.min(before.length, after.length) - head &&
    before.at(-1 - tail) === after.at(-1 - tail)
  )
    tail++;
  const as = (kind: DiffLine["kind"]) => (text: string) => ({ kind, text });
  const lines: DiffLine[] = [
    ...before.slice(Math.max(0, head - 2), head).map(as("same")),
    ...before.slice(head, before.length - tail).map(as("gone")),
    ...after.slice(head, after.length - tail).map(as("new")),
    ...after
      .slice(after.length - tail, after.length - tail + 2)
      .map(as("same")),
  ];
  return lines.length > most
    ? [
        ...lines.slice(0, most),
        { kind: "more", text: `and ${lines.length - most} more lines` },
      ]
    : lines;
}
