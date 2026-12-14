import { expect, it } from "vitest";
import { ref } from "vue";
import { useChatTranscript } from "@/composables/chat/useChatTranscript";
import { sanitizeDiagram } from "@/utils/sanitize";
import { renderMarkdown } from "@/utils/markdown";

it.each(["html", "markdown"] as const)(
  "sanitizes %s in transcript and secondary panels",
  (mode) => {
    const { renderMarkdownOrHtml } = useChatTranscript({
      activeMessages: ref([]),
      activeSummaryEvent: ref(),
      summarySettingsData: ref(),
      selectedProjectId: ref(""),
      activeSessionId: ref(""),
    });
    const body =
      '<mark>ok</mark><div style="display:flex;background:url(https://tracking.invalid)" onclick="bad()">text</div><form><input></form><style>p{display:none}</style><a href="file:///tmp/example">file</a><img src="https://tracking.invalid/a"><a href="https://example.org/">read</a>';
    const root = document.createElement("div");
    root.innerHTML = renderMarkdownOrHtml(body, mode, renderMarkdown);
    expect(root.querySelector("mark")?.textContent).toBe("ok");
    expect(
      root.querySelector("form,input,style,[style],[onclick],[src],[href^='file:']"),
    ).toBeNull();
    expect(root.querySelector("a[href]")?.getAttribute("href")).toBe(
      "https://example.org/",
    );
  },
);

it("keeps local SVG markers but drops active and remote resources", () => {
  const source =
    '<svg xmlns="http://www.w3.org/2000/svg"><style>body{display:none}</style><foreignObject><div>bad</div></foreignObject><image href="https://example.org/img"/><path marker-end="url(#arrow)" fill="url(https://example.org/paint)" onclick="bad()" d="M1 2 L3 4"/><text>Result</text></svg>';
  const html = sanitizeDiagram(source);
  expect(html).not.toMatch(/https:|onclick|foreignObject|style>|<image/);
  expect(html).toContain("url(#arrow)");
  expect(html).toContain("Result");
});
