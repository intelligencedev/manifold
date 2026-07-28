import { computed, ref } from "vue";

// The desktop shell runs the UI inside a WKWebView whose WKUIDelegate does not
// implement the JavaScript alert/confirm/prompt panels. There, window.confirm()
// resolves to false without ever showing a dialog, so every "are you sure?"
// action silently does nothing. These helpers render an in-app dialog instead
// and behave identically in the browser and in the desktop app.

export type DialogKind = "alert" | "confirm" | "prompt";

export interface DialogOptions {
  title?: string;
  confirmLabel?: string;
  cancelLabel?: string;
  destructive?: boolean;
  defaultValue?: string;
}

export interface DialogRequest {
  id: number;
  kind: DialogKind;
  message: string;
  title: string;
  confirmLabel: string;
  cancelLabel: string;
  destructive: boolean;
  defaultValue: string;
  resolve: (value: boolean | string | null) => void;
}

const queue = ref<DialogRequest[]>([]);
let nextId = 1;

export const activeDialog = computed<DialogRequest | null>(
  () => queue.value[0] ?? null,
);

function open(
  kind: DialogKind,
  message: string,
  options: DialogOptions,
): Promise<boolean | string | null> {
  return new Promise((resolve) => {
    queue.value = [
      ...queue.value,
      {
        id: nextId++,
        kind,
        message,
        title: options.title ?? defaultTitle(kind),
        confirmLabel: options.confirmLabel ?? "OK",
        cancelLabel: options.cancelLabel ?? "Cancel",
        destructive: options.destructive ?? false,
        defaultValue: options.defaultValue ?? "",
        resolve,
      },
    ];
  });
}

function defaultTitle(kind: DialogKind): string {
  switch (kind) {
    case "alert":
      return "Notice";
    case "prompt":
      return "Input required";
    default:
      return "Confirm";
  }
}

// settle removes the head request and hands its result to the awaiting caller.
export function settleActiveDialog(value: boolean | string | null): void {
  const [current, ...rest] = queue.value;
  if (!current) return;
  queue.value = rest;
  current.resolve(value);
}

export async function alertDialog(
  message: string,
  options: DialogOptions = {},
): Promise<void> {
  await open("alert", message, { confirmLabel: "OK", ...options });
}

export async function confirmDialog(
  message: string,
  options: DialogOptions = {},
): Promise<boolean> {
  const value = await open("confirm", message, options);
  return value === true;
}

export async function promptDialog(
  message: string,
  options: DialogOptions = {},
): Promise<string | null> {
  const value = await open("prompt", message, options);
  return typeof value === "string" ? value : null;
}
