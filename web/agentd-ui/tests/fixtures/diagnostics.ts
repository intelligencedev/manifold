import type { Snapshot, EventPage } from "../../src/api/diagnostics";

export function snapshotFixture(): Snapshot {
  const counts = {
    input: 90,
    output: 30,
    cached: 12,
    reasoning: 6,
    attempts: 6,
  };
  const runs = { ended: 36, success: 30, failed: 2, timeout: 1, cancelled: 3 };
  const firstVisible = { samples: 21, medianSeconds: 1.5, p95Seconds: 4.3 };
  return {
    asOf: "2026-12-13T23:59:59Z",
    requestedStart: "2026-12-12T23:59:59Z",
    start: "2026-12-13T00:00:00Z",
    resolutionSeconds: 1800,
    coverage: { minutes: 1440, sampled: 1410 },
    partial: true,
    persistent: true,
    degraded: false,
    dropped: 0,
    queued: 0,
    bytes: 59897,
    runs,
    successRate: 30 / 33,
    firstVisible,
    measured: counts,
    estimated: {
      input: 140,
      output: 300,
      cached: 0,
      reasoning: 0,
      attempts: 2,
    },
    missingUsage: 3,
    providers: [{ provider: "local", ...counts }],
    browserGrants: 2,
    browser: [
      {
        driver: "chrome",
        action: "read",
        ...runs,
        ...firstVisible,
        partial: 4,
        stale: 1,
      },
    ],
    tools: [{ class: "files", ...runs, ...firstVisible }],
    queue: { queued: 1, running: 0, waiting: 0 },
    memory: null,
    points: Array.from({ length: 48 }, (_, i) => ({
      at: new Date(Date.UTC(2026, 11, 13, 0, i * 30)).toISOString(),
      observed: i !== 20,
      coverage: { minutes: 30, sampled: i === 20 ? 0 : 30 },
      runs:
        i === 47
          ? runs
          : { ended: 0, success: 0, failed: 0, timeout: 0, cancelled: 0 },
      firstVisible:
        i === 47
          ? firstVisible
          : { samples: 0, medianSeconds: null, p95Seconds: null },
    })),
  };
}
export function pageFixture(): EventPage {
  return {
    events: Array.from({ length: 6 }, (_, index) => ({
      time: new Date(Date.UTC(2026, 11, 13, 23, 50 - index)).toISOString(),
      event_id: "ev_" + index,
      event: "run.ended",
      message: "Run ended.",
      run_id: "run_" + index,
      outcome: "success",
      duration_ms: 1200,
      prompt: "private prompt marker",
    })),
    partial: false,
  };
}
