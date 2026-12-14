import { apiClient } from "@/api/clientCore";
import { expect, it, vi } from "vitest";

// The one test that loads a real view through the router's own lazy import.
//
// The view is imported here first on purpose. Compiling the chat view's module
// graph is nearly all of the time this navigation takes (about 0.7 s on an idle
// machine, more than twice that beside other builds, against a few milliseconds
// for the navigation itself), and it used to happen inside the test's time
// limit. Loading it with the file leaves the limit to measure the navigation.
import ChatView from "@/views/ChatView.vue";
import router from "@/router";

it("loads the chat view behind the root redirect", async () => {
  vi.spyOn(apiClient, "get").mockResolvedValue({ data: { ready: true } });
  await router.push("/");

  const route = router.currentRoute.value;
  expect(route.name).toBe("chat");
  // The router swaps its `() => import(...)` for what the import resolved to.
  expect(route.matched.at(-1)?.components?.default).toBe(ChatView);
});
