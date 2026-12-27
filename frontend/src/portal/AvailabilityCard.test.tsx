import { render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import AvailabilityCard from "./AvailabilityCard";

const mocks = vi.hoisted(() => ({ myEndpointMonitor: vi.fn() }));
vi.mock("../api/portal", () => ({ myEndpointMonitor: mocks.myEndpointMonitor }));

const enabledStats = {
  total_checks: 3,
  ok_checks: 3,
  availability_percent: 100,
  last_check: { checked_at: "2026-12-26T15:02:00Z", ok: true, latency_ms: 12 },
  recent: [
    { checked_at: "2026-12-26T15:02:00Z", ok: true, latency_ms: 12 },
    { checked_at: "2026-12-26T15:01:00Z", ok: true, latency_ms: 9 },
    { checked_at: "2026-12-26T15:00:00Z", ok: true, latency_ms: 11 },
  ],
};

describe("Portal AvailabilityCard", () => {
  beforeEach(() => {
    mocks.myEndpointMonitor.mockReset();
  });

  it("renders the monitor panel when monitoring is enabled", async () => {
    mocks.myEndpointMonitor.mockResolvedValue({
      enabled: true,
      window_days: 7,
      stats: enabledStats,
    });
    render(<AvailabilityCard />);
    expect(await screen.findByText("100.00%")).toBeInTheDocument();
    expect(screen.getByText("可用性 · 近 7 天")).toBeInTheDocument();
    expect(screen.getByText("共 3 次探测，成功 3 次")).toBeInTheDocument();
    expect(screen.getByText("最近探测：成功 · 延迟 12ms")).toBeInTheDocument();
    expect(screen.getByText("近 3 次记录")).toBeInTheDocument();
    expect(screen.getByText("30 秒后刷新")).toBeInTheDocument();
    expect(screen.getByRole("img", { name: "最近探测记录条" })).toBeInTheDocument();
    expect(screen.getByText("PAST")).toBeInTheDocument();
    expect(screen.getByText("NOW")).toBeInTheDocument();
  });

  it("shows the waiting hint when enabled but no checks exist yet", async () => {
    mocks.myEndpointMonitor.mockResolvedValue({
      enabled: true,
      window_days: 7,
      stats: {
        total_checks: 0,
        ok_checks: 0,
        availability_percent: null,
        last_check: null,
        recent: [],
      },
    });
    render(<AvailabilityCard />);
    expect(await screen.findByText("监控已启用，等待首次探测结果…")).toBeInTheDocument();
  });

  it("renders nothing when monitoring is disabled", async () => {
    mocks.myEndpointMonitor.mockResolvedValue({ enabled: false, window_days: 7, stats: null });
    const { container } = render(<AvailabilityCard />);
    await waitFor(() => expect(mocks.myEndpointMonitor).toHaveBeenCalledTimes(1));
    expect(container).toBeEmptyDOMElement();
  });

  it("renders nothing when the request fails", async () => {
    mocks.myEndpointMonitor.mockRejectedValue(new Error("boom"));
    const { container } = render(<AvailabilityCard />);
    await waitFor(() => expect(mocks.myEndpointMonitor).toHaveBeenCalledTimes(1));
    expect(container).toBeEmptyDOMElement();
  });
});
