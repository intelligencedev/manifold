import { flushPromises } from "@vue/test-utils";
import { expect, it, vi } from "vitest";
import { TranscriptionQueue } from "@/lib/realtime/transcriptionQueue";
import { transcribeRealtimeAudio } from "@/api/realtime";
import { apiClient } from "@/api/clientCore";

vi.mock("@/api/clientCore", () => ({ apiClient: { post: vi.fn() } }));
vi.mock("@/lib/audioUpload", () => ({ audioUploadPayload: async () => ({}) }));

it("keeps at most three turns, dispatches in order and releases slots on failure", async () => {
  const order: number[] = [];
  const failed = vi.fn();
  const queue = new TranscriptionQueue(failed);
  for (const id of [1, 2, 3, 4]) {
    expect(
      queue.offer(async () => {
        order.push(id);
        if (id === 2) throw new Error("speech failed");
      }),
    ).toBe(id !== 4);
  }
  await flushPromises();
  expect(order).toEqual([1, 2, 3]);
  expect(failed).toHaveBeenCalledTimes(1);
  expect(queue.offer(async () => {})).toBe(true);
});

it("aborts the active upload and drops pending turns without blocking the next call", async () => {
  const queue = new TranscriptionQueue(vi.fn());
  const pending = vi.fn();
  const next = vi.fn();
  const post = vi.mocked(apiClient.post);
  let finish!: () => void;
  post.mockImplementationOnce(
    () =>
      new Promise((resolve) => {
        finish = () => resolve({ data: { text: "late" } });
      }),
  );
  queue.offer(async (signal) => {
    await transcribeRealtimeAudio(new Blob(), signal);
  });
  queue.offer(pending);
  await flushPromises();
  const signal = post.mock.calls[0][2]?.signal;
  expect(signal?.aborted).toBe(false);
  queue.cancel();
  expect(signal?.aborted).toBe(true);
  queue.offer(next);
  await flushPromises();
  expect(next).toHaveBeenCalledOnce();
  finish();
  await flushPromises();
  expect(pending).not.toHaveBeenCalled();
});
