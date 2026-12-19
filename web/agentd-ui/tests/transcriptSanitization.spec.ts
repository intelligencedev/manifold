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
      root.querySelector(
        "form,input,style,[style],[onclick],[src],[href^='file:']",
      ),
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

it.each(["html", "markdown"] as const)(
  "draws inline SVG in a %s reply without active or remote content",
  (mode) => {
    const { renderMarkdownOrHtml } = useChatTranscript({
      activeMessages: ref([]),
      activeSummaryEvent: ref(),
      summarySettingsData: ref(),
      selectedProjectId: ref(""),
      activeSessionId: ref(""),
    });
    const body =
      '<div style="padding:24px;background:#070b12"><svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 200 200" role="img" aria-label="Red box"><title>Box</title><defs><linearGradient id="g"><stop offset="0" stop-color="#f00"/></linearGradient></defs><style>rect{display:none}</style><script>bad()</script><foreignObject><div>bad</div></foreignObject><image href="https://tracking.invalid/a"/><use xlink:href="https://tracking.invalid/b#x"/><rect x="20" y="20" width="160" height="160" fill="url(#g)" stroke="url(https://tracking.invalid/paint)" onclick="bad()"><animate attributeName="href" to="javascript:bad()"/></rect><a href="javascript:bad()"><text x="10" y="10">Label</text></a></svg></div>';
    const root = document.createElement("div");
    root.innerHTML = renderMarkdownOrHtml(body, mode, renderMarkdown);
    const svg = root.querySelector("svg");
    expect(svg?.getAttribute("viewBox")).toBe("0 0 200 200");
    expect(svg?.querySelector("rect")?.getAttribute("fill")).toBe("url(#g)");
    expect(svg?.querySelector("linearGradient stop")).not.toBeNull();
    expect(svg?.textContent).toContain("Label");
    expect(
      root.querySelector(
        "style,script,foreignObject,image,use,animate,[onclick],[stroke],[style],[href]",
      ),
    ).toBeNull();
    expect(root.innerHTML).not.toMatch(/tracking\.invalid|javascript:/);
  },
);
