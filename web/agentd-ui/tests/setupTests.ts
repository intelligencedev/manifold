import "@testing-library/jest-dom/vitest";
import { config, enableAutoUnmount } from "@vue/test-utils";
import { VueQueryPlugin, QueryClient } from "@tanstack/vue-query";
import { createPinia, getActivePinia, setActivePinia } from "pinia";
import type { App } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import { afterAll, afterEach, beforeEach, vi } from "vitest";

import {
  describeConsoleMessages,
  installConsoleGuard,
  takeConsoleMessages,
} from "./support/consoleGuard";
import {
  describeNetworkCalls,
  installNetworkGuard,
  takeUnexpectedNetworkCalls,
} from "./support/networkGuard";

installNetworkGuard();
installConsoleGuard();

function failOnLeaks() {
  const problems: string[] = [];
  const calls = takeUnexpectedNetworkCalls();
  if (calls.length > 0) problems.push(describeNetworkCalls(calls));
  const messages = takeConsoleMessages();
  if (messages.length > 0) problems.push(describeConsoleMessages(messages));
  if (problems.length > 0) throw new Error(problems.join("\n\n"));
}

// Hooks run in reverse order of registration. These are registered first so
// they run after a spec's own hooks and after the teardown below: a request or
// warning produced while a test is torn down still fails that test.
afterEach(failOnLeaks);
afterAll(failOnLeaks);

// No test runs inside the desktop window, so every test gets the fake bridge.
vi.mock("@/lib/native", () => import("./support/native"));

// Components under test link to pages all over the app. Every address
// resolves here, so a link renders without the test declaring its route.
const router = createRouter({
  history: createMemoryHistory(),
  routes: [{ path: "/:path(.*)*", component: { render: () => null } }],
});

// One client for the spec file, emptied after every test. A failed request is
// not retried: a retry would fire seconds later, inside some other test.
export const queryClient = new QueryClient({
  defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
});

// Every test starts with empty stores. A spec that wants its own instance
// calls setActivePinia in its own beforeEach; mounted components follow.
setActivePinia(createPinia());
const activePinia = {
  install(app: App) {
    app.use(getActivePinia()!);
  },
};

beforeEach(async () => {
  setActivePinia(createPinia());
  await router.replace("/");
});

// Teardown no spec has to remember, and that still happens when a test fails:
// components unmount (ending their watchers, listeners and streams), cached
// and in-flight queries are dropped, and fake timers give way to real ones.
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.unstubAllEnvs();
  vi.restoreAllMocks();
});
afterEach(() => {
  queryClient.clear();
});
enableAutoUnmount(afterEach);

if (!globalThis.ResizeObserver) {
  globalThis.ResizeObserver = class ResizeObserver {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as typeof ResizeObserver;
}

if (!HTMLElement.prototype.scrollTo) {
  HTMLElement.prototype.scrollTo = () => {};
}

function createStorageMock(): Storage {
  const store = new Map<string, string>();
  return {
    get length() {
      return store.size;
    },
    clear() {
      store.clear();
    },
    getItem(key: string) {
      return store.has(key) ? store.get(key)! : null;
    },
    key(index: number) {
      return Array.from(store.keys())[index] ?? null;
    },
    removeItem(key: string) {
      store.delete(key);
    },
    setItem(key: string, value: string) {
      store.set(key, String(value));
    },
  } as Storage;
}

if (
  !globalThis.localStorage ||
  typeof globalThis.localStorage.clear !== "function"
) {
  Object.defineProperty(globalThis, "localStorage", {
    value: createStorageMock(),
    configurable: true,
  });
}

if (
  !globalThis.sessionStorage ||
  typeof globalThis.sessionStorage.clear !== "function"
) {
  Object.defineProperty(globalThis, "sessionStorage", {
    value: createStorageMock(),
    configurable: true,
  });
}

beforeEach(() => {
  if (!document.getElementById("chat-session-panel-host")) {
    const host = document.createElement("div");
    host.id = "chat-session-panel-host";
    document.body.append(host);
  }
});

afterEach(() => {
  document.getElementById("chat-session-panel-host")?.remove();
});

config.global.plugins = [
  ...(config.global.plugins ?? []),
  activePinia,
  router,
  [VueQueryPlugin, { queryClient }],
];
