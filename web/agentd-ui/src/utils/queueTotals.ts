import type { DurableQueueStats } from "@/api/durable";
export function queueTotals(queues: DurableQueueStats[]) {
  return queues.reduce(
    (acc, queue) => {
      acc.queued += queue.queued;
      acc.running += queue.running;
      acc.waiting += queue.waiting;
      acc.completed += queue.completed;
      acc.failed += queue.failed;
      acc.cancelled += queue.cancelled;
      return acc;
    },
    {
      queued: 0,
      running: 0,
      waiting: 0,
      completed: 0,
      failed: 0,
      cancelled: 0,
    },
  );
}
