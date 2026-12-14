import vue from "eslint-plugin-vue";
import typescriptParser from "@typescript-eslint/parser";

const nativeDialogMessage =
  "Native dialogs do nothing in the desktop WKWebView (confirm() silently returns false). Use confirmDialog/alertDialog/promptDialog from @/composables/dialogs.";

const nativeDialogGlobals = ["alert", "confirm", "prompt"];

const nativeImports = {
  group: ["@wailsio/runtime", "**/bindings/**"],
  message: "Use @/lib/native, the desktop window's one bridge.",
};

export default [
  { ignores: ["src/bindings/**"] },
  ...vue.configs["flat/essential"],
  {
    files: ["**/*.{ts,tsx}"],
    languageOptions: {
      ecmaVersion: "latest",
      parser: typescriptParser,
      sourceType: "module",
    },
  },
  {
    files: ["**/*.vue"],
    languageOptions: {
      parserOptions: { parser: typescriptParser },
    },
    rules: { "vue/multi-word-component-names": "off" },
  },
  {
    files: ["src/**/*.{vue,ts,tsx}"],
    rules: {
      "no-restricted-globals": [
        "error",
        ...nativeDialogGlobals.map((name) => ({
          name,
          message: nativeDialogMessage,
        })),
      ],
      "no-restricted-properties": [
        "error",
        ...nativeDialogGlobals.map((property) => ({
          object: "window",
          property,
          message: nativeDialogMessage,
        })),
        ...nativeDialogGlobals.map((property) => ({
          object: "globalThis",
          property,
          message: nativeDialogMessage,
        })),
      ],
    },
  },
  {
    files: ["src/**/*.{ts,tsx,vue}"],
    ignores: ["src/lib/native.ts"],
    rules: {
      "no-restricted-imports": [
        "error",
        {
          patterns: [nativeImports],
        },
      ],
    },
  },
  {
    files: ["src/{api,lib,utils}/**/*.{ts,tsx}"],
    ignores: ["src/lib/native.ts"],
    rules: {
      "no-restricted-imports": [
        "error",
        {
          patterns: [
            nativeImports,
            {
              group: [
                "vue",
                "vue/*",
                "vue-router",
                "pinia",
                "@tanstack/vue-query",
              ],
              message:
                "Keep reactive state and lifecycle hooks in composables or stores.",
            },
          ],
        },
      ],
    },
  },
];
