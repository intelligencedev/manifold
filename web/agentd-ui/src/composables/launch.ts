import { nextTick } from "vue";
import { apiClient } from "@/api/clientCore";

// Leave a missing observation when the router or transport fails. Startup
// never waits for diagnostics, and reloads are deduplicated by the host.
export async function reportLaunch(ready: Promise<void>): Promise<void> {
  try {
    await Promise.all([apiClient.post("/desktop/launch/mounted"), ready]);
    await nextTick();
    await new Promise<void>((resolve) => {
      requestAnimationFrame(() => requestAnimationFrame(() => resolve()));
    });
    await apiClient.post("/desktop/launch/interactive");
  } catch {
    // No route, request or server error text belongs in diagnostic logs.
  }
}
