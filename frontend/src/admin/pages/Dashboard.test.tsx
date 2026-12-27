import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ReactNode } from "react";
import Dashboard from "./Dashboard";
import Operations from "./Operations";
import { RouterProvider } from "../../lib/router";

const mocks = vi.hoisted(() => ({
  trafficSummary: vi.fn(),
  trafficSeries: vi.fn(),
  trafficRanks: vi.fn(),
  listOperations: vi.fn(),
  alerts: [] as Array<Record<string, unknown>>,
  ops: [] as Array<Record<string, unknown>>,
  openOp: vi.fn(),
}));

vi.mock("../../api/admin", () => ({
  trafficSummary: mocks.trafficSummary,
  trafficSeries: mocks.trafficSeries,
  trafficRanks: mocks.trafficRanks,
  listOperations: mocks.listOperations,
  listLogs: vi.fn(),
  runDiagnostic: vi.fn(),
}));
vi.mock("../ConfigStore", () => ({
  useConfig: () => ({
    alerts: mocks.alerts,
    alertsLoading: false,
    alertsError: "",
    refreshAlerts: vi.fn(),
  }),
}));
vi.mock("../Inventory", () => ({
  useInventory: () => ({
    certificates: [],
    users: [],
    online: () => "离线",
    stale: false,
    sample: new Date().toISOString(),
    refresh: vi.fn(),
  }),
}));
vi.mock("../../state/ops", () => ({
  useOps: () => ({ ops: mocks.ops, openOp: mocks.openOp }),
  changeLock: () => undefined,
}));

const jsonOk = (value: unknown) => Promise.resolve(value);
const alert = (index: number) => ({
  id: `alert-${index}`,
  code: `ALERT-${index}`,
  level: "warning",
  fingerprint: `fingerprint-${index}`,
  target_type: "certificate",
  title: `告警 ${index}`,
  summary: `摘要 ${index}`,
  state: "open",
  count: 1,
  last_seen_at: `2026-12-22T01:0${index}:00Z`,
  created_at: `2026-12-22T01:0${index}:00Z`,
});
const operation = (index: number) => ({
  id: `task-${index}`,
  title: `异常任务 ${index}`,
  category: "网络",
  target: "测试",
  initiator: "管理员",
  createdAt: `2026-12-22T01:0${index}:00Z`,
  updatedAt: `2026-12-22T01:0${index}:00Z`,
  status: "failed",
  currentStep: 0,
  attempts: 0,
  steps: [],
});

function renderInRouter(node: ReactNode) {
  return render(<RouterProvider>{node}</RouterProvider>);
}

describe("Dashboard traffic and summary cards", () => {
  beforeEach(() => {
    window.history.replaceState(null, "", window.location.pathname);
    mocks.alerts = [];
    mocks.ops = [];
    mocks.openOp.mockReset();
    mocks.trafficSummary
      .mockReset()
      .mockImplementation(() => jsonOk({ summary: { bytes_in: 0, bytes_out: 0, sessions: 0 } }));
    mocks.trafficSeries.mockReset().mockImplementation(() => jsonOk({ items: [] }));
    mocks.trafficRanks.mockReset().mockImplementation(() => jsonOk({ items: [] }));
    mocks.listOperations.mockReset().mockImplementation(() => jsonOk({ items: [] }));
  });

  it("loads certificate ranks by default and switches to account totals", async () => {
    mocks.trafficRanks.mockImplementation((_window: string, group: string) =>
      jsonOk({
        items: [
          {
            key: `${group}:one`,
            label: group === "user" ? "alice" : "PC-TEST-02",
            subtitle: group === "user" ? "alice" : "td-dev-3d3220c0",
            bytes_in: 100,
            bytes_out: 20,
            sessions: 3,
          },
        ],
      }),
    );
    renderInRouter(<Dashboard />);

    await waitFor(() => expect(mocks.trafficRanks).toHaveBeenCalledWith("day", "certificate", 5));
    expect(await screen.findByText("PC-TEST-02")).toBeInTheDocument();
    expect(screen.getByText("td-dev-3d3220c0")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "用户" }));
    await waitFor(() => expect(mocks.trafficRanks).toHaveBeenLastCalledWith("day", "user", 5));
    expect(await screen.findByText("alice")).toBeInTheDocument();
  });

  it("distinguishes empty traffic from failed traffic requests", async () => {
    const first = renderInRouter(<Dashboard />);
    expect(await screen.findByText("该时段暂无流量数据")).toBeInTheDocument();
    expect(screen.getByText("暂无流量数据")).toBeInTheDocument();
    first.unmount();

    mocks.trafficSeries.mockRejectedValue(new Error("series unavailable"));
    mocks.trafficSummary.mockRejectedValue(new Error("summary unavailable"));
    mocks.trafficRanks.mockRejectedValue(new Error("rank unavailable"));
    renderInRouter(<Dashboard />);
    expect(await screen.findByText("流量数据不可用")).toBeInTheDocument();
    expect(await screen.findByText("流量排行读取失败")).toBeInTheDocument();
  });

  it("limits alerts and failed tasks to five and opens the intended destinations", async () => {
    mocks.alerts = Array.from({ length: 7 }, (_, index) => alert(index + 1));
    mocks.ops = Array.from({ length: 7 }, (_, index) => operation(index + 1));
    renderInRouter(<Dashboard />);

    expect(await screen.findByText("告警 7")).toBeInTheDocument();
    expect(screen.getByText("告警 3")).toBeInTheDocument();
    expect(screen.queryByText("告警 2")).not.toBeInTheDocument();
    expect(screen.getByText("异常任务 7")).toBeInTheDocument();
    expect(screen.getByText("异常任务 3")).toBeInTheDocument();
    expect(screen.queryByText("异常任务 2")).not.toBeInTheDocument();
    fireEvent.click(screen.getByText("告警 7"));
    expect(window.location.hash).toBe("#/admin/alerts?id=alert-7");
    fireEvent.click(screen.getByText("异常任务 7"));
    expect(mocks.openOp).toHaveBeenCalledWith("task-7");

    const moreButtons = screen.getAllByRole("button", { name: "更多" });
    fireEvent.click(moreButtons[0]);
    expect(window.location.hash).toBe("#/admin/alerts");
    fireEvent.click(moreButtons[1]);
    expect(window.location.hash).toBe("#/admin/ops?tab=tasks");

    renderInRouter(<Operations />);
    expect(await screen.findByText("task-1")).toBeInTheDocument();
  });
});
