import test from "node:test";
import assert from "node:assert/strict";
import {
  parseInvitation,
  allowedSite,
  wideScope,
  siteFor,
  localSite,
  grantPattern,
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

test("a local address is one chosen site and never part of the wide scope", () => {
  assert.equal(
    siteFor("http://127.0.0.1:3000/templates"),
    "http://127.0.0.1:3000",
  );
  assert.equal(siteFor("http://localhost:8080/"), "http://localhost:8080");
  for (const url of [
    "http://192.168.1.20:3000/",
    "http://127.0.0.2:3000/",
    "http://example.org/",
    "http://user@127.0.0.1:3000/",
    "https://localhost/",
    "http://[::1]:3000/",
    "http://localhost.example.org/",
  ]) {
    assert.equal(siteFor(url), "", url);
    assert.equal(localSite(url), "", url);
  }
  const site = "http://127.0.0.1:3000";
  assert.equal(allowedSite(site, "http://127.0.0.1:3000/a?b"), site);
  assert.equal(allowedSite(site, "http://127.0.0.1:3001/"), "");
  assert.equal(allowedSite(site, "http://localhost:3000/"), "");
  assert.equal(allowedSite(wideScope, "http://127.0.0.1:3000/"), "");
  assert.equal(allowedSite(wideScope, "http://localhost:3000/"), "");
  assert.equal(allowedSite("https://shop.test", "http://127.0.0.1:3000/"), "");
});

test("host access is requested without the port", () => {
  assert.equal(grantPattern("http://127.0.0.1:3000"), "http://127.0.0.1/*");
  assert.equal(grantPattern("http://localhost:8080"), "http://localhost/*");
  assert.equal(grantPattern("https://shop.test"), "https://shop.test/*");
  assert.equal(grantPattern(wideScope), "https://*/*");
});

test("a local page is offered as this site only, with host access for that host", async (t) => {
  const elements = new Map([["#mode", { hidden: true, value: "wide" }]]);
  const calls = [];
  globalThis.document = {
    querySelector(selector) {
      if (!elements.has(selector))
        elements.set(selector, { hidden: true, value: "" });
      return elements.get(selector);
    },
  };
  globalThis.chrome = {
    tabs: {
      query: async () => [{ id: 3, url: "http://127.0.0.1:3000/templates" }],
    },
    permissions: {
      contains: async () => false,
      request: async ({ origins }) => {
        calls.push(origins);
        return true;
      },
    },
    runtime: { sendMessage: async () => ({}) },
  };
  t.after(() => {
    delete globalThis.chrome;
    delete globalThis.document;
  });
  await import("../connected/popup.js?local");
  assert.equal(elements.get("#mode").value, "single");
  assert.equal(elements.get("#site").textContent, "http://127.0.0.1:3000");
  await elements.get("#grant").onclick();
  assert.deepEqual(calls, [["http://127.0.0.1/*"]]);
});
