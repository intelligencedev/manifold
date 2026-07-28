import { describe, expect, it } from "vitest";

import {
  canonicalThemeId,
  defaultDarkTheme,
  defaultLightTheme,
  getTheme,
  resolveSystemTheme,
} from "@/theme/themes";

describe("theme defaults", () => {
  it("uses Deep Space by default and resolves System in both appearances", () => {
    expect(defaultDarkTheme).toBe("orbital-cobalt");
    expect(defaultLightTheme).toBe("orbital-ceramic");
    expect(resolveSystemTheme(true)).toBe("orbital-cobalt");
    expect(resolveSystemTheme(false)).toBe("orbital-ceramic");
  });

  it("migrates every legacy theme ID to a canonical Orbital scene", () => {
    expect(canonicalThemeId("halo-dark")).toBe("orbital-cobalt");
    expect(canonicalThemeId("halo-sodium")).toBe("orbital-cobalt");
    expect(canonicalThemeId("halo-light")).toBe("orbital-ceramic");
    expect(canonicalThemeId("halo-sodium-light")).toBe("orbital-ceramic");
  });

  it("preserves the Orbital Cobalt Deep Space design tokens", () => {
    expect(getTheme("orbital-cobalt").tokens).toEqual({
      background: "9 13 18",
      surface: "18 26 34",
      "surface-muted": "24 35 45",
      border: "39 53 66",
      input: "24 35 45",
      muted: "13 19 26",
      foreground: "244 247 248",
      "muted-foreground": "165 178 186",
      "subtle-foreground": "111 127 137",
      "faint-foreground": "79 94 104",
      accent: "63 114 255",
      "accent-foreground": "255 255 255",
      ring: "118 160 255",
      live: "82 214 163",
      success: "63 182 127",
      "success-foreground": "9 13 18",
      info: "86 180 216",
      "info-foreground": "9 13 18",
      warning: "226 180 88",
      "warning-foreground": "9 13 18",
      destructive: "223 102 114",
      "destructive-foreground": "9 13 18",
      danger: "223 102 114",
      "danger-foreground": "9 13 18",
    });
  });

  it("preserves the Orbital Cobalt Ceramic design tokens", () => {
    expect(getTheme("orbital-ceramic").tokens).toEqual({
      background: "243 246 248",
      surface: "252 253 253",
      "surface-muted": "234 240 243",
      border: "213 222 227",
      input: "255 255 255",
      muted: "247 249 250",
      foreground: "23 32 39",
      "muted-foreground": "82 97 107",
      "subtle-foreground": "122 137 146",
      "faint-foreground": "163 174 181",
      accent: "37 87 214",
      "accent-foreground": "255 255 255",
      ring: "63 114 255",
      live: "22 135 90",
      success: "46 125 91",
      "success-foreground": "255 255 255",
      info: "49 126 168",
      "info-foreground": "255 255 255",
      warning: "154 107 19",
      "warning-foreground": "255 255 255",
      destructive: "197 63 75",
      "destructive-foreground": "255 255 255",
      danger: "197 63 75",
      "danger-foreground": "255 255 255",
    });
  });

  it("preserves the Desert Night design tokens", () => {
    expect(getTheme("desert-night").id).toBe("desert-night");
    expect(getTheme("desert-night").appearance).toBe("dark");
    expect(getTheme("desert-night").tokens).toEqual({
      background: "11 12 14",
      surface: "20 22 26",
      "surface-muted": "26 29 34",
      border: "58 52 40",
      input: "26 29 34",
      muted: "16 18 20",
      foreground: "242 236 226",
      "muted-foreground": "184 175 160",
      "subtle-foreground": "140 131 114",
      "faint-foreground": "104 98 86",
      accent: "230 160 32",
      "accent-foreground": "11 12 14",
      ring: "240 190 90",
      live: "62 207 207",
      success: "108 188 120",
      "success-foreground": "11 12 14",
      info: "106 158 196",
      "info-foreground": "11 12 14",
      warning: "212 162 74",
      "warning-foreground": "11 12 14",
      destructive: "208 112 112",
      "destructive-foreground": "11 12 14",
      danger: "208 112 112",
      "danger-foreground": "11 12 14",
    });
  });
});
