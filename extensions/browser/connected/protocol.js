// A loopback address on this computer, with its port. The user selects one
// from its own tab. The wide scope never covers it.
export function localSite(raw) {
  try {
    const u = new URL(raw);
    if (
      u.protocol === "http:" &&
      !u.username &&
      !u.password &&
      (u.hostname === "127.0.0.1" || u.hostname === "localhost")
    )
      return u.origin;
  } catch {}
  return "";
}

// Chrome grants host access by scheme and host. A pattern without a port
// covers every port, so the port is left out.
export function grantPattern(site) {
  if (site === wideScope) return site + "/*";
  const u = new URL(site);
  return u.protocol + "//" + u.hostname + "/*";
}

export function siteFor(raw) {
  try {
    const u = new URL(raw);
    if (
      u.protocol === "https:" &&
      !u.port &&
      !u.username &&
      !u.password &&
      u.hostname !== "localhost" &&
      /^[a-z0-9]([a-z0-9.-]{0,250}[a-z0-9])?$/.test(u.hostname)
    )
      return u.origin;
  } catch {}
  return localSite(raw);
}

export const wideScope = "https://*";
export function allowedSite(scope, raw, blocked = []) {
  const origin = siteFor(raw);
  if (!origin) return "";
  if (scope !== wideScope) return origin === scope ? origin : "";
  const host = new URL(origin).hostname;
  const parts = host.split(".");
  const last = parts.at(-1);
  if (
    parts.length < 2 ||
    parts.some(
      (label) =>
        !label ||
        label.length > 63 ||
        label.startsWith("-") ||
        label.endsWith("-"),
    ) ||
    !/^[a-z]/.test(last) ||
    /^(localhost|local|lan|home|arpa|internal|corp|onion)$/.test(last) ||
    blocked.some((domain) => host === domain || host.endsWith("." + domain))
  )
    return "";
  return origin;
}

// Each message is independently authenticated, direction and sequence included.
export async function channel(keyText) {
  const raw = Uint8Array.from(
    atob(keyText.replaceAll("-", "+").replaceAll("_", "/") + "="),
    (ch) => ch.charCodeAt(0),
  );
  if (raw.length !== 32) throw Error("key");
  const key = await crypto.subtle.importKey("raw", raw, "AES-GCM", false, [
    "encrypt",
    "decrypt",
  ]);
  const enc = new TextEncoder();
  let sent = 0,
    received = 0;
  const params = (iv, dir, n) => ({
    name: "AES-GCM",
    iv,
    additionalData: enc.encode("manifold:1:" + dir + ":" + n),
  });
  return {
    async seal(packet) {
      const bytes = enc.encode(JSON.stringify(packet));
      if (bytes.length > 240 * 1024) throw Error("oversize");
      const iv = crypto.getRandomValues(new Uint8Array(12));
      const data = await crypto.subtle.encrypt(
        params(iv, "extension", ++sent),
        key,
        bytes,
      );
      const frame = new Uint8Array(data.byteLength + 12);
      frame.set(iv);
      frame.set(new Uint8Array(data), 12);
      return frame;
    },
    async read(frame) {
      if (
        !(frame instanceof ArrayBuffer) ||
        frame.byteLength < 28 ||
        frame.byteLength > 256 * 1024
      )
        throw Error("frame");
      const data = await crypto.subtle.decrypt(
        params(frame.slice(0, 12), "host", ++received),
        key,
        frame.slice(12),
      );
      return JSON.parse(new TextDecoder("utf-8", { fatal: true }).decode(data));
    },
  };
}

export function parseInvitation(value) {
  const match =
    typeof value === "string" && /^([1-9]\d{0,4})\.([\w-]{43})$/.exec(value);
  if (!match || Number(match[1]) > 65535) return null;
  return { port: match[1], key: match[2] };
}
