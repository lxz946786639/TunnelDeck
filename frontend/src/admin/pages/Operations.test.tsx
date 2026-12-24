import { render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import Operations from "./Operations";
import { RouterProvider } from "../../lib/router";

const mocks = vi.hoisted(() => ({
  listTrash: vi.fn(),
}));

vi.mock("../../api/admin", () => ({
  listLogs: vi.fn(() => Promise.resolve({ items: [] })),
  runDiagnostic: vi.fn(),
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
});
