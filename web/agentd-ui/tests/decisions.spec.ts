import { describe, expect, it } from "vitest";
import {
  buildDecisionPayload,
  decisionExamples,
  decisionJSON,
  normalizeDecisionAnswers,
  type DecisionDraft,
} from "@/lib/decisions";

function draft(
  protocol: DecisionDraft["protocol"] = "systemone",
): DecisionDraft {
  return {
    protocol,
    model: "test-model",
    state: "The order is damaged.",
    media: [],
    questions: decisionExamples[0].questions.map((q, i) => ({
      ...q,
      id: String(i),
      options: q.options.map((o) => ({ ...o })),
    })),
  };
}
describe("decision protocol adapters", () => {
  it("builds System One keyed questions with noul and score criteria", () => {
    const result = buildDecisionPayload(draft());
    expect(result).toMatchObject({
      state: "The order is damaged.",
      questions: {
        route: {
          type: "choice",
          criteria: { returns: "Refunds, replacements and damaged deliveries" },
        },
        has_receipt: { type: "noul" },
        urgency: {
          type: "score",
          criteria: [
            "Routine: No time pressure",
            "Soon: Needs attention soon",
            "Today: Needs attention today",
          ],
        },
      },
    });
    expect(result).not.toHaveProperty("input");
  });
  it("builds documented OpenAI choices, predicates and ordered levels", () => {
    const result = buildDecisionPayload(draft("openai"));
    expect(result).toMatchObject({
      input: "The order is damaged.",
      questions: [
        {
          name: "route",
          type: "choice",
          choices: [
            {
              value: "returns",
              description: "Refunds, replacements and damaged deliveries",
            },
            { value: "billing", description: "Payments, invoices and charges" },
            { value: "technical", description: "Product setup and faults" },
          ],
        },
        { name: "has_receipt", type: "predicate" },
        {
          name: "urgency",
          type: "score",
          levels: [
            { label: "Routine", description: "No time pressure" },
            { label: "Soon", description: "Needs attention soon" },
            { label: "Today", description: "Needs attention today" },
          ],
        },
      ],
    });
    expect(result).not.toHaveProperty("state");
  });
  it("translates images and rejects unsupported combinations", () => {
    const d = draft("openai");
    d.media = [
      {
        id: "1",
        name: "photo",
        type: "image",
        data: "data:image/png;base64,AAAA",
      },
    ];
    expect(buildDecisionPayload(d).input).toEqual([
      {
        role: "user",
        content: [
          { type: "input_text", text: d.state },
          { type: "input_image", image_url: d.media[0].data },
        ],
      },
    ]);
    d.media.push({
      id: "2",
      name: "clip",
      type: "video",
      data: "data:video/mp4;base64,AAAA",
    });
    expect(() => buildDecisionPayload(d)).toThrow("not video");
    d.protocol = "systemone";
    expect(() => buildDecisionPayload(d)).toThrow("separate requests");
    d.media.shift();
    expect(buildDecisionPayload(d).videos).toEqual([d.media[0].data]);
  });
  it("rejects duplicate names, missing instructions, and invalid options", () => {
    const d = draft();
    d.questions[1].name = d.questions[0].name;
    expect(() => buildDecisionPayload(d)).toThrow("unique name");
    d.questions[1].name = "unique";
    d.questions[0].instructions = "";
    expect(() => buildDecisionPayload(d)).toThrow("instructions");
    d.questions[0].instructions = "Choose";
    d.questions[0].options[1].value = "returns";
    expect(() => buildDecisionPayload(d)).toThrow("unique, nonempty");
  });
});
describe("decision output inspection", () => {
  it("normalizes System One answers including per-question failures", () => {
    expect(
      normalizeDecisionAnswers({
        answers: {
          route: {
            type: "choice",
            choice: "returns",
            probabilities: { returns: 0.9, billing: 0.1 },
          },
          receipt: { type: "noul", noul: 0.8 },
          failed: {
            type: "score",
            error: "max_length_exceeded",
            message: "Too long",
          },
        },
      }),
    ).toMatchObject([
      {
        name: "route",
        value: "returns",
        probabilities: [
          { label: "returns", probability: 0.9 },
          { label: "billing", probability: 0.1 },
        ],
      },
      { name: "receipt", value: "80.0% true" },
      { name: "failed", error: "Too long" },
    ]);
  });
  it("preserves boolean choices, zero scores, null names, and refusals", () => {
    const results = normalizeDecisionAnswers({
      answers: [
        {
          name: null,
          type: "choice",
          choice: false,
          probabilities: [{ value: false, probability: 0.9 }],
        },
        {
          name: "quality",
          type: "score",
          score: 0,
          probabilities: [{ label: "Poor", value: 0, probability: 1 }],
        },
        { name: "safe", type: "refusal" },
      ],
    });
    expect(results[0]).toMatchObject({ name: "Question 1", value: "false" });
    expect(results[1]).toMatchObject({
      value: "0.00",
      probabilities: [{ label: "Poor", probability: 1 }],
    });
    expect(results[2].error).toContain("declined");
    expect(normalizeDecisionAnswers({ error: "Unavailable" })).toEqual([]);
  });
  it("abbreviates base64 only in the visible preview", () => {
    const payload = { images: ["data:image/png;base64,AAAA"] };
    expect(decisionJSON(payload)).toContain("[4 base64 characters]");
    expect(payload.images[0]).toBe("data:image/png;base64,AAAA");
  });
});
