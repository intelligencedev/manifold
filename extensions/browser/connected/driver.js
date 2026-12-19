import { inspect } from "./page.js";
import { siteFor, wideScope, allowedSite, grantPattern } from "./protocol.js";

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const requireState = (ok) => {
  if (!ok) throw Error("stale");
};
const colors = [
  "blue",
  "green",
  "purple",
  "orange",
  "cyan",
  "pink",
  "yellow",
  "grey",
];

// Physical group membership never grants authority. Only a newly created,
// inactive tab recorded in this live connection can be addressed.
export function driver(api, site, windowId, blocked = []) {
  const allowed = (raw) => allowedSite(site, raw, blocked);
  const pages = new Map(),
    groups = new Map(),
    leases = new Map(),
    listeners = [];
  let closed = false,
    serial = 0;
  function listen(event, fn) {
    event.addListener(fn);
    listeners.push(() => event.removeListener(fn));
  }
  function drop(tabId) {
    for (const [key, l] of leases) if (l.tab === tabId) leases.delete(key);
  }
  listen(api.tabs.onActivated, ({ tabId }) => drop(tabId));
  listen(api.tabs.onRemoved, drop);
  listen(api.tabs.onDetached, drop);
  listen(api.tabs.onReplaced, (_, old) => drop(old));
  listen(api.tabs.onUpdated, (id, info) => {
    for (const [, l] of leases)
      if (
        l.tab === id &&
        ((!l.grouping &&
          info.groupId !== undefined &&
          info.groupId !== l.groupID) ||
          info.discarded ||
          info.pinned ||
          (info.url !== undefined &&
            !(l.grouping && info.url === "about:blank") &&
            !allowed(info.url)))
      )
        drop(id);
  });
  listen(api.tabGroups.onRemoved, (g) => {
    for (const [key, value] of groups)
      if (value.id === g.id) groups.delete(key);
    for (const [, l] of leases) if (l.groupID === g.id) drop(l.tab);
  });
  function live(l) {
    requireState(!closed && leases.get(l.id) === l);
  }
  async function guard(l, loading = false) {
    live(l);
    const t = await api.tabs.get(l.tab);
    requireState(
      t.id === l.tab &&
        t.windowId === windowId &&
        !t.incognito &&
        !t.pinned &&
        !t.discarded &&
        t.active === false &&
        t.groupId === l.groupID,
    );
    if (!loading)
      requireState(!t.pendingUrl && allowed(t.url) && t.status === "complete");
    requireState(
      await api.permissions.contains({ origins: [grantPattern(site)] }),
    );
    live(l);
    return t;
  }
  async function create(l, url) {
    live(l);
    const win = await api.windows.get(windowId);
    requireState(win.type === "normal" && !win.incognito && allowed(url));
    live(l);
    const tab = await api.tabs.create({
      active: false,
      windowId,
      url: "about:blank",
    });
    requireState(
      tab.active === false && !tab.incognito && tab.windowId === windowId,
    );
    live(l);
    l.grouping = true;
    l.tab = tab.id;
    let group = groups.get(l.group);
    if (group) {
      const g = await api.tabGroups.get(group.id);
      requireState(g.windowId === windowId && g.title === group.title);
    }
    const blank = await api.tabs.get(tab.id);
    requireState(
      !blank.active &&
        !blank.pinned &&
        blank.windowId === windowId &&
        blank.groupId === -1,
    );
    live(l);
    const id = await api.tabs.group({
      tabIds: [tab.id],
      ...(group ? { groupId: group.id } : { createProperties: { windowId } }),
    });
    l.groupID = id;
    l.grouping = false;
    live(l);
    if (!group) {
      const n = ++serial;
      const title = "Manifold " + l.group.slice(0, 6).toUpperCase();
      await api.tabGroups.update(id, {
        title,
        color: colors[(n - 1) % colors.length],
      });
      groups.set(l.group, { id, title });
    }
    await guard(l, true);
    l.document = null;
    l.refs = null;
    await api.tabs.update(l.tab, { url });
    await loaded(l);
  }
  async function loaded(l) {
    for (let i = 0; i < 100; i++) {
      await sleep(150);
      const t = await guard(l, true);
      if (!t.pendingUrl && t.status === "complete" && allowed(t.url)) return;
    }
    throw Error("timeout");
  }
  async function observe(l, c) {
    const before = await guard(l);
    const origin = siteFor(before.url);
    const nonce = crypto.randomUUID();
    // Never repair a link, edit, or cross-navigation reference. Only an
    // earlier read nonce for this exact document can be upgraded.
    if (
      ["extract", "scroll"].includes(c.action) &&
      l.refs &&
      (c.document === "@current" || l.previous?.has(c.document))
    ) {
      c = { ...c, document: l.refs.document };
    }
    if (c.document && (!l.document || c.document !== l.refs?.document))
      throw Error("reference");
    const target = {
      tabId: l.tab,
      ...(c.document ? { documentIds: [l.document] } : { frameIds: [0] }),
    };
    const results = await api.scripting.executeScript({
      target,
      world: "ISOLATED",
      func: inspect,
      args: [
        origin,
        c,
        nonce,
        l.refs?.fields?.[c.ref] || "",
        site === wideScope,
      ],
    });
    const current = await guard(l);
    requireState(before.url === current.url);
    requireState(
      results.length === 1 && results[0].frameId === 0 && results[0].documentId,
    );
    const { result, documentId } = results[0];
    requireState(result && (!c.document || documentId === l.document));
    if (result.document) {
      // Opaque connection-local IDs allow distinct-page counts without
      // sending the browser URL, query, or title to desktop diagnostics.
      const path = origin + new URL(current.url).pathname;
      result.origin = origin;
      if (!pages.has(path) && pages.size < 4096)
        pages.set(path, pages.size + 1);
      result.page = pages.get(path) || 0;
      if (l.document !== documentId) {
        l.previous = new Set();
        l.fingerprints = new Map();
      } else if (l.refs) {
        l.previous.add(l.refs.document);
        if (l.previous.size > 8)
          l.previous.delete(l.previous.values().next().value);
      }
      // Compare like views within the same document. No page hashes are sent
      // to the desktop or retained after a navigation.
      const data = new TextEncoder().encode(
        result.text.replace(/\br\d+\b/g, ""),
      );
      const digest = Array.from(
        new Uint8Array(await crypto.subtle.digest("SHA-256", data)),
      ).join(".");
      live(l);
      const k = result.progress.kind;
      result.progress.unchanged = l.fingerprints.get(k) === digest;
      l.fingerprints.set(k, digest);
      l.document = documentId;
      l.refs = { document: result.document, fields: result.fields };
    }
    return result;
  }
  async function initialRead(l) {
    let r = await observe(l, { action: "open" });
    // Allow a client-rendered shell one bounded opportunity to hydrate.
    if (
      r.status === "ok" &&
      r.progress.kind === "viewport" &&
      (r.text.length < 32 ||
        (r.text.length < 160 && !/^(h[1-4]|p) /m.test(r.text)))
    ) {
      await sleep(700);
      r = await observe(l, { action: "open", document: r.document });
      if (r.progress) r.progress.unchanged = false;
    }
    return r;
  }
  async function execute(l, c) {
    if (site === wideScope && ["fill", "select"].includes(c.action))
      throw Error("denied");
    if (c.action === "open") {
      requireState(allowed(c.url));
      if (l.tab) {
        await guard(l);
        l.document = null;
        l.refs = null;
        await api.tabs.update(l.tab, { url: c.url });
        await loaded(l);
      } else await create(l, c.url);
      return initialRead(l);
    }
    if (c.action === "follow") {
      const result = await observe(l, c);
      requireState(result.status === "link" && allowed(result.href));
      await guard(l);
      l.document = null;
      l.refs = null;
      await api.tabs.update(l.tab, { url: result.href });
      await loaded(l);
      return initialRead(l);
    }
    requireState(
      ["observe", "scroll", "extract", "fill", "select"].includes(c.action),
    );
    return observe(l, c);
  }
  return {
    close() {
      closed = true;
      listeners.forEach((remove) => remove());
      leases.clear();
      groups.clear();
    },
    async handle(p) {
      if (p.type === "release") {
        // Retain only the owned tab, never a previous turn's DOM references,
        // approvals or in-flight work. A full revocation forgets the tab.
        for (const old of [...leases.values()]) {
          if (old.owner !== p.lease) continue;
          leases.delete(old.id);
          if (p.keepTab && old?.tab && !old.busy && !old.grouping) {
            const { id, group, tab, groupID } = old;
            leases.set(id, {
              id,
              group,
              tab,
              groupID,
              seen: new Set(),
              owner: p.lease,
            });
          }
        }
        return;
      }
      const base = { type: "result", id: p.id, origin: site };
      let held;
      try {
        requireState(
          !closed &&
            /^[a-f0-9]{32}$/.test(p.group) &&
            /^[A-Z2-7]{26}$/.test(p.lease) &&
            p.operation,
        );
        const slot = p.command?.tab || "t1";
        if (!/^t[1-8]$/.test(slot)) throw Error("tab_limit");
        const id = p.lease + ":" + slot;
        let l =
          p.type === "verify"
            ? [...leases.values()].find(
                (x) => x.owner === p.lease && x.verified === p.operation,
              )
            : leases.get(id);
        if (!l) {
          if (p.type !== "execute" || p.command?.action !== "open")
            throw Error("missing");
          if (leases.size >= 128) throw Error("capacity");
          l = { id, owner: p.lease, group: p.group, seen: new Set() };
          leases.set(id, l);
        }
        live(l);
        requireState(l.group === p.group && !l.busy);
        l.busy = true;
        held = l;
        if (p.type === "verify") {
          await guard(l);
          return {
            ...base,
            status: "ok",
            verified: l.verified === p.operation,
          };
        }
        requireState(p.type === "execute" && !l.seen.has(p.operation));
        if (l.seen.size >= 128) throw Error("budget");
        l.seen.add(p.operation);
        const result = await execute(l, p.command);
        if (result.status === "stale") throw Error("reference");
        if (result.verified) l.verified = p.operation;
        return { ...base, ...result };
      } catch (e) {
        const reason = e.message;
        if (held && (!held.tab || held.grouping || reason === "timeout"))
          leases.delete(held.id);
        return {
          ...base,
          status: [
            "reference",
            "missing",
            "timeout",
            "capacity",
            "tab_limit",
            "budget",
            "stale",
          ].includes(reason)
            ? reason
            : "navigation",
        };
      } finally {
        if (held) held.busy = false;
      }
    },
  };
}
