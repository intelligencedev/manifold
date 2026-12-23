import type { DatasetRow } from "@/api/playground";

/** The names a prompt expects to be filled, as {{name}}, in reading order. */
export function placeholders(template: string): string[] {
  const names = [...template.matchAll(/\{\{(.*?)\}\}/gs)].map((match) =>
    match[1].trim(),
  );
  return [...new Set(names)].filter(Boolean);
}

/** What the example would have to say before the prompt can be filled. */
export const missingInputs = (template: string, row?: DatasetRow) =>
  placeholders(template).filter((name) => !(name in (row?.inputs ?? {})));

export function fieldsOf(rows: DatasetRow[]): string[] {
  return [...new Set(rows.flatMap((row) => Object.keys(row.inputs ?? {})))];
}

export function textOf(value: unknown): string {
  if (value === undefined || value === null) return "";
  if (typeof value === "string") return value;
  return JSON.stringify(value, null, 2) ?? String(value);
}

/** Reads a typed value back. What was a number or a list stays one. */
export function valueOf(text: string, before?: unknown): unknown {
  if (before === undefined || before === null || typeof before === "string")
    return text;
  try {
    return JSON.parse(text);
  } catch {
    return text;
  }
}

/** A short free name for a new example. */
export function nextRowId(rows: DatasetRow[]): string {
  const taken = new Set(rows.map((row) => row.id));
  let number = rows.length + 1;
  while (taken.has(`example-${number}`)) number += 1;
  return `example-${number}`;
}

/** Any name will do for an example, as long as no other has it. */
export function rowErrors(rows: DatasetRow[]): string {
  const seen = new Set<string>();
  for (const row of rows) {
    const id = row.id.trim();
    if (!id) return "Every example needs a name.";
    if (seen.has(id)) return `Two examples are called “${id}”.`;
    seen.add(id);
  }
  return "";
}

/** The version number after this one: 1.2 follows 1.1, 1.0.4 follows 1.0.3. */
export function nextVersion(last?: string): string {
  if (!last?.trim()) return "1.0";
  const parts = last.trim().match(/^(.*?)(\d+)$/);
  return parts ? `${parts[1]}${Number(parts[2]) + 1}` : `${last.trim()}.1`;
}
