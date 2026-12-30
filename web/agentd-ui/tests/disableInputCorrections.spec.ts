import { describe, expect, it } from "vitest";
import { installDisableInputCorrections } from "@/lib/disableInputCorrections";

describe("installDisableInputCorrections", () => {
  it("disables corrections on existing, dynamically added, and re-enabled inputs", async () => {
    const host = document.createElement("div");
    host.innerHTML = `
      <input id="plain" type="text" />
      <input id="secret" type="password" autocomplete="new-password" />
      <textarea id="notes" spellcheck="true" autocorrect="on" autocapitalize="sentences"></textarea>
      <div id="rich" contenteditable="true"></div>
      <div id="readonly" contenteditable="false"></div>
    `;
    document.body.appendChild(host);

    const dispose = installDisableInputCorrections(host);
    try {
      const plain = host.querySelector("#plain") as HTMLInputElement;
      const secret = host.querySelector("#secret") as HTMLInputElement;
      const notes = host.querySelector("#notes") as HTMLTextAreaElement;
      const rich = host.querySelector("#rich") as HTMLDivElement;
      const readonly = host.querySelector("#readonly") as HTMLDivElement;

      for (const el of [plain, secret, notes, rich]) {
        expect(el.getAttribute("spellcheck")).toBe("false");
        expect(el.getAttribute("autocorrect")).toBe("off");
        expect(el.getAttribute("autocapitalize")).toBe("off");
        expect(el.getAttribute("writingsuggestions")).toBe("false");
      }

      expect(plain.getAttribute("autocomplete")).toBe("off");
      expect(notes.getAttribute("autocomplete")).toBe("off");
      expect(secret.getAttribute("autocomplete")).toBe("new-password");
      expect(readonly.hasAttribute("autocorrect")).toBe(false);

      // Dynamically inserted elements are patched automatically.
      const dynamicWrapper = document.createElement("div");
      const dynamicInput = document.createElement("input");
      dynamicInput.setAttribute("spellcheck", "true");
      dynamicWrapper.appendChild(dynamicInput);
      host.appendChild(dynamicWrapper);

      await Promise.resolve();
      expect(dynamicInput.getAttribute("spellcheck")).toBe("false");
      expect(dynamicInput.getAttribute("autocorrect")).toBe("off");
      expect(dynamicInput.getAttribute("autocapitalize")).toBe("off");
      expect(dynamicInput.getAttribute("autocomplete")).toBe("off");
      expect(dynamicInput.getAttribute("writingsuggestions")).toBe("false");

      // Attempting to re-enable spellcheck/autocorrect is reverted.
      notes.setAttribute("spellcheck", "true");
      notes.setAttribute("autocorrect", "on");
      await Promise.resolve();
      expect(notes.getAttribute("spellcheck")).toBe("false");
      expect(notes.getAttribute("autocorrect")).toBe("off");
    } finally {
      dispose();
      host.remove();
    }
  });
});
