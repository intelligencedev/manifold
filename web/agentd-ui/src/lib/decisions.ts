import type { DecisionProtocol } from "@/api/decisions";

export type QuestionKind = "choice" | "predicate" | "score";
export interface DecisionQuestion {
  id: string;
  name: string;
  type: QuestionKind;
  instructions: string;
  options: { value: string; description: string }[];
}
export interface DecisionMedia {
  id: string;
  name: string;
  type: "image" | "video";
  data: string;
}
export interface DecisionDraft {
  protocol: DecisionProtocol;
  model: string;
  state: string;
  questions: DecisionQuestion[];
  media: DecisionMedia[];
}

export function newQuestion(type: QuestionKind = "choice"): DecisionQuestion {
  return {
    id: crypto.randomUUID(),
    name: "",
    type,
    instructions: "",
    options: [
      { value: type === "score" ? "Low" : "option_a", description: "" },
      { value: type === "score" ? "High" : "option_b", description: "" },
    ],
  };
}

export const decisionExamples = [
  {
    id: "routing",
    label: "Route a request",
    state:
      "The order arrived damaged yesterday. The customer has a receipt and asks for a replacement today.",
    questions: [
      {
        name: "route",
        type: "choice",
        instructions: "Which team should handle this request?",
        options: [
          {
            value: "returns",
            description: "Refunds, replacements and damaged deliveries",
          },
          { value: "billing", description: "Payments, invoices and charges" },
          { value: "technical", description: "Product setup and faults" },
        ],
      },
      {
        name: "has_receipt",
        type: "predicate",
        instructions: "Does the customer have a receipt?",
        options: [],
      },
      {
        name: "urgency",
        type: "score",
        instructions: "How urgent is this request?",
        options: [
          { value: "Routine", description: "No time pressure" },
          { value: "Soon", description: "Needs attention soon" },
          { value: "Today", description: "Needs attention today" },
        ],
      },
    ],
  },
  {
    id: "tools",
    label: "Select a tool",
    state:
      "Find the latest invoice from Acme in my project files and calculate the total tax across its line items.",
    questions: [
      {
        name: "tool",
        type: "choice",
        instructions: "Which tool should an agent use first?",
        options: [
          {
            value: "file_search",
            description: "Find and read files in a project",
          },
          { value: "web_search", description: "Search public internet pages" },
          {
            value: "calculator",
            description: "Calculate from values already known",
          },
        ],
      },
      {
        name: "needs_multiple_steps",
        type: "predicate",
        instructions: "Does completing the request require more than one step?",
        options: [],
      },
    ],
  },
  {
    id: "review",
    label: "Check an answer",
    state: "Question: What is 12 × 8?\nAssistant answer: 12 × 8 = 96.",
    questions: [
      {
        name: "correct",
        type: "predicate",
        instructions: "Is the assistant's answer correct?",
        options: [],
      },
      {
        name: "quality",
        type: "score",
        instructions: "Rate how well the answer addresses the question.",
        options: [
          { value: "Poor", description: "Wrong or unrelated" },
          { value: "Partial", description: "Partially answers the question" },
          { value: "Complete", description: "Correct and sufficient" },
        ],
      },
    ],
  },
] satisfies {
  id: string;
  label: string;
  state: string;
  questions: Omit<DecisionQuestion, "id">[];
}[];

export function buildDecisionPayload(
  draft: DecisionDraft,
): Record<string, unknown> {
  if (!draft.model.trim()) throw new Error("Enter a model name.");
  if (!draft.state.trim() && !draft.media.length)
    throw new Error("Add input text or an attachment.");
  if (!draft.questions.length || draft.questions.length > 64)
    throw new Error("Add between 1 and 64 questions.");
  const names = new Set<string>();
  for (const q of draft.questions) {
    const name = q.name.trim();
    if (!name || names.has(name))
      throw new Error("Give each question a unique name.");
    names.add(name);
    if (!q.instructions.trim())
      throw new Error(`Add instructions for ${name}.`);
    if (q.type !== "predicate") {
      if (q.options.length < 2 || q.options.length > 255)
        throw new Error(`${name} needs 2–255 options or levels.`);
      const values = q.options.map((o) => o.value.trim());
      if (values.some((v) => !v) || new Set(values).size !== values.length)
        throw new Error(`${name} needs unique, nonempty option names.`);
    }
  }
  const images = draft.media
    .filter((m) => m.type === "image")
    .map((m) => m.data);
  const videos = draft.media
    .filter((m) => m.type === "video")
    .map((m) => m.data);
  if (draft.protocol === "openai") {
    if (videos.length)
      throw new Error(
        "OpenAI Decisions accepts images and text, not video. Remove the video attachment.",
      );
    return {
      model: draft.model.trim(),
      input: images.length
        ? [
            {
              role: "user",
              content: [
                { type: "input_text", text: draft.state },
                ...images.map((image_url) => ({
                  type: "input_image",
                  image_url,
                })),
              ],
            },
          ]
        : draft.state,
      questions: draft.questions.map((q) => ({
        name: q.name.trim(),
        type: q.type,
        instructions: q.instructions,
        ...(q.type === "choice"
          ? {
              choices: q.options.map((o) => ({
                value: o.value.trim(),
                description: o.description,
              })),
            }
          : {}),
        ...(q.type === "score"
          ? {
              levels: q.options.map((o) => ({
                label: o.value.trim(),
                description: o.description,
              })),
            }
          : {}),
      })),
    };
  }
  if (images.length && videos.length)
    throw new Error(
      "Send images and videos in separate requests to the local Core ML host.",
    );
  return {
    model: draft.model.trim(),
    state: draft.state,
    questions: Object.fromEntries(
      draft.questions.map((q) => [
        q.name.trim(),
        {
          type: q.type === "predicate" ? "noul" : q.type,
          instructions: q.instructions,
          ...(q.type === "choice"
            ? {
                criteria: Object.fromEntries(
                  q.options.map((o) => [o.value.trim(), o.description || null]),
                ),
              }
            : {}),
          ...(q.type === "score"
            ? {
                criteria: q.options.map((o) =>
                  o.description ? `${o.value}: ${o.description}` : o.value,
                ),
              }
            : {}),
        },
      ]),
    ),
    ...(images.length ? { images } : {}),
    ...(videos.length ? { videos } : {}),
  };
}

export function record(value: unknown): Record<string, unknown> {
  return value !== null && typeof value === "object" && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {};
}
export interface DecisionAnswer {
  name: string;
  type: string;
  value: string;
  probability?: number;
  confidence?: number;
  error?: string;
  probabilities: { label: string; probability: number }[];
}
const numeric = (value: unknown): number | undefined =>
  typeof value === "number" && Number.isFinite(value) ? value : undefined;

export function normalizeDecisionAnswers(body: unknown): DecisionAnswer[] {
  const answers = record(body).answers;
  const entries: [string, unknown][] = Array.isArray(answers)
    ? answers.map((a, i) => [String(record(a).name ?? `Question ${i + 1}`), a])
    : Object.entries(record(answers));
  return entries.map(([name, raw]) => {
    const a = record(raw);
    const type = String(a.type ?? "unknown");
    const probability = numeric(a.probability ?? a.noul);
    const probabilities = Array.isArray(a.probabilities)
      ? a.probabilities.map((p) => ({
          label: String(record(p).label ?? record(p).value),
          probability: numeric(record(p).probability) ?? 0,
        }))
      : Object.entries(record(a.probabilities)).map(([label, p]) => ({
          label: String(record(a.legend)[label] ?? label),
          probability: numeric(p) ?? 0,
        }));
    return {
      name,
      type,
      probability,
      confidence: numeric(a.confidence),
      value:
        a.choice !== undefined
          ? String(a.choice)
          : numeric(a.score) !== undefined
            ? Number(a.score).toFixed(2)
            : probability !== undefined
              ? `${(probability * 100).toFixed(1)}% true`
              : "No answer",
      error:
        type === "refusal"
          ? "The model declined to answer this question."
          : a.error
            ? String(a.message ?? a.error)
            : undefined,
      probabilities:
        probability !== undefined
          ? [
              { label: "False", probability: 1 - probability },
              { label: "True", probability },
            ]
          : probabilities,
    };
  });
}

// Keep uploaded base64 out of the rendered preview, while the sent payload stays exact.
export function decisionJSON(value: unknown): string {
  return (
    JSON.stringify(
      value,
      (_key, v: unknown) =>
        typeof v === "string" && /^data:.*;base64,/.test(v)
          ? `${v.slice(0, v.indexOf(",") + 1)}[${v.length - v.indexOf(",") - 1} base64 characters]`
          : v,
      2,
    ) ?? ""
  );
}
