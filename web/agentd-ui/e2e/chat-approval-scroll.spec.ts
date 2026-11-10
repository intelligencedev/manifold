import { readFileSync } from "node:fs";
import { expect, test } from "@playwright/test";

const chatCSS = readFileSync(
  new URL("../src/components/chat/chat.css", import.meta.url),
  "utf8",
);

// Exercise actual browser layout: jsdom cannot detect clipped flex children.
for (const height of [800, 400]) {
  test(`long approval remains scrollable in a ${height}px pane`, async ({ page }) => {
    await page.setViewportSize({ width: 640, height });
    await page.setContent(`
      <style>
        * { box-sizing: border-box; }
        body { margin: 0; }
        .chat-pane { display: flex; flex-direction: column; overflow: hidden; }
        .transcript { flex: 1; min-height: 0; overflow: auto; }
        .composer { flex: 0 0 60px; }
        ${chatCSS}
      </style>
      <main class="chat-pane" style="height: ${height}px">
        <header style="flex: 0 0 40px">Chat</header>
        <div class="transcript">Transcript</div>
        <section class="chat-content-column approval-dock" role="alertdialog">
          <header class="approval-dock-header">Approval required</header>
          <p class="approval-dock-question"></p>
          <form class="approval-dock-form">
            <div class="approval-dock-choices">
              <label class="approval-dock-choice">
                <input type="radio" name="approval">Approve once
              </label>
            </div>
            <div class="approval-dock-actions">
              <button type="button" class="approval-dock-submit">Continue</button>
            </div>
          </form>
        </section>
        <footer class="composer">Composer</footer>
      </main>
    `);
    await page.locator(".approval-dock-question").evaluate((element) => {
      element.textContent = `Approve file_write: ${"const example = 'payload'; ".repeat(2000)}`;
    });

    const dock = page.locator(".approval-dock");
    expect(await dock.evaluate((el) => el.scrollHeight > el.clientHeight)).toBe(true);
    expect((await dock.boundingBox())!.height).toBeLessThanOrEqual(height / 2);

    // A wheel scroll must work, not just programmatic scrollIntoView.
    await dock.hover();
    await page.mouse.wheel(0, 500);
    await expect.poll(() => dock.evaluate((el) => el.scrollTop)).toBeGreaterThan(0);
    await dock.evaluate((el) => { el.scrollTop = el.scrollHeight; });
    await expect(page.locator(".approval-dock-submit")).toBeInViewport();
    await page.locator(".approval-dock-submit").click();
    await expect(page.locator(".composer")).toBeInViewport();
  });
}
