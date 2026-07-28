import { describe, it, expect } from "vitest";
import { SECRET_MASK, stripUnchangedSecrets } from "@/api/mcp";

describe("stripUnchangedSecrets", () => {
  it("omits masked secrets so the server preserves them", () => {
    const result = stripUnchangedSecrets(
      { BRAVE_API_KEY: SECRET_MASK, MODE: "http" },
      ["BRAVE_API_KEY"],
    );
    expect(result).toEqual({ MODE: "http" });
  });

  it("keeps a secret the user actually retyped", () => {
    const result = stripUnchangedSecrets(
      { BRAVE_API_KEY: "new-value", MODE: "http" },
      ["BRAVE_API_KEY"],
    );
    expect(result).toEqual({ BRAVE_API_KEY: "new-value", MODE: "http" });
  });

  it("keeps an explicit empty value so the server deletes it", () => {
    const result = stripUnchangedSecrets({ BRAVE_API_KEY: "" }, [
      "BRAVE_API_KEY",
    ]);
    expect(result).toEqual({ BRAVE_API_KEY: "" });
  });

  it("ignores the mask for keys that are not known secrets", () => {
    const result = stripUnchangedSecrets({ MODE: SECRET_MASK }, [
      "BRAVE_API_KEY",
    ]);
    expect(result).toEqual({ MODE: SECRET_MASK });
  });

  it("handles missing secret key list", () => {
    expect(stripUnchangedSecrets({ MODE: "http" })).toEqual({ MODE: "http" });
  });
});
