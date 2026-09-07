interface StreamConfig {
  baseURL: string;
  token: string;
}

interface StreamsWindow {
  go?: {
    desktop?: { Streams?: { GetConfig(): Promise<StreamConfig | null> } };
  };
}

// SSE must bypass Wails' buffering Windows asset response writer. Credentials
// come from an origin-checked native binding and live only in this request.
export async function fetchDesktopStream(
  path: string,
  init: RequestInit,
  fetchImpl: typeof fetch = fetch,
): Promise<Response> {
  const binding =
    typeof window !== "undefined" &&
    document.documentElement.dataset.host === "desktop"
      ? (window as StreamsWindow).go?.desktop?.Streams
      : undefined;
  const config = await binding?.GetConfig();
  if (!config) return fetchImpl(path, init);

  const base = new URL(config.baseURL);
  const target = new URL(path, base);
  if (
    base.protocol !== "http:" ||
    !/^(127\.\d+\.\d+\.\d+|\[::1\])$/.test(base.hostname) ||
    base.username ||
    base.password ||
    target.origin !== base.origin ||
    !path.startsWith("/") ||
    path.startsWith("//") ||
    !config.token
  ) {
    throw new Error("Invalid desktop stream configuration");
  }
  const headers = new Headers(init.headers);
  headers.set("X-Manifold-Desktop-Token", config.token);
  return fetchImpl(target.href, {
    ...init,
    headers,
    credentials: "omit",
    mode: "cors",
    redirect: "error",
  });
}
