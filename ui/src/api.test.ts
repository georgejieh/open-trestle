import { afterEach, expect, test, vi } from "vitest";
import { wait } from "./api";

afterEach(() => vi.useRealTimers());

function listeners(signal: AbortSignal) {
  const added = vi.spyOn(signal, "addEventListener");
  const removed = vi.spyOn(signal, "removeEventListener");
  return () => added.mock.calls.length - removed.mock.calls.length;
}

test("a wait that times out leaves no abort listener", async () => {
  vi.useFakeTimers();
  const controller = new AbortController();
  const held = listeners(controller.signal);
  for (let round = 0; round < 3; round++) {
    const waiting = wait(1000, controller.signal);
    await vi.advanceTimersByTimeAsync(1000);
    await waiting;
  }
  expect(held()).toBe(0);
});

test("an abort ends the wait and leaves no listener or timer", async () => {
  vi.useFakeTimers();
  const controller = new AbortController();
  const held = listeners(controller.signal);
  const waiting = wait(1000, controller.signal);
  controller.abort();
  await waiting;
  expect(held()).toBe(0);
  expect(vi.getTimerCount()).toBe(0);
});

test("a wait on an aborted signal ends at once", async () => {
  vi.useFakeTimers();
  const controller = new AbortController();
  controller.abort();
  const held = listeners(controller.signal);
  await wait(1000, controller.signal);
  expect(held()).toBe(0);
  expect(vi.getTimerCount()).toBe(0);
});
