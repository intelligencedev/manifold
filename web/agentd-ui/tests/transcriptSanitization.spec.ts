import { expect, it } from "vitest";
import { ref } from "vue";
import { useChatTranscript } from "@/composables/chat/useChatTranscript";
import { sanitizeProse } from "@/utils/sanitize";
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

it("allows only the active chat project images and rejects unsafe or foreign paths", () => {
  const allowed = sanitizeProse(
    '<img src="/api/projects/proj%201/files?path=charts%2Fresult.png" alt="Chart">',
    { projectId: "proj 1" },
  );
  expect(allowed).toContain('src="/api/projects/proj%201/files?path=charts%2Fresult.png"');

  const cases = [
    '<img src="/api/projects/other/files?path=a.png">',
    '<img src="/api/projects/proj%201/files?path=a.png&extra=1">',
    '<img src="/api/projects/proj%201/files?path=../secret.png">',
    '<img src="/api/projects/proj%201/files?path=%2e%2e/secret.png">',
    '<img src="/api/projects/proj%201/files?path=notes.txt">',
    '<img src="/api/other/files?path=a.png">',
    '<img src="https://tracking.invalid/a.png">',
    '<img src="javascript:alert(1)">',
  ];
  for (const html of cases) {
    const out = sanitizeProse(html, { projectId: "proj 1" });
    expect(out).not.toContain("src=");
  }

  const noProject = sanitizeProse(
    '<img src="/api/projects/proj%201/files?path=a.png">',
  );
  expect(noProject).not.toContain("src=");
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
