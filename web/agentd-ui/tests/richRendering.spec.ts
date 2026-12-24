import { mount } from "@vue/test-utils";
import { describe, expect, it } from "vitest";
import { renderBlocks } from "@/utils/markdown";
import {
  buildMermaidThemeVariables,
  extractMermaidTitle,
  hasRemoteMermaidImage,
} from "@/lib/render/mermaid";
import { prepareSvg } from "@/lib/render/svg";
import {
  buildHtmlPreviewDocument,
  buildInteractiveArtifactDocument,
  extractArtifactTitle,
  extractHtmlLinks,
  HTML_PREVIEW_CSP,
  htmlContainsScript,
  INTERACTIVE_ARTIFACT_CSP,
} from "@/lib/render/htmlPreview";
import HtmlBlock from "@/components/chat/blocks/HtmlBlock.vue";
import ChatArtifactPane from "@/components/chat/ChatArtifactPane.vue";
import ChatResponseText from "@/components/chat/ChatResponseText.vue";
import RichMarkdown from "@/components/chat/RichMarkdown.vue";
import { createPinia, setActivePinia } from "pinia";

describe("renderBlocks", () => {
  it("splits top-level rich fences while keeping prose and reference links intact", () => {
    const text = [
      "See [docs][d].",
      "",
      "```mermaid",
      "flowchart LR",
      "  A --> B",
      "```",
      "",
      "```svg",
      '<svg viewBox="0 0 10 10"><circle cx="5" cy="5" r="4"/></svg>',
      "```",
      "",
      "```html-preview",
      "<div class='card'>Hi</div>",
      "```",
      "",
      "```html",
      "<div>Source</div>",
      "```",
      "",
      "[d]: https://example.org/docs",
    ].join("\n");

    const blocks = renderBlocks(text, { streaming: false });
    const types = blocks.map((b) => b.type);
    expect(types).toEqual([
      "markdown",
      "mermaid",
      "svg",
      "html",
      "html",
    ]);
    expect(blocks[0].type === "markdown" && blocks[0].html).toContain(
      'href="https://example.org/docs"',
    );
    expect(blocks[1].type === "mermaid" && blocks[1].closed).toBe(true);
    expect(blocks[3].type === "html" && blocks[3].preview).toBe(true);
    expect(blocks[4].type === "html" && blocks[4].preview).toBe(false);
  });

  it("keeps fences inside lists and quotes as markdown", () => {
    const text = [
      "- item",
      "  ```mermaid",
      "  flowchart LR",
      "    A --> B",
      "  ```",
      "",
      "> ```svg",
      '> <svg viewBox="0 0 10 10"></svg>',
      "> ```",
    ].join("\n");

    const blocks = renderBlocks(text, { streaming: false });
    expect(blocks.every((b) => b.type === "markdown")).toBe(true);
  });

  it("handles tilde fences, longer fences, unclosed fences, and stable keys", () => {
    const open = "Intro\n\n~~~mermaid\nflowchart LR\n  A --> B";
    const openBlocks = renderBlocks(open, { streaming: true });
    expect(openBlocks.map((b) => b.type)).toEqual(["markdown", "mermaid"]);
    expect(openBlocks[1].type === "mermaid" && openBlocks[1].closed).toBe(
      false,
    );

    const closed = open + "\n  B --> C\n~~~\n";
    const closedBlocks = renderBlocks(closed, { streaming: false });
    expect(closedBlocks.map((b) => b.type)).toEqual(["markdown", "mermaid"]);
    expect(closedBlocks[1].type === "mermaid" && closedBlocks[1].closed).toBe(
      true,
    );
    expect(closedBlocks[1].key).toBe(openBlocks[1].key);
  });
});

describe("mermaid helpers", () => {
  it("builds full cScale and git color scales with rgb() values", () => {
    const vars = buildMermaidThemeVariables();
    expect(vars.cScale0).toMatch(/^rgb\(/);
    expect(vars.cScale11).toMatch(/^rgb\(/);
    expect(vars.cScaleLabel0).toMatch(/^rgb\(/);
    expect(vars.git0).toMatch(/^rgb\(/);
    expect(vars.git7).toMatch(/^rgb\(/);
    expect(vars.gitBranchLabel0).toMatch(/^rgb\(/);
  });

  it("detects remote mermaid images and extracts titles", () => {
    expect(hasRemoteMermaidImage('A@{ img: "https://example.com/a.png" }')).toBe(
      true,
    );
    expect(hasRemoteMermaidImage("flowchart LR\n  A --> B")).toBe(false);
    expect(extractMermaidTitle("accTitle: Architecture\nflowchart LR")).toBe(
      "Architecture",
    );
  });
});

describe("prepareSvg", () => {
  it("preserves style, adds missing xmlns, and computes dimensions across size combinations", () => {
    const vbOnly = prepareSvg(
      '<svg viewBox="0 0 200 100"><style>rect{fill:red}</style><title>Box</title><rect width="200" height="100"/></svg>',
    );
    expect(vbOnly.width).toBe(200);
    expect(vbOnly.height).toBe(100);
    expect(vbOnly.title).toBe("Box");
    expect(vbOnly.svg).toContain('xmlns="http://www.w3.org/2000/svg"');
    expect(vbOnly.svg).toContain("<style>");

    const wAndVb = prepareSvg(
      '<svg viewBox="0 0 200 100" width="400"><rect/></svg>',
    );
    expect(wAndVb.width).toBe(400);
    expect(wAndVb.height).toBe(200);

    const hAndVb = prepareSvg(
      '<svg viewBox="0 0 200 100" height="50"><rect/></svg>',
    );
    expect(hAndVb.width).toBe(100);
    expect(hAndVb.height).toBe(50);

    const whOnly = prepareSvg('<svg width="120" height="80"><rect/></svg>');
    expect(whOnly.width).toBe(120);
    expect(whOnly.height).toBe(80);
    expect(whOnly.svg).toContain('viewBox="0 0 120 80"');
  });

  it("rejects invalid XML, missing size info, and oversize SVGs", () => {
    expect(() => prepareSvg("<svg><broken>")).toThrow();
    expect(() => prepareSvg("<svg><rect/></svg>")).toThrow();
    expect(() =>
      prepareSvg(`<svg viewBox="0 0 1 1">${" ".repeat(500 * 1024)}</svg>`),
    ).toThrow(/500 KB/);
  });
});

describe("htmlPreview helpers", () => {
  it("places CSP first in head for fragments, complete pages, and leading comments", () => {
    const samples = [
      "<div class='x'>Hello</div>",
      "<!DOCTYPE html><html><head><title>T</title></head><body class='hero'><p>Hi</p></body></html>",
      "<!-- comment --><meta http-equiv='Content-Security-Policy' content='default-src *'><div>Ok</div>",
    ];
    for (const sample of samples) {
      const doc = buildHtmlPreviewDocument(sample);
      const headEnd = doc.indexOf("</head>");
      const cspIdx = doc.indexOf(HTML_PREVIEW_CSP);
      expect(cspIdx).toBeGreaterThan(0);
      expect(cspIdx).toBeLessThan(headEnd);
      expect(doc).toContain("rgb(");
      expect(doc).toContain(sample);
    }
  });

  it("detects scripts/handlers and extracts only http(s) links", () => {
    expect(htmlContainsScript("<script>alert(1)</script>")).toBe(true);
    expect(htmlContainsScript('<div onclick="bad()">x</div>')).toBe(true);
    expect(htmlContainsScript("<div>clean</div>")).toBe(false);

    const links = extractHtmlLinks(
      '<a href="https://example.org/a">A</a><a href="javascript:alert(1)">Bad</a><a href="https://example.org/a">Dup</a>',
    );
    expect(links).toEqual([{ href: "https://example.org/a", label: "A" }]);
  });
});

describe("HtmlBlock sandbox invariant", () => {
  it("sets sandbox strictly to allow-same-origin without allow-scripts", () => {
    setActivePinia(createPinia());
    const wrapper = mount(HtmlBlock, {
      props: {
        source: "<div>Preview</div>",
        closed: true,
        preview: true,
      },
    });
    const iframe = wrapper.get("iframe");
    expect(iframe.attributes("sandbox")).toBe("allow-same-origin");
    expect(iframe.attributes("sandbox")).not.toContain("allow-scripts");
  });

  it("renders an interactive artifact card for html-app fences without inline script execution", () => {
    setActivePinia(createPinia());
    const blocks = renderBlocks(
      "```html-app\n<h1>Counter</h1><button id='b'>0</button><script>b.onclick=()=>b.textContent++</script>\n```",
      { streaming: false },
    );
    expect(blocks).toHaveLength(1);
    expect(blocks[0].type).toBe("html");
    if (blocks[0].type === "html") {
      expect(blocks[0].interactive).toBe(true);
    }

    const wrapper = mount(HtmlBlock, {
      props: {
        source: "<h1>Counter</h1><button>0</button>",
        closed: true,
        preview: true,
        interactive: true,
      },
    });
    expect(wrapper.text()).toContain("Counter");
    expect(wrapper.text()).toContain("Open Artifact");
    expect(wrapper.find("iframe").exists()).toBe(false);
  });
});

describe("ChatArtifactPane interactive sandbox", () => {
  it("runs with allow-scripts WITHOUT allow-same-origin, embeds strict CSP, and supports Stop/Code", async () => {
    setActivePinia(createPinia());
    const doc = buildInteractiveArtifactDocument(
      "<title>Calc</title><button id='go'>Go</button><script>console.log(1)</script>",
    );
    expect(doc).toContain(INTERACTIVE_ARTIFACT_CSP);
    expect(extractArtifactTitle("<title>Calc</title>")).toBe("Calc");

    const wrapper = mount(ChatArtifactPane, {
      props: {
        artifact: {
          id: "calc-1",
          title: "Calc",
          source: "<title>Calc</title><button id='go'>Go</button>",
        },
      },
    });
    const iframe = wrapper.get("iframe");
    const sandbox = iframe.attributes("sandbox") || "";
    expect(sandbox).toContain("allow-scripts");
    expect(sandbox).not.toContain("allow-same-origin");

    // Stop tears down the iframe immediately
    await wrapper.get('button[title="Stop running scripts"]').trigger("click");
    expect(wrapper.find("iframe").exists()).toBe(false);
    expect(wrapper.text()).toContain("Interactive artifact stopped");

    // Switch to Code view
    await wrapper
      .findAll("button")
      .find((b) => b.text() === "Code")!
      .trigger("click");
    expect(wrapper.find("pre code").text()).toContain("<title>Calc</title>");
  });
});

describe("RichMarkdown", () => {
  it("renders markdown and rich blocks for non-chat screens", () => {
    setActivePinia(createPinia());
    const wrapper = mount(RichMarkdown, {
      props: {
        source:
          "Summary:\n\n```html-preview\n<div>Card</div>\n```\n\n```html-app\n<h1>Widget</h1>\n```",
      },
    });
    expect(wrapper.text()).toContain("Summary:");
    expect(wrapper.find("iframe").exists()).toBe(true);
    expect(wrapper.text()).toContain("Open Artifact");
  });
});

describe("ChatResponseText block mode", () => {
  it("keeps a single root element and falls back to render() in rawHtml mode", () => {
    setActivePinia(createPinia());
    const wrapper = mount(ChatResponseText, {
      props: {
        text: "Hello\n\n```html-preview\n<div>Hi</div>\n```",
        streaming: false,
        immediate: true,
        render: (text: string) => `<p data-raw="true">${text}</p>`,
        renderBlocks: (text: string, streaming: boolean) =>
          renderBlocks(text, { streaming }),
        rawHtml: false,
      },
    });
    expect(wrapper.findAll(".chat-markdown").length).toBe(1);
    expect(wrapper.find("iframe").exists()).toBe(true);

    const rawWrapper = mount(ChatResponseText, {
      props: {
        text: "<div>Raw</div>",
        streaming: false,
        immediate: true,
        render: (text: string) => `<p data-raw="true">${text}</p>`,
        renderBlocks: (text: string, streaming: boolean) =>
          renderBlocks(text, { streaming }),
        rawHtml: true,
      },
    });
    expect(rawWrapper.find('[data-raw="true"]').exists()).toBe(true);
    expect(rawWrapper.find("iframe").exists()).toBe(false);
  });
});
