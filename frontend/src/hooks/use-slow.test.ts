import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useSlow } from "./use-slow";

describe("useSlow", () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it("turns true only after the wait is long, and resets when it ends", () => {
    const { result, rerender } = renderHook(({ pending }) => useSlow(pending, 4000), {
      initialProps: { pending: true },
    });

    act(() => vi.advanceTimersByTime(3999));
    expect(result.current).toBe(false);

    act(() => vi.advanceTimersByTime(1));
    expect(result.current).toBe(true);

    rerender({ pending: false });
    expect(result.current).toBe(false);

    // A new request starts counting again.
    rerender({ pending: true });
    expect(result.current).toBe(false);
  });
});
