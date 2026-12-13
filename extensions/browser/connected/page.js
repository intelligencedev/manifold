// Chrome serializes this function into the isolated main-frame world. No page
// code, selectors or scripts are accepted from the model.
export function inspect(site, command, nonce, expected, wide) {
  const stale = { status: "stale" };
  if (
    location.origin !== site ||
    document.visibilityState !== "hidden" ||
    document.hasFocus() ||
    document.querySelector(
      'input[type=password],input[autocomplete*="cc-"],input[autocomplete="one-time-code"]',
    )
  )
    return { status: "denied" };
  const visible = (el) =>
    el.isConnected &&
    el.getClientRects().length > 0 &&
    !el.closest("[hidden],[inert],[aria-hidden=true],[contenteditable]") &&
    el.checkVisibility?.({
      visibilityProperty: true,
      opacityProperty: true,
    }) !== false;
  const clean = (s, limit = 150) =>
    String(s || "")
      .replace(/[\u0000-\u001f\u202a-\u202e\u2066-\u2069]/g, " ")
      .replace(/\s+/g, " ")
      .trim()
      .slice(0, limit);
  const label = (el) =>
    clean(
      el.getAttribute("aria-label") ||
        el.labels?.[0]?.innerText ||
        el.placeholder,
    );
  const eligible = (el) =>
    !el.disabled &&
    !el.readOnly &&
    !el.form?.matches("[autocomplete=off]") &&
    el.matches(
      "input[type=search],input[type=text],input:not([type]),textarea,select",
    ) &&
    !/pass|account|secret|token|address|e-?mail|login|user.?name|phone|card|payment|auth|credit|debit|otp|security|ssn/i.test(
      [el.name, el.id, el.autocomplete, label(el)].join(" "),
    ) &&
    (!el.autocomplete || el.autocomplete === "off") &&
    !!label(el);
  const link = (el) => {
    try {
      const u = new URL(el.href);
      if (
        (u.origin === site || (wide && u.protocol === "https:" && !u.port)) &&
        !u.username &&
        !u.password &&
        !el.hasAttribute("download")
      )
        return u.href;
    } catch {}
    return "";
  };
  const old = globalThis.__manifoldObservation;
  if (command.document && old?.nonce !== command.document) return stale;
  if (
    command.action === "follow" ||
    command.action === "fill" ||
    command.action === "select"
  ) {
    const item = old?.refs.get(command.ref);
    if (!item || !visible(item.el)) return stale;
    const { el } = item;
    if (command.action === "follow") {
      if (
        !item.href ||
        item.href !== link(el) ||
        item.text !== clean(el.innerText)
      )
        return stale;
      return { status: "link", href: item.href };
    }
    if (
      !eligible(el) ||
      item.label !== label(el) ||
      !expected ||
      item.label !== expected
    )
      return stale;
    const value = command.values[0];
    const select = el.localName === "select";
    if (
      select !== (command.action === "select") ||
      (select &&
        (!Array.from(el.options).some(
          (o) => o.value === value && !o.disabled,
        ) ||
          el.multiple))
    )
      return stale;
    Object.getOwnPropertyDescriptor(
      Object.getPrototypeOf(el),
      "value",
    ).set.call(el, value);
    el.dispatchEvent(new Event("input", { bubbles: true }));
    el.dispatchEvent(new Event("change", { bubbles: true }));
    return { status: "ok", verified: el.isConnected && el.value === value };
  }
  // Walk the composed tree once. A shadow host can present its light DOM
  // through slots. Do not collect the same node twice or enter iframes.
  const items = [],
    cards = [],
    seen = new Set();
  const stack = [[document.documentElement, null]];
  let partial = false;
  while (stack.length) {
    const [el, parent] = stack.pop();
    if (!el || seen.has(el)) continue;
    if (seen.size >= 30000) {
      partial = true;
      break;
    }
    seen.add(el);
    if (
      el.matches(
        "script,style,template,iframe,[hidden],[inert],[aria-hidden=true],[contenteditable]",
      )
    )
      continue;
    if (
      el.matches(
        'input[type=password],input[autocomplete*="cc-"],input[autocomplete="one-time-code"]',
      )
    )
      return { status: "denied" };
    let card = parent;
    if (
      !parent &&
      el.matches(
        "article,[role=article],shreddit-post,.thing.link,[role=feed] > [role=listitem]",
      )
    ) {
      card = { el, parts: [] };
      cards.push(card);
    }
    if (
      el.matches(
        "h1,h2,h3,h4,p,li,td,th,tr,a[href],input,textarea,select,button,[role=heading],time,faceplate-timeago,pre",
      )
    ) {
      items.push(el);
      if (card) card.parts.push(el);
    }
    let children = (el.shadowRoot || el).children;
    if (el.localName === "slot") {
      const slots = el.assignedElements({ flatten: true });
      if (slots.length) children = slots;
    }
    for (let i = children.length - 1; i >= 0; i--)
      stack.push([children[i], card]);
  }
  if (command.action === "scroll") {
    scrollBy({
      top:
        Math.max(1, innerHeight * 0.8) * (command.values[0] === "up" ? -1 : 1),
      behavior: "instant",
    });
  }
  const refs = new Map(),
    fields = {},
    lines = [],
    titles = new Set(),
    encoder = new TextEncoder();
  let bytes = 0,
    count = 0;
  const onscreen = (el) => {
    const r = el.getBoundingClientRect();
    return (
      r.bottom > 0 &&
      r.top < innerHeight &&
      r.right > 0 &&
      r.left < innerWidth &&
      visible(el)
    );
  };
  const add = (line) => {
    const size = encoder.encode(line).length + 1;
    if (lines.length >= 80 || bytes + size > 7900) {
      partial = true;
      return false;
    }
    bytes += size;
    lines.push(line);
    return true;
  };
  const refFor = (el) => {
    const href = el && link(el);
    if (!href) return "";
    const ref = "r" + (refs.size + 1);
    refs.set(ref, { el, href, text: clean(el.innerText) });
    return ref;
  };
  const stamp = (el) =>
    clean(
      el?.getAttribute("datetime") ||
        el?.getAttribute("title") ||
        el?.innerText,
    );
  const heading = "h1,h2,h3,h4,[role=heading]";
  // An ordinary article needs its body. Only summarize a list by default.
  const feed =
    command.action === "extract" ||
    (command.action === "open" && cards.length > 1);
  if (feed) {
    for (const { el, parts } of cards) {
      const find = (selector) =>
        parts.find((n) => n.matches(selector) && visible(n));
      const head = find(heading);
      const anchor =
        find(
          'a[slot=title],a.title,a[data-testid="post-title"],a[id^=post-title],a[slot=full-post-link]',
        ) ||
        head?.closest("a[href]") ||
        head?.querySelector("a[href]") ||
        find('a[href*="/comments/"]');
      const titleNode = anchor?.matches("a[slot=title],a.title")
        ? anchor
        : head || anchor;
      if (
        !titleNode ||
        !visible(titleNode) ||
        titleNode.getBoundingClientRect().bottom <= 0
      )
        continue;
      const title = clean(
        titleNode.innerText ||
          anchor?.innerText ||
          titleNode.getAttribute("aria-label"),
        420,
      );
      if (!title) continue;
      const href = anchor && visible(anchor) && link(anchor);
      const url = href ? new URL(href) : null;
      const key = url ? url.origin + url.pathname : title;
      if (titles.has(key)) continue;
      if (count >= 20) {
        partial = true;
        break;
      }
      const time =
        stamp(find("time,faceplate-timeago")) ||
        clean(el.getAttribute("created-timestamp"));
      const pinned =
        el.matches("[stickied],[pinned],.stickied") ||
        !!el.querySelector("[data-testid=post-sticky],.stickied-tagline");
      const ad = el.matches(".promoted,[promoted],[is-promoted]");
      const ref = href ? refFor(anchor) : "";
      // Expose only canonical public Reddit post permalinks. Arbitrary URLs
      // (including queries, tokens and private paths) stay behind link refs.
      const post =
        url &&
        /^(www\.|old\.)?reddit\.com$/.test(url.hostname) &&
        /^\/r\/[\w]+\/comments\/[\w]+(\/|$)/i.test(url.pathname)
          ? url.origin + url.pathname
          : "";
      if (
        !add(
          [
            "article",
            ref,
            pinned ? "[pinned]" : "",
            ad ? "[promoted]" : "",
            time,
            title,
            post,
          ]
            .filter(Boolean)
            .join(" "),
        )
      )
        break;
      titles.add(key);
      count++;
    }
  }
  let kind = count ? "feed" : "viewport";
  const table =
    command.action === "extract" &&
    items.some((el) => el.localName === "tr" && onscreen(el));
  if (!count) {
    if (table) kind = "table";
    for (const el of items) {
      if (!onscreen(el)) continue;
      const tag = el.localName;
      if (table ? tag !== "tr" : tag === "tr") continue;
      if (el.matches("input,textarea,select")) {
        if (!eligible(el)) continue;
        const ref = "r" + (refs.size + 1);
        refs.set(ref, { el, label: label(el) });
        fields[ref] = label(el);
        if (!add(tag + " " + ref + " " + label(el))) break;
      } else {
        const text = el.matches("time,faceplate-timeago")
          ? stamp(el)
          : clean(el.innerText, el.matches(heading + ",a,tr") ? 420 : 650);
        if (!text) continue;
        const ref = tag === "a" ? refFor(el) : "";
        if (!add(tag + " " + (ref ? ref + " " : "") + text)) break;
      }
      count++;
    }
  }
  const next = items.find(
    (el) =>
      el.localName === "a" &&
      visible(el) &&
      link(el) &&
      (el.relList.contains("next") ||
        /^(next( page)?|older posts)\s*[›»→]?$/i.test(clean(el.innerText))),
  );
  const nextRef = next ? refFor(next) : "";
  const text = lines.join("\n");
  const y = Math.round(scrollY);
  const moreBelow =
    y + innerHeight + 2 < (document.scrollingElement?.scrollHeight || 0);
  const progress = { kind, count, y, moreBelow, nextRef, empty: !text };
  globalThis.__manifoldObservation = { nonce, refs };
  return {
    status: "ok",
    document: nonce,
    fields,
    text,
    partial: partial || moreBelow,
    progress,
  };
}
