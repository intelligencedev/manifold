import vue from "eslint-plugin-vue";
import typescriptParser from "@typescript-eslint/parser";

const nativeDialogMessage =
  "Native dialogs do nothing in the desktop WKWebView (confirm() silently returns false). Use confirmDialog/alertDialog/promptDialog from @/lib/dialogs.";

const nativeDialogGlobals = ["alert", "confirm", "prompt"];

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
      "vue/multi-word-component-names": "off",
    },
  },
  {
    files: ["src/**/*.{ts,tsx,vue}"],
    ignores: ["src/lib/native.ts"],
    rules: {
      "no-restricted-imports": [
        "error",
        {
          patterns: [
            {
              group: ["@wailsio/runtime", "**/bindings/**"],
              message: "Use @/lib/native, the desktop window's one bridge.",
            },
          ],
        },
      ],
    },
  },
];
