import type {
  DatasetRow,
  ExperimentSpec,
  Run,
  RunResult,
} from "@/api/playground";
import { missingInputs } from "./examples";

function countWords(count: number, one: string) {
  return `${count.toLocaleString()} ${one}${count === 1 ? "" : "s"}`;
}

export interface Cell {
  result: RunResult;
  /** 0 to 1, or nothing when it was not scored. */
  score?: number;
  good?: boolean;
  /** Why it was scored so, or what went wrong. */
  words: string;
  failed: boolean;
  /** Inputs the example lacks, when that is what went wrong. */
  missing: string[];
}

export interface Column {
  id: string;
  letter: string;
  promptVersionId: string;
  model: string;
  template: string;
  /** Answers that were scored, and how many of them were good. */
  scored: number;
  good: number;
  mean: number;
}

export interface Comparison {
  columns: Column[];
  lines: { row: DatasetRow; cells: (Cell | undefined)[] }[];
  /** The one version that did better than every other. */
  best?: Column;
  answers: number;
  expected: number;
}

const mean = (values: number[]) =>
  values.reduce((sum, value) => sum + value, 0) / (values.length || 1);

export const isActiveRun = (run?: Pick<Run, "status">) =>
  run?.status === "pending" || run?.status === "running";

/** Latency comes in nanoseconds. */
export function answerTime(nanoseconds?: number): string {
  if (!nanoseconds) return "";
  const seconds = nanoseconds / 1e9;
  return seconds < 10 ? `${seconds.toFixed(1)} s` : `${Math.round(seconds)} s`;
}

/** The backend wraps a cause in the steps it happened in. */
export function plainError(error: string): string {
  const cause = error
    .replace(/^(all \d+ rows failed; first error: )/, "")
    .replace(/^(provider execute|evaluate run|render template): /, "")
    .trim();
  if (/unbound placeholders/.test(cause))
    return "The prompt expects something this example does not have.";
  return cause.charAt(0).toUpperCase() + cause.slice(1);
}

const sentence = (text: string) => {
  const clean = text.trim().replace(/\.$/, "");
  return clean.charAt(0).toUpperCase() + clean.slice(1);
};

function cellOf(result: RunResult, template: string, row: DatasetRow): Cell {
  if (result.error) {
    const missing = /unbound placeholders/.test(result.error)
      ? missingInputs(template, row)
      : [];
    return {
      result,
      failed: true,
      missing,
      words: missing.length
        ? `This example has no ${missing.map((name) => `“${name}”`).join(" and no ")}, so the prompt cannot be filled.`
        : plainError(result.error),
    };
  }
  const scores = Object.values(result.scores ?? {});
  const score = scores.length ? mean(scores) : undefined;
  return {
    result,
    failed: false,
    missing: [],
    score,
    good: score === undefined ? undefined : score >= 0.5,
    words: result.reason
      ? sentence(result.reason)
      : score === undefined
        ? ""
        : score >= 0.5
          ? "Good"
          : "Not good",
  };
}

const letters = "ABCDEFGHIJKLMNOPQRSTUVWXYZ";

/**
 * One line per example, one column per version. The plan of the run says what
 * was really asked, even when the examples have changed since.
 */
export function compare(
  spec: ExperimentSpec,
  run: Run | undefined,
  results: RunResult[],
  examples: DatasetRow[] = [],
  templates: ReadonlyMap<string, string> = new Map(),
): Comparison {
  const planned = run?.plan?.shards ?? [];
  const rows = new Map<string, DatasetRow>();
  for (const row of planned.length
    ? planned.flatMap((shard) => (shard.rows ?? []) as DatasetRow[])
    : examples)
    rows.set(row.id, row);
  for (const result of results)
    if (!rows.has(result.rowId))
      rows.set(result.rowId, {
        id: result.rowId,
        inputs: {},
        expected: result.expected,
      });

  const ran = new Map(
    planned
      .flatMap((shard) => shard.variants ?? [])
      .map((variant) => [variant.id, variant]),
  );
  const byKey = new Map(
    results.map((result) => [`${result.rowId}\n${result.variantId}`, result]),
  );
  const templateOf = (id: string, versionId: string) =>
    ran.get(id)?.promptTemplate || templates.get(versionId) || "";

  const variants = spec.variants ?? [];
  const lines = [...rows.values()].map((row) => ({
    row,
    cells: variants.map((variant) => {
      const result = byKey.get(`${row.id}\n${variant.id}`);
      return (
        result &&
        cellOf(result, templateOf(variant.id, variant.promptVersionId), row)
      );
    }),
  }));
  const columns = variants.map((variant, index): Column => {
    const cells = lines.flatMap((line) => line.cells[index] ?? []);
    const scored = cells.filter((cell) => cell.score !== undefined);
    return {
      id: variant.id,
      letter: letters[index] ?? String(index + 1),
      promptVersionId: variant.promptVersionId,
      model: variant.model,
      template: templateOf(variant.id, variant.promptVersionId),
      scored: scored.length,
      good: scored.filter((cell) => cell.good).length,
      mean: mean(scored.map((cell) => cell.score ?? 0)),
    };
  });
  // A version that failed on examples the others answered has not won.
  const ranked = columns
    .filter((column) => column.scored > 0)
    .map((column) => ({
      column,
      total: column.mean * column.scored,
    }))
    .sort((a, b) => b.total - a.total);
  const clear =
    ranked.length === columns.length &&
    columns.length > 1 &&
    ranked[0].total - ranked[1].total > 1e-9;
  return {
    columns,
    lines,
    best: clear && !isActiveRun(run) ? ranked[0].column : undefined,
    answers: results.length,
    expected: rows.size * variants.length,
  };
}

/** What the comparison shows, in one line. */
export function headline(result: Comparison, run?: Run): string {
  const { columns, best, answers, expected } = result;
  if (isActiveRun(run))
    return answers
      ? `${answers} of ${countWords(expected, "answer")} so far`
      : "Waiting for the first answer";
  if (!answers) return "No answers came back";
  if (best) return `Version ${best.letter} does better`;
  const scored = columns.filter((column) => column.scored);
  if (columns.length === 1)
    return scored.length
      ? `${columns[0].good} of ${countWords(columns[0].scored, "answer")} ${columns[0].good === 1 ? "is" : "are"} good`
      : countWords(answers, "answer");
  return scored.length === columns.length
    ? columns.length === 2
      ? "Both versions do equally well"
      : "No version stands out"
    : `${columns.length} versions side by side`;
}
