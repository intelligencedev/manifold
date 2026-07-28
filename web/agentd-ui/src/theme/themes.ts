export type ThemeId =
  | "orbital-cobalt"
  | "orbital-ceramic"
  | "desert-night"
  | "halo-dark"
  | "halo-light"
  | "halo-sodium"
  | "halo-sodium-light";

export type ThemeTokenName =
  | "background"
  | "surface"
  | "surface-muted"
  | "border"
  | "input"
  | "ring"
  | "foreground"
  | "muted-foreground"
  | "subtle-foreground"
  | "faint-foreground"
  | "muted"
  | "accent"
  | "accent-foreground"
  | "live"
  | "destructive"
  | "destructive-foreground"
  | "success"
  | "success-foreground"
  | "info"
  | "info-foreground"
  | "warning"
  | "warning-foreground"
  | "danger"
  | "danger-foreground";

export type ThemeTokens = Record<ThemeTokenName, string>;

export type ThemeDefinition = {
  id: ThemeId;
  label: string;
  description: string;
  appearance: "light" | "dark";
  tokens: ThemeTokens;
};

export const defaultDarkTheme: ThemeId = "orbital-cobalt";
export const defaultLightTheme: ThemeId = "orbital-ceramic";

// Orbital Cobalt uses cold neutral surfaces and saturated cobalt strictly for
// interaction. Keep this project self-contained: builds must not depend on a
// sibling checkout.
const orbitalCobaltTokens: ThemeTokens = {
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
};

const orbitalCeramicTokens: ThemeTokens = {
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
};

// Desert Night: cool charcoal/slate base, saffron interaction, cyan live.
// Surfaces stay blue-gray; warmth is confined to borders, text hierarchy, and accent.
const desertNightTokens: ThemeTokens = {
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
};

export const themes: ThemeDefinition[] = [
  {
    id: "orbital-cobalt",
    label: "Deep Space",
    description: "Cold graphite with precise orbital-cobalt interaction.",
    appearance: "dark",
    tokens: orbitalCobaltTokens,
  },
  {
    id: "orbital-ceramic",
    label: "Ceramic",
    description: "Luminous cool-white surfaces with confident cobalt focus.",
    appearance: "light",
    tokens: orbitalCeramicTokens,
  },
  {
    id: "desert-night",
    label: "Desert Night",
    description: "Cool charcoal ink with saffron accent and cyan live.",
    appearance: "dark",
    tokens: desertNightTokens,
  },
];

const themeRegistry = new Map<ThemeId, ThemeDefinition>(
  themes.map((theme) => [theme.id, theme]),
);

// Keep legacy IDs readable so persisted choices migrate without a flash or
// reset. They resolve to Orbital themes rather than appearing as duplicate
// choices in the UI.
themeRegistry.set("halo-dark", themeRegistry.get("orbital-cobalt")!);
themeRegistry.set("halo-light", themeRegistry.get("orbital-ceramic")!);
themeRegistry.set("halo-sodium", themeRegistry.get("orbital-cobalt")!);
themeRegistry.set("halo-sodium-light", themeRegistry.get("orbital-ceramic")!);

export function getTheme(id: ThemeId): ThemeDefinition {
  return themeRegistry.get(id) ?? themeRegistry.get(defaultDarkTheme)!;
}

export type ThemeChoice = ThemeId | "system";

export function canonicalThemeId(id: ThemeId): ThemeId {
  return getTheme(id).id;
}

export function isThemeId(value: string): value is ThemeId {
  return themeRegistry.has(value as ThemeId);
}

export function resolveSystemTheme(isDark: boolean): ThemeId {
  return isDark ? defaultDarkTheme : defaultLightTheme;
}

export const themeOptions = themes.map((theme) => ({
  id: theme.id,
  label: theme.label,
  description: theme.description,
  appearance: theme.appearance,
}));

// Notes:
// - Halo themes use stroke-based structure with one interaction accent.
// - Tokens map to CSS custom properties consumed by Tailwind (see tailwind.config.ts).
// - Theme application is handled in the theme store by writing --color-* variables to :root.
// - Legacy Halo/Sodium IDs resolve to the canonical Orbital IDs for preference compatibility.
