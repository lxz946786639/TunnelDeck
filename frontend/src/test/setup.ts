import "@testing-library/jest-dom/vitest";
import { cleanup } from "@testing-library/react";
import { afterEach, vi } from "vitest";

class StubEventSource {
  static readonly CONNECTING = 0;
  static readonly OPEN = 1;
  static readonly CLOSED = 2;
  readyState = StubEventSource.OPEN;
  onerror: ((event: Event) => void) | null = null;
  onopen: ((event: Event) => void) | null = null;
  onmessage: ((event: MessageEvent) => void) | null = null;
  constructor(
    public url: string,
    public init?: EventSourceInit,
  ) {}
  addEventListener() {}
  removeEventListener() {}
  close() {
    this.readyState = StubEventSource.CLOSED;
  }
}

Object.defineProperty(globalThis, "EventSource", {
  writable: true,
  configurable: true,
  value: StubEventSource,
});
Object.defineProperty(window, "scrollTo", { writable: true, value: vi.fn() });
afterEach(() => cleanup());
