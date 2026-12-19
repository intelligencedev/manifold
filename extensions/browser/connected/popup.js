import {
  siteFor,
  parseInvitation,
  wideScope,
  grantPattern,
  localSite,
} from "./protocol.js";

const $ = (s) => document.querySelector(s);
const form = $("form"),
  grant = $("#grant"),
  stop = $("#stop"),
  status = $("#status"),
  code = $("#code");
const send = (data) => chrome.runtime.sendMessage(data);
const messages = {
  identity:
    "This extension ID does not match Manifold. Load the unmodified Manifold for Chrome folder.",
  permission:
    "Chrome hasn’t granted access to this site. Allow access here or check the extension’s Site access settings.",
  changed: "The selected tab changed. Reopen the popup on the signed-in site.",
  busy: "Another connection is starting. Reopen this popup in a few seconds.",
  key: "Key verification failed. Cancel pairing in Manifold and copy a new key.",
  unreachable:
    "Cannot reach Manifold. Check that the desktop app is running and the key is still active in Settings → Browser.",
  timeout:
    "Manifold did not reply in time. Check Settings → Browser for the connection status.",
  rejected:
    "Manifold closed the connection. Check Settings → Browser for the reason.",
  site: "This site is outside the desktop’s allowed Chrome origins.",
  storage:
    "Manifold could not initialize browser storage. Check the desktop database.",
  expired:
    "The key expired or was cancelled. Create a new pairing key in Manifold.",
  worker:
    "Chrome could not reach the extension worker. Reload Manifold for Chrome at chrome://extensions.",
  window: "Open a regular, non-private Chrome window on the signed-in site.",
  disconnected:
    "The connection ended. Create a fresh key in Manifold to reconnect.",
};
let tab, origin;
const mode = $("#mode");
mode.onchange = async () => {
  origin = mode.value === "wide" ? wideScope : siteFor(tab?.url);
  await render({});
};
const permission = () => ({ origins: [grantPattern(origin)] });
async function render(info) {
  const connected = !!info.site;
  const allowed =
    !connected && !!origin && (await chrome.permissions.contains(permission()));
  const wide = (info.site || origin) === wideScope;
  $("#scope").hidden = connected;
  $("#exclude").hidden = !wide;
  $("#site").textContent = wide
    ? "All HTTPS websites"
    : info.site || origin || "";
  grant.textContent = wide
    ? "Allow HTTPS websites"
    : "Allow access to this site";
  code.value = "";
  form.hidden = !allowed;
  grant.hidden = connected || !origin || allowed;
  stop.hidden = !connected;
  status.textContent = connected
    ? "Connected. Choose Chrome → Allow in each chat. Access lasts until stopped or disconnected."
    : !origin
      ? "Open a signed-in HTTPS site in a normal Chrome window."
      : messages[info.error] ||
        (allowed
          ? "Site access granted. Create a key in Manifold → Settings → Browser, then paste it here."
          : "First approve the selected access. If the popup closes, reopen it before creating a key in Manifold.");
}
grant.onclick = async () => {
  grant.disabled = true;
  status.textContent =
    "Approve the Chrome site prompt. If this popup closes, reopen it on this site.";
  try {
    // Ask directly on the click. Chrome may close the popup during its prompt.
    // No invitation is required or retained while the user decides.
    const ok = await chrome.permissions.request(permission());
    await render(ok ? {} : { error: "permission" });
  } catch {
    status.textContent = messages.permission;
  } finally {
    grant.disabled = false;
  }
};
form.onsubmit = async (e) => {
  e.preventDefault();
  const value = code.value.trim();
  code.value = "";
  if (form.hidden || !parseInvitation(value)) {
    status.textContent = "Paste the complete one-time key from Manifold.";
    return;
  }
  const blocked =
    origin === wideScope
      ? $("#blocked")
          .value.toLowerCase()
          .split(",")
          .map((s) => s.trim())
          .filter(Boolean)
      : [];
  if (
    blocked.some(
      (domain) =>
        !siteFor("https://" + domain) ||
        new URL("https://" + domain).hostname !== domain,
    )
  ) {
    status.textContent =
      "Enter domain names separated by commas, without paths or https://.";
    return;
  }
  const submit = $("form button");
  submit.disabled = true;
  try {
    status.textContent = "Connecting to Manifold…";
    const reply = await send({
      type: "connect",
      code: value,
      tab: tab.id,
      blocked,
      origin,
    });
    await render(reply || { error: "worker" });
  } catch {
    status.textContent = messages.worker;
  } finally {
    submit.disabled = false;
  }
};
stop.onclick = async () => {
  try {
    await render(await send({ type: "disconnect" }));
  } catch {
    status.textContent = messages.worker;
  }
};
try {
  [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
  // All HTTPS websites never includes a local address, so offer the open
  // local page itself. The user can still switch back.
  if (localSite(tab?.url)) mode.value = "single";
  origin = mode.value === "wide" ? wideScope : siteFor(tab?.url);
  await render(await send({ type: "status" }));
} catch {
  status.textContent = messages.worker;
}
