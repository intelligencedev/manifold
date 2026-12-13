import test from "node:test";
import assert from "node:assert/strict";
import {
  parseInvitation,
  allowedSite,
  wideScope,
} from "../connected/protocol.js";

test("only complete desktop invitations with a valid port are accepted", () => {
  const key = "a".repeat(43);
  assert.deepEqual(parseInvitation("12345." + key), { port: "12345", key });
  for (const input of [
    "0." + key,
    "65536." + key,
    "123." + key + "x",
    "123." + key.slice(1),
    "https://shop.test/",
  ])
    assert.equal(parseInvitation(input), null);
});

test("denial keeps pairing unavailable, a subsequent click grants only the selected origin", async (t) => {
  const elements = new Map();
  const calls = [];
  let approved = false;
  globalThis.document = {
    querySelector(selector) {
      if (!elements.has(selector))
        elements.set(selector, { hidden: true, value: "" });
      return elements.get(selector);
    },
  };
  globalThis.chrome = {
    tabs: {
      query: async () => [
        { id: 17, url: "https://shop.test/signin?private=true" },
      ],
    },
    permissions: {
      contains: async () => approved,
      request: async ({ origins }) => {
        calls.push(origins);
        return approved;
      },
    },
    runtime: {
      sendMessage: async (m) => {
        calls.push(m.type);
        return {};
      },
    },
  };
  t.after(() => {
    delete globalThis.chrome;
    delete globalThis.document;
  });
  await import("../connected/popup.js");
  const grant = elements.get("#grant"),
    form = elements.get("form");
  assert.equal(form.hidden, true);
  assert.equal(grant.hidden, false);
  await grant.onclick();
  assert.match(elements.get("#status").textContent, /hasn’t granted/);
  assert.equal(form.hidden, true);
  assert.equal(grant.disabled, false);
  approved = true;
  await grant.onclick();
  assert.equal(form.hidden, false);
  assert.equal(grant.hidden, true);
  assert.deepEqual(calls, [
    "status",
    ["https://shop.test/*"],
    ["https://shop.test/*"],
  ]);
});

test("wide grants restrict origins and exclude subdomains", () => {
  for (const url of [
    "http://example.org",
    "https://10.1.2.3",
    "https://127.1",
    "https://[::1]",
    "https://localhost",
    "https://router.local",
    "https://printer",
    "file:///tmp/test",
    "chrome://settings",
    "https://user@site.org",
    "https://site.org:8000",
    "https://mail.bank.example",
    "https://bank.example",
  ]) {
    assert.equal(allowedSite(wideScope, url, ["bank.example"]), "", url);
  }
  assert.equal(
    allowedSite(wideScope, "https://notbank.example/a", ["bank.example"]),
    "https://notbank.example",
  );
  assert.equal(allowedSite("https://shop.test", "https://news.test/"), "");
});
