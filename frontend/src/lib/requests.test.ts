import { describe, expect, it, vi } from "vitest";
import { LatestRequest } from "./requests";

describe("LatestRequest", () => {
  it("aborts the previous request and rejects stale completions", () => {
    const requests = new LatestRequest();
    const first = requests.start();
    const second = requests.start();
    expect(first.signal.aborted).toBe(true);
    expect(first.isLatest()).toBe(false);
    expect(second.isLatest()).toBe(true);
    requests.cancel();
    expect(second.signal.aborted).toBe(true);
    expect(second.isLatest()).toBe(false);
  });
});
