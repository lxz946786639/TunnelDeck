import { render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import Operations from "./Operations";
import { RouterProvider } from "../../lib/router";

const mocks = vi.hoisted(() => ({
  listTrash: vi.fn(),
  getServiceStatus: vi.fn(),
  runDiagnostic: vi.fn(),
}));

vi.mock("../../api/admin", () => ({
  listLogs: vi.fn(() => Promise.resolve({ items: [] })),
  getServiceStatus: mocks.getServiceStatus,
  runDiagnostic: mocks.runDiagnostic,
  listTrash: mocks.listTrash,
  purgeTrash: vi.fn(),
  restoreTrash: vi.fn(),
}));

vi.mock("../../state/ops", () => ({
  useOps: () => ({ ops: [], openOp: vi.fn() }),
  changeLock: () => false,
}));

vi.mock("../Inventory", () => ({
  useInventory: () => ({ sample: new Date().toISOString(), stale: false }),
}));

vi.mock("./Maintenance", () => ({
  default: () => null,
  MaintenanceAction: () => null,
}));

beforeEach(() => {
  window.location.hash = "";
  mocks.listTrash.mockReset().mockResolvedValue({ items: [], next_cursor: null });
  mocks.getServiceStatus.mockReset().mockResolvedValue({
    online: true,
    version: "2.6.14",
    sessions: 2,
    pid: 42,
    uptime: "3:12:45",
    device: "tun0",
    virtual_address: "10.9.8.0 255.255.255.0",
    checked_at: new Date().toISOString(),
  });
  mocks.runDiagnostic
    .mockReset()
    .mockImplementation((check: string) =>
      Promise.resolve({ check, status: "ok", details: { database: "ready" } }),
    );
});

describe("Operations navigation", () => {
  it("opens the embedded recycle bin from the trash query", async () => {
    window.location.hash = "#/admin/ops?tab=trash";

    render(
      <RouterProvider>
        <Operations />
      </RouterProvider>,
    );

    expect(screen.getByRole("tab", { name: "回收站" })).toHaveAttribute("aria-selected", "true");
    expect(await screen.findByText("回收站为空")).toBeInTheDocument();
    expect(mocks.listTrash).toHaveBeenCalled();
  });

  it("keeps the task query mapped to the operations tab", () => {
    window.location.hash = "#/admin/ops?tab=tasks";

    render(
      <RouterProvider>
        <Operations />
      </RouterProvider>,
    );

    expect(screen.getByRole("tab", { name: "操作任务" })).toHaveAttribute("aria-selected", "true");
  });

  it("probes real OpenVPN, agent and database status on the health tab", async () => {
    window.location.hash = "#/admin/ops";

    render(
      <RouterProvider>
        <Operations />
      </RouterProvider>,
    );

    expect(await screen.findAllByText("健康")).toHaveLength(3);
    expect(mocks.getServiceStatus).toHaveBeenCalled();
    expect(mocks.runDiagnostic).toHaveBeenCalledWith("agent_health");
    expect(mocks.runDiagnostic).toHaveBeenCalledWith("database_backup_status");
    expect(screen.getByText(/版本 2\.6\.14/)).toBeInTheDocument();
  });
});
