export class LatestRequest {
  private controller: AbortController | null = null;
  private version = 0;

  start() {
    this.controller?.abort();
    const controller = new AbortController();
    const version = ++this.version;
    this.controller = controller;
    return {
      signal: controller.signal,
      isLatest: () => version === this.version && !controller.signal.aborted,
    };
  }

  cancel() {
    this.version++;
    this.controller?.abort();
    this.controller = null;
  }
}

export function isAbortError(error: unknown) {
  return error instanceof DOMException && error.name === "AbortError";
}

/** Run a non-overlapping poll only while the page is visible. */
export function startVisiblePolling(task: () => void | Promise<void>, intervalMs: number) {
  let stopped = false;
  let running = false;
  let timer: number | null = null;

  const schedule = (delay = intervalMs) => {
    if (stopped) return;
    if (timer !== null) window.clearTimeout(timer);
    timer = window.setTimeout(() => void run(), delay);
  };

  const run = async () => {
    if (stopped || running) return;
    if (document.visibilityState !== "visible") {
      schedule(intervalMs);
      return;
    }
    running = true;
    try {
      await task();
    } catch {
      // 轮询任务自行处理并展示错误；这里只保证循环不中断、不泄漏 rejection。
    } finally {
      running = false;
      schedule(intervalMs);
    }
  };

  const onVisibility = () => {
    if (document.visibilityState !== "visible" || stopped || running) return;
    if (timer !== null) window.clearTimeout(timer);
    timer = null;
    void run();
  };

  document.addEventListener("visibilitychange", onVisibility);
  schedule(intervalMs);
  return () => {
    stopped = true;
    if (timer !== null) window.clearTimeout(timer);
    document.removeEventListener("visibilitychange", onVisibility);
  };
}
