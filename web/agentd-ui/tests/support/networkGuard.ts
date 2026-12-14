// Unit tests never reach a network. A request that was not replaced by a mock
// is refused here, recorded against the test that was running and reported by
// the hooks in setupTests.ts, so the test fails instead of printing a jsdom
// error nobody can trace.
//
// Three layers, outermost first: fetch and XMLHttpRequest refuse with the
// method and address, which is what a test author needs to find the missing
// mock. Below them every socket the worker opens is refused, which is what
// makes the claim true for any other client (WebSocket, EventSource polyfills,
// a library using node:http).
import net from "node:net";
import { expect, onTestFinished } from "vitest";

export interface NetworkCall {
  via: "fetch" | "xhr" | "socket";
  target: string;
  test: string;
}

const calls: NetworkCall[] = [];
const permitted = new Set<string>();
const xhrTargets = new WeakMap<
  XMLHttpRequest,
  { method: string; address: string }
>();
let installed = false;

function currentTest(): string {
  return expect.getState().currentTestName ?? "(outside a test)";
}

function record(via: NetworkCall["via"], target: string): Error {
  calls.push({ via, target, test: currentTest() });
  return new Error(
    `Unexpected network call in a unit test: ${via} ${target}. Mock the API module that makes it.`,
  );
}

function parseAddress(address: string) {
  try {
    return new URL(address, globalThis.location?.href);
  } catch {
    return undefined;
  }
}

function isPermitted(address: string): boolean {
  const url = parseAddress(address);
  return url?.protocol === "http:" && permitted.has(url.host);
}

function safeTarget(method: string, address: string): string {
  const url = parseAddress(address);
  return (
    method.toUpperCase() +
    " " +
    (url ? url.origin + url.pathname : "(invalid URL)")
  );
}

/**
 * Lets the calling spec file reach one loopback fixture server. Only the
 * opt-in integration specs call this, with the address their runner gave them.
 */
export function permitLoopbackFixture(endpoint: string) {
  const url = new URL(endpoint);
  if (
    url.protocol !== "http:" ||
    url.hostname !== "127.0.0.1" ||
    url.port === "" ||
    url.origin !== endpoint
  ) {
    throw new Error(`A fixture endpoint must be http://127.0.0.1:<port>`);
  }
  onTestFinished(() => {
    permitted.delete(url.host);
  });
  permitted.add(url.host);
}

/** Returns the refused calls seen since the last time this was asked. */
export function takeUnexpectedNetworkCalls(): NetworkCall[] {
  return calls.splice(0);
}

export function describeNetworkCalls(seen: NetworkCall[]): string {
  const lines = seen.map(
    (call) => `  ${call.via} ${call.target} (during: ${call.test})`,
  );
  return [
    "Unit tests must not use the network. Mock the API module instead:",
    ...lines,
  ].join("\n");
}

function requestAddress(input: RequestInfo | URL): string {
  if (typeof input === "string") return input;
  if (input instanceof URL) return input.href;
  return input.url;
}

function socketTarget(args: unknown[]): string {
  // net.connect hands Socket.connect one array holding the options.
  const first = Array.isArray(args[0]) ? args[0][0] : args[0];
  if (typeof first === "number") {
    const host = typeof args[1] === "string" ? args[1] : "localhost";
    return `${host}:${first}`;
  }
  if (typeof first === "string") return first;
  if (first && typeof first === "object") {
    const options = first as { host?: string; port?: number; path?: string };
    if (options.path) return options.path;
    return `${options.host ?? "localhost"}:${options.port ?? ""}`;
  }
  return "(unknown)";
}

export function installNetworkGuard() {
  if (installed) return;
  installed = true;

  const realFetch = globalThis.fetch;
  globalThis.fetch = ((input: RequestInfo | URL, init?: RequestInit) => {
    const address = requestAddress(input);
    if (isPermitted(address)) return realFetch(input, init);
    const method =
      init?.method ?? (input instanceof Request ? input.method : "GET");
    return Promise.reject(record("fetch", safeTarget(method, address)));
  }) as typeof fetch;

  const xhr = XMLHttpRequest.prototype;
  const realOpen = xhr.open;
  const realSend = xhr.send;
  xhr.open = function (
    this: XMLHttpRequest,
    method: string,
    url: string | URL,
    ...rest: unknown[]
  ) {
    xhrTargets.set(this, { method, address: String(url) });
    return (realOpen as (...args: unknown[]) => void).call(
      this,
      method,
      url,
      ...rest,
    );
  } as typeof xhr.open;
  xhr.send = function (this: XMLHttpRequest, body) {
    const { method, address } = xhrTargets.get(this) ?? {
      method: "?",
      address: "",
    };
    if (isPermitted(address)) return realSend.call(this, body);
    throw record("xhr", safeTarget(method, address));
  };

  const socket = net.Socket.prototype;
  const realConnect = socket.connect;
  socket.connect = function (this: net.Socket, ...args: unknown[]) {
    const target = socketTarget(args);
    if (permitted.has(target)) {
      return (realConnect as (...a: unknown[]) => net.Socket).apply(this, args);
    }
    const refusal = record("socket", target);
    queueMicrotask(() => this.destroy(refusal));
    return this;
  } as typeof socket.connect;
}
