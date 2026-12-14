import type { Page } from "@playwright/test";

type Methods = Record<string, (...args: any[]) => unknown>;

const callObject = 0;
const browserObject = 9;

/**
 * Makes a page believe it is in the desktop window. The real Wails runtime and
 * generated bindings run in the page; only the native end of their HTTP calls
 * is replaced, by methods named "Service.Method".
 */
export async function useDesktop(
  page: Page,
  path: string,
  methods: Methods = {},
): Promise<{
  openedURLs: string[];
  emit(name: string, data: unknown): Promise<void>;
}> {
  const openedURLs: string[] = [];
  await page.route(`**${path}`, async (route) => {
    // A page like /specialists also matches the suffix of /api/specialists.
    // Only rewrite navigation documents. Leave all API requests to the fixture.
    if (
      !route.request().isNavigationRequest() ||
      route.request().resourceType() !== "document"
    )
      return route.fallback();
    const response = await route.fetch();
    const body = (await response.text()).replace(
      "<html",
      '<html data-host="desktop"',
    );
    await route.fulfill({ response, body });
  });
  await page.route("**/wails/**", async (route) => {
    const request = route.request();
    if (!request.url().endsWith("/wails/runtime")) {
      await route.fulfill({ status: 404 });
      return;
    }
    const { object, args } = request.postDataJSON();
    if (object === browserObject) openedURLs.push(args.url);
    if (object !== callObject) {
      await route.fulfill({ json: {} });
      return;
    }
    const name = args.methodName
      .split("/")
      .pop()
      .replace(/^[^.]+\./, "");
    const result = await methods[name]?.(...args.args);
    await route.fulfill({ json: result ?? null });
  });
  return {
    openedURLs,
    emit: (name, data) =>
      page.evaluate(
        (event) => {
          const { _wails } = window as unknown as {
            _wails: { dispatchWailsEvent(event: unknown): void };
          };
          _wails.dispatchWailsEvent(event);
        },
        { name, data },
      ),
  };
}
