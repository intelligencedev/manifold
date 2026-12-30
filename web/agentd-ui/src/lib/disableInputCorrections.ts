const EDITABLE_SELECTOR = "input, textarea, [contenteditable]";
const OBSERVED_ATTRIBUTES = [
  "spellcheck",
  "autocorrect",
  "autocapitalize",
  "autocomplete",
  "writingsuggestions",
  "contenteditable",
];

function isEditableElement(el: Element): boolean {
  const tag = el.tagName;
  if (tag === "INPUT" || tag === "TEXTAREA") return true;
  if (!el.hasAttribute("contenteditable")) return false;
  const raw = el.getAttribute("contenteditable");
  return raw === null || raw.trim().toLowerCase() !== "false";
}

function setAttrIfDifferent(el: Element, name: string, value: string): void {
  if (el.getAttribute(name) !== value) {
    el.setAttribute(name, value);
  }
}

export function disableCorrectionsOnElement(el: Element): void {
  if (!isEditableElement(el)) return;

  setAttrIfDifferent(el, "spellcheck", "false");
  if ("spellcheck" in el && (el as HTMLElement).spellcheck !== false) {
    (el as HTMLElement).spellcheck = false;
  }
  setAttrIfDifferent(el, "autocorrect", "off");
  setAttrIfDifferent(el, "autocapitalize", "off");
  setAttrIfDifferent(el, "writingsuggestions", "false");
  setAttrIfDifferent(el, "data-gramm", "false");
  setAttrIfDifferent(el, "data-gramm_editor", "false");
  setAttrIfDifferent(el, "data-enable-grammarly", "false");

  // Preserve explicit new-password hints on secret fields; disable
  // autocomplete/text suggestions everywhere else.
  if (el.tagName === "INPUT" || el.tagName === "TEXTAREA") {
    const current = (el.getAttribute("autocomplete") || "").trim().toLowerCase();
    if (current !== "off" && current !== "new-password") {
      el.setAttribute("autocomplete", "off");
    }
  }
}

function applyWithin(node: Node): void {
  if (node instanceof Element) {
    disableCorrectionsOnElement(node);
    for (const match of node.querySelectorAll(EDITABLE_SELECTOR)) {
      disableCorrectionsOnElement(match);
    }
    return;
  }
  if (
    node instanceof Document ||
    node instanceof DocumentFragment
  ) {
    for (const match of node.querySelectorAll(EDITABLE_SELECTOR)) {
      disableCorrectionsOnElement(match);
    }
  }
}

export function installDisableInputCorrections(
  root: Document | Element = document,
): () => void {
  if (root instanceof Document && root.documentElement) {
    setAttrIfDifferent(root.documentElement, "spellcheck", "false");
    if (root.body) {
      setAttrIfDifferent(root.body, "spellcheck", "false");
    }
  }

  applyWithin(root);

  const observeTarget =
    root instanceof Document ? root.documentElement || root : root;

  const observer = new MutationObserver((mutations) => {
    for (const mutation of mutations) {
      if (mutation.type === "attributes") {
        if (mutation.target instanceof Element) {
          disableCorrectionsOnElement(mutation.target);
        }
        continue;
      }
      for (const added of mutation.addedNodes) {
        applyWithin(added);
      }
    }
  });

  observer.observe(observeTarget, {
    childList: true,
    subtree: true,
    attributes: true,
    attributeFilter: OBSERVED_ATTRIBUTES,
  });

  const onFocusIn = (event: Event) => {
    const target = event.target;
    if (target instanceof Element) {
      disableCorrectionsOnElement(target);
    }
  };
  root.addEventListener("focusin", onFocusIn, true);

  return () => {
    observer.disconnect();
    root.removeEventListener("focusin", onFocusIn, true);
  };
}
