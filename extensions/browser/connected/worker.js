import {
  channel,
  siteFor,
  parseInvitation,
  wideScope,
  grantPattern,
} from "./protocol.js";
import { driver } from "./driver.js";

let current;
let lastError;
function disconnect(s, error) {
  if (!s || s !== current) return;
  current = undefined;
  lastError = error;
  clearInterval(s.timer);
  clearTimeout(s.expiry);
  s.driver.close();
  s.ws.close();
  s.resolve?.({ error });
  chrome.action.setBadgeText({ text: "" });
}
async function connect({ tab, origin, code, blocked = [] }) {
  if (current)
    return current.site && current.site === origin
      ? { site: current.site }
      : { error: "busy" };
  if (chrome.runtime.id !== "nhkblffhcjkeehcjgcmojakgeofgjcoi")
    return { error: "identity" };
  const parsed = parseInvitation(code);
  if (!parsed) return { error: "key" };
  if (
    !origin ||
    (origin !== wideScope && siteFor(origin) !== origin) ||
    chrome.extension?.inIncognitoContext
  )
    return { error: "window" };
  const t = await chrome.tabs.get(tab);
  const w = await chrome.windows.get(t.windowId);
  if (t.incognito || w.incognito || w.type !== "normal")
    return { error: "window" };
  if (
    !t.active ||
    t.pendingUrl ||
    (origin !== wideScope && siteFor(t.url) !== origin)
  )
    return { error: "changed" };
  if (!(await chrome.permissions.contains({ origins: [grantPattern(origin)] })))
    return { error: "permission" };
  const { port, key } = parsed;
  const crypt = await channel(key);
  if (current) return { error: "busy" };
  lastError = undefined;
  let ws;
  try {
    ws = new WebSocket("ws://127.0.0.1:" + port + "/chrome");
  } catch {
    return { error: "unreachable" };
  }
  ws.binaryType = "arraybuffer";
  const s = {
    ws,
    window: t.windowId,
    driver: driver(chrome, origin, t.windowId, blocked),
  };
  current = s;
  let reads = Promise.resolve(),
    writes = Promise.resolve(),
    challenged = false;
  const stop = () =>
    disconnect(
      s,
      s.site ? "disconnected" : challenged ? "rejected" : "unreachable",
    );
  function send(p) {
    writes = writes
      .then(async () => {
        if (current === s && p) ws.send(await crypt.seal(p));
      })
      .catch(stop);
  }
  // A close can arrive while WebCrypto is still decoding the final packet.
  ws.onclose = () => {
    reads.finally(stop);
  };
  ws.onmessage = (e) => {
    reads = reads
      .then(async () => {
        let p;
        try {
          p = await crypt.read(e.data);
        } catch {
          return disconnect(s, challenged ? "rejected" : "key");
        }
        if (challenged && !s.site && p.type === "rejected") {
          return disconnect(
            s,
            ["site", "storage", "expired"].includes(p.status)
              ? p.status
              : "rejected",
          );
        }
        if (current !== s) return;
        if (!challenged && p.type === "challenge" && p.id) {
          challenged = true;
          send({
            type: "hello",
            id: p.id,
            origin,
            version: chrome.runtime.getManifest().version,
          });
        } else if (
          challenged &&
          !s.site &&
          p.type === "paired" &&
          p.origin === origin
        ) {
          s.site = origin;
          clearTimeout(s.expiry);
          chrome.action.setBadgeText({ text: "ON" });
          s.timer = setInterval(() => send({ type: "ping" }), 18000);
          s.resolve({ site: origin });
          s.resolve = undefined;
        } else if (
          s.site &&
          ["execute", "verify", "release"].includes(p.type)
        ) {
          s.driver.handle(p).then(send).catch(stop);
        } else if (p.type !== "pong") stop();
      })
      .catch(stop);
  };
  s.expiry = setTimeout(() => disconnect(s, "timeout"), 10000);
  return new Promise((resolve) => {
    s.resolve = resolve;
  });
}
chrome.runtime.onMessage.addListener((m, sender, reply) => {
  if (
    sender.id !== chrome.runtime.id ||
    sender.url !== chrome.runtime.getURL("popup.html")
  )
    return;
  if (m.type === "connect") {
    connect(m).then(reply, () => reply({ error: "changed" }));
    return true;
  }
  if (m.type === "disconnect") disconnect(current);
  reply({
    site: current?.site,
    error: current && !current.site ? "busy" : lastError,
  });
});
chrome.permissions.onRemoved.addListener(async () => {
  const s = current;
  if (
    s?.site &&
    !(await chrome.permissions.contains({ origins: [grantPattern(s.site)] }))
  )
    disconnect(s, "permission");
});
chrome.windows.onRemoved.addListener((id) => {
  if (id === current?.window) disconnect(current, "window");
});
