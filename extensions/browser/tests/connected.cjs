// Opt-in integration fixture. Launch a new headless Chrome for Testing profile
// with no user data. Only the disposable copy pre-grants the fixture site.
const {
  chromium,
} = require("../../../web/agentd-ui/node_modules/@playwright/test");
const fs = require("node:fs"),
  path = require("node:path"),
  assert = require("node:assert/strict");
const wide = process.env.MANIFOLD_WIDE_TEST === "1";
const [binary, dir, addr, spki] = process.argv.slice(2);

const wait = (ms) => new Promise((r) => setTimeout(r, ms));
async function signal(name) {
  for (let i = 0; i < 280; i++) {
    if (fs.existsSync(path.join(dir, name))) return;
    await wait(75);
  }
  throw Error("timed out waiting for " + name);
}
async function run(invitation) {
  const fresh = !invitation;
  const ext = path.join(dir, fresh ? "first-extension" : "extension");
  const profileName = fresh ? "first-profile" : "profile";

  fs.cpSync(process.env.MANIFOLD_TEST_EXTENSION || path.join(__dirname, "../connected"), ext, { recursive: true });
  if (!fresh) {
    const file = path.join(ext, "manifest.json");
    const manifest = JSON.parse(fs.readFileSync(file));
    manifest.host_permissions = [wide ? "https://*/*" : "https://shop.test/*"];
    fs.writeFileSync(file, JSON.stringify(manifest));
  }
  // No focus emulation. Playwright's default forces background tabs visible.
  const profile = path.join(dir, profileName);
  const proc = require("node:child_process").spawn(
    binary,
    [
      "--user-data-dir=" + profile,
      "--remote-debugging-port=0",
      "--remote-debugging-pipe",
      "--enable-unsafe-extension-debugging",
      "--use-mock-keychain",
      "--password-store=basic",
      "--disable-features=DialMediaRouteProvider,MediaRouter",
      "--no-first-run",
      "--no-default-browser-check",
      "--headless=new",
      "--no-proxy-server",
      "--disable-background-networking",
      "--host-resolver-rules=MAP shop.test " +
        addr +
        ", MAP news.test " +
        addr +
        ", MAP * ~NOTFOUND, EXCLUDE 127.0.0.1",
      "--ignore-certificate-errors-spki-list=" + spki,
      "--disable-extensions-except=" + ext,
      "--load-extension=" + ext,
      "about:blank",
    ],
    { stdio: ["ignore", "ignore", "ignore", "pipe", "pipe"] },
  );
  const exited = new Promise((resolve) => proc.once("exit", resolve));
  process.on("SIGTERM", () => {
    proc.kill();
    process.exit(1);
  });
  let browser;
  try {
    await Promise.race([
      signal(profileName + "/DevToolsActivePort"),
      exited.then(() => {
        throw Error("Chrome exited");
      }),
    ]);
    const [port, socket] = fs
      .readFileSync(path.join(profile, "DevToolsActivePort"), "utf8")
      .split("\n");
    browser = await chromium.connectOverCDP("ws://127.0.0.1:" + port + socket, {
      noDefaults: true,
    });
    const context = browser.contexts()[0];
    const predicate = (w) =>
      w.url().endsWith("nhkblffhcjkeehcjgcmojakgeofgjcoi/worker.js");
    const worker =
      context.serviceWorkers().find(predicate) ||
      (await context.waitForEvent("serviceworker", {
        predicate,
        timeout: 10000,
      }));
    assert.equal(
      worker.url(),
      "chrome-extension://nhkblffhcjkeehcjgcmojakgeofgjcoi/worker.js",
    );
    const page = context.pages()[0];
    if (wide) await page.goto("https://news.test/signin");
    await page.goto("https://shop.test/signin", { timeout: 5000 });
    await page.evaluate(() => {
      window.lost = false;
      document.onvisibilitychange = () => {
        if (document.hidden) window.lost = true;
      };
    });

    // Trigger Chrome's real toolbar action. Only the isolated test process
    // enables extension debugging, and this command requires its private pipe.
    const session = await context.newCDPSession(page);
    const tab = (
      await session.send("Target.getTargets", { filter: [{ type: "tab" }] })
    ).targetInfos.find((t) => t.url === page.url());
    assert.ok(tab);
    const id = new URL(worker.url()).hostname;
    // The toolbar command uses a separate pipe from Playwright. Check its
    // response so a rejected action isn't misreported as a missing popup.
    let reply = "";
    let action;
    proc.stdio[4].on("data", (chunk) => {
      if (action) return;
      reply += chunk.toString();
      const end = reply.indexOf("\0");
      if (end !== -1) action = JSON.parse(reply.slice(0, end));
    });
    proc.stdio[3].write(
      JSON.stringify({
        id: 1,
        method: "Extensions.triggerAction",
        params: { id, targetId: tab.targetId },
      }) + "\0",
    );
    let target;
    for (let i = 0; (!target || !action) && i < 80; i++) {
      await wait(50);
      assert.ok(!action?.error, "Chrome rejected the toolbar action");
      target = (await session.send("Target.getTargets")).targetInfos.find(
        (t) => t.url === "chrome-extension://" + id + "/popup.html",
      );
    }
    assert.ok(action, "Chrome did not acknowledge the toolbar action");
    assert.ok(target, "expected a Chrome toolbar popup");
    const popup = new WebSocket(
      "ws://127.0.0.1:" + port + "/devtools/page/" + target.targetId,
    );
    await new Promise((resolve, reject) => {
      popup.onopen = resolve;
      popup.onerror = reject;
    });
    let seq = 0;
    async function evaluate(expression) {
      return new Promise((resolve, reject) => {
        const id = ++seq;
        const timeout = setTimeout(
          () => reject(Error("popup unresponsive")),
          4000,
        );
        popup.onmessage = ({ data }) => {
          const response = JSON.parse(data);
          if (response.id !== id) return;
          clearTimeout(timeout);
          if (response.error || response.result.exceptionDetails)
            reject(Error("popup script failed"));
          else resolve(response.result.result.value);
        };
        popup.send(
          JSON.stringify({
            id,
            method: "Runtime.evaluate",
            params: { expression, userGesture: true, returnByValue: true },
          }),
        );
      });
    }
    async function expectPopup(condition) {
      for (let i = 0; i < 100; i++) {
        if (await evaluate(condition)) return;
        await wait(50);
      }
      throw Error(
        "Popup state: " +
          (await evaluate('document.querySelector("#status").textContent')),
      );
    }
    await expectPopup(
      'document.querySelector("#site")?.textContent==="All HTTPS websites"',
    );
    if (!wide) {
      await evaluate(
        'document.querySelector("#mode").value="single";document.querySelector("#mode").dispatchEvent(new Event("change"))',
      );
      await expectPopup(
        'document.querySelector("#site")?.textContent==="https://shop.test"',
      );
    }
    if (fresh) {
      assert.deepEqual(
        (await worker.evaluate(() => chrome.permissions.getAll())).origins,
        [],
      );
      await expectPopup(
        '!document.querySelector("#grant").hidden && document.querySelector("form").hidden',
      );
      await evaluate('document.querySelector("#grant").click()');
      await expectPopup(
        'document.querySelector("#status").textContent.includes("Approve the Chrome site prompt") && document.querySelector("#grant").disabled && document.querySelector("form").hidden',
      );
      // No simulated user approval. A native permission prompt is pending.
      await wait(350);
      assert.equal(
        await evaluate('document.querySelector("#grant").disabled'),
        true,
      );
      console.log(
        "Fresh profile requested site permission before accepting a key",
      );
      popup.close();
      return;
    }
    await expectPopup('!document.querySelector("form").hidden');
    async function submit(value) {
      await evaluate(
        'document.querySelector("#code").value=' +
          JSON.stringify(value) +
          ';document.querySelector("form button").click()',
      );
      assert.equal(
        await evaluate('document.querySelector("#code").value===""'),
        true,
      );
    }
    await submit("broken");
    await expectPopup(
      'document.querySelector("#status").textContent.includes("complete one-time key")',
    );
    const [hostPort, key] = invitation.split(".");
    await submit(hostPort + "." + (key[0] === "A" ? "B" : "A") + key.slice(1));
    await expectPopup(
      'document.querySelector("#status").textContent.includes("Key verification failed")',
    );
    await submit(invitation);
    await expectPopup(
      'document.querySelector("#status").textContent.startsWith("Connected.")',
    );
    popup.close();
    console.log("Toolbar rejected malformed and incorrect keys, then paired");
    await signal("inspect");
    const state = await worker.evaluate(async () => ({
      groups: await chrome.tabGroups.query({}),
      tabs: (await chrome.tabs.query({})).map((t) => ({
        id: t.id,
        group: t.groupId,
        url: t.url,
        active: t.active,
      })),
    }));
    assert.equal(state.groups.length, 2);
    assert.equal(
      state.tabs.filter((t) => t.group !== -1).length,
      3,
      "only two tabs in A and one in B",
    );
    const find = (p) =>
      state.tabs.find((t) => t.url === "https://shop.test/" + p);
    assert.equal(find("signin").active, true);
    assert.equal(find("signin").group, -1);
    assert.equal(await page.evaluate(() => window.lost), false);
    assert.equal(find("detail").group, find("another").group);
    assert.equal(
      state.groups.find((g) => g.id === find("another").group).title,
      fs.readFileSync(path.join(dir, "inspect"), "utf8"),
    );
    assert.notEqual(find("detail").group, find("inbox").group);
    const detail = context.pages().find((p) => p.url().endsWith("/detail"));
    assert.equal(
      await detail.locator("input").inputValue(),
      wide ? "" : "reviewed",
    );
    console.log(
      "Verified authenticated pages, per-chat groups, edit policy and unchanged active tab:",
      state.groups.map((g) => g.title),
    );
    await worker.evaluate(
      (id) => chrome.tabs.update(id, { active: true }),
      find("inbox").id,
    );
    await worker.evaluate((id) => chrome.tabs.ungroup(id), find("another").id);
    await wait(150);
    fs.writeFileSync(path.join(dir, "checked"), "");
    await signal("finish");
  } finally {
    await browser?.close();
    proc.kill();
    await exited;
  }
}
run()
  .then(() => run(fs.readFileSync(0, "utf8")))
  .catch((e) => {
    console.error(e);
    process.exitCode = 1;
  });
