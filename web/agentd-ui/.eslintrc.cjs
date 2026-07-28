// The desktop shell runs this UI inside a WKWebView. Wails does not implement
// the WKUIDelegate JavaScript panels, so window.confirm() returns false without
// ever showing a dialog and alert()/prompt() never appear. Any "are you sure?"
// guard written against the native globals silently does nothing on desktop,
// which is how specialist deletion broke. Fail the build instead.
const nativeDialogMessage =
  "Native dialogs do nothing in the desktop WKWebView (confirm() silently returns false). Use confirmDialog/alertDialog/promptDialog from @/lib/dialogs.";

const nativeDialogGlobals = ["alert", "confirm", "prompt"];

module.exports = {
  root: true,
  env: {
    browser: true,
    es2022: true,
    node: true,
  },
  parser: "vue-eslint-parser",
  parserOptions: {
    parser: "@typescript-eslint/parser",
    ecmaVersion: "latest",
    sourceType: "module",
  },
  extends: ["plugin:vue/vue3-essential"],
  rules: {
    "vue/multi-word-component-names": "off",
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
};
