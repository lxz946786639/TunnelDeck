import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ToastProvider } from "../../ds/overlay";
import Network from "./Network";

const mocks = vi.hoisted(() => ({
  getNetworkDefaults: vi.fn(),
  saveNetworkDefaults: vi.fn(),
  getPoolUsage: vi.fn(),
  getNatStatus: vi.fn(),
  probeHostNat: vi.fn(),
  applyHostNat: vi.fn(),
  applyNetworkDefaults: vi.fn(),
  runNetworkDiscover: vi.fn(),
  refreshDefaults: vi.fn(),
  refresh: vi.fn(),
  configState: {
    serverRoutes: [] as { id: string; network: string; mask: string; cidr: string }[],
    serverRoutesLoading: false,
    serverRoutesError: "",
  },
}));

vi.mock("../../api/admin", () => ({
  getNetworkDefaults: mocks.getNetworkDefaults,
  saveNetworkDefaults: mocks.saveNetworkDefaults,
  getPoolUsage: mocks.getPoolUsage,
  getNatStatus: mocks.getNatStatus,
  probeHostNat: mocks.probeHostNat,
  applyHostNat: mocks.applyHostNat,
  applyNetworkDefaults: mocks.applyNetworkDefaults,
  runNetworkDiscover: mocks.runNetworkDiscover,
}));

vi.mock("../../state/ops", () => ({
  useOps: () => ({ refresh: mocks.refresh }),
  useRefreshOnOpsComplete: (cb: () => void) => {
    void cb;
  },
}));

vi.mock("../ConfigStore", () => ({
  useConfig: () => ({
    defaults: null,
    defaultsError: "",
    refreshDefaults: mocks.refreshDefaults,
    serverRoutes: mocks.configState.serverRoutes,
    serverRoutesLoading: mocks.configState.serverRoutesLoading,
    serverRoutesError: mocks.configState.serverRoutesError,
    refreshServerRoutes: vi.fn(),
  }),
}));

const routeA = { id: "route-a", network: "172.16.20.0", mask: "255.255.255.0", cidr: "172.16.20.0/24" };
const routeB = { id: "route-b", network: "192.168.122.0", mask: "255.255.255.0", cidr: "192.168.122.0/24" };

function setup(overrides: { probe?: unknown; routes?: typeof mocks.configState.serverRoutes } = {}) {
  mocks.configState.serverRoutes = overrides.routes ?? [];
  mocks.configState.serverRoutesLoading = false;
  mocks.configState.serverRoutesError = "";
  mocks.getNetworkDefaults.mockResolvedValue({
    defaults: {
      mode: "split_tunnel",
      dns_servers: ["114.114.114.114"],
      allowed_routes: ["172.16.0.0/16"],
      allowed_dns: [],
      nat_enabled: false,
      nat_chain: "TunnelDeck",
      forward_enabled: false,
    },
  });
  mocks.getPoolUsage.mockResolvedValue({
    pool: {
      pool_id: "pool-1",
      name: "default",
      cidr: "10.8.0.0/24",
      total: 252,
      used: 1,
      available: 251,
      usage_ratio: 0.004,
    },
  });
  mocks.getNatStatus.mockResolvedValue({
    nat: {
      expected: { enabled: false, forward_enabled: false, chain: "TunnelDeck" },
      actual: { exists: false, stale: true, forward_enabled: false, chain: "", probed_at: "" },
    },
  });
  mocks.runNetworkDiscover.mockResolvedValue({ probe: overrides.probe });
  mocks.saveNetworkDefaults.mockResolvedValue({ ok: true });
  render(
    <ToastProvider>
      <Network />
    </ToastProvider>,
  );
}

describe("Network page", () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it("shows the approved route scope as a checklist of server routes", async () => {
    setup({
      routes: [routeA, routeB],
    });
    expect(await screen.findByText("默认路由与 DNS")).toBeInTheDocument();
    expect(screen.getByText("批准路由范围")).toBeInTheDocument();
    expect(screen.getByText("172.16.20.0/24")).toBeInTheDocument();
    expect(screen.getByText("192.168.122.0/24")).toBeInTheDocument();
    // 默认推送路由字段已退役；发现 DNS / 批准范围卡片已移除
    expect(screen.queryByText("默认推送路由（IPv4 CIDR，每行一个）")).not.toBeInTheDocument();
    expect(screen.queryByText("填入默认推送路由")).not.toBeInTheDocument();
    expect(screen.queryByText("发现 DNS / 批准范围")).not.toBeInTheDocument();
    expect(screen.queryByText("填入批准路由范围")).not.toBeInTheDocument();
  });

  it("saves only the checked server routes as the approved route scope", async () => {
    setup({
      routes: [routeA, routeB],
    });
    expect(await screen.findByText("默认路由与 DNS")).toBeInTheDocument();
    const checkboxes = await screen.findAllByRole("checkbox");
    fireEvent.click(checkboxes[0]);
    fireEvent.click(screen.getByRole("button", { name: "保存默认值" }));
    await waitFor(() => expect(mocks.saveNetworkDefaults).toHaveBeenCalled());
    const saved = mocks.saveNetworkDefaults.mock.calls[0][0] as {
      allowed_routes: string[];
    };
    expect(saved.allowed_routes).toEqual(["172.16.20.0/24"]);
  });

  it("fills the default DNS from a live host probe", async () => {
    setup({
      probe: {
        exists: true,
        routes: [],
        dns: ["223.5.5.5", "114.114.114.114"],
        collected_at: "2026-12-23T00:00:00Z",
        fresh: true,
      },
    });
    expect(await screen.findByText("默认路由与 DNS")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "自动获取并填入DNS" }));
    await waitFor(() => expect(mocks.runNetworkDiscover).toHaveBeenCalled());
    const textarea = (await screen.findByLabelText("默认 DNS（每行一个）")) as HTMLTextAreaElement;
    await waitFor(() => expect(textarea.value).toContain("223.5.5.5"));
    await waitFor(() => expect(textarea.value).toContain("114.114.114.114"));
    fireEvent.click(screen.getByRole("button", { name: "保存默认值" }));
    await waitFor(() => expect(mocks.saveNetworkDefaults).toHaveBeenCalled());
    const saved = mocks.saveNetworkDefaults.mock.calls[0][0] as {
      dns_servers: string[];
    };
    expect(saved.dns_servers).toContain("223.5.5.5");
    expect(saved.dns_servers).toContain("114.114.114.114");
  });

  it("warns when the probe returns no DNS", async () => {
    setup({
      probe: {
        exists: true,
        routes: [],
        dns: [],
        collected_at: "2026-12-23T00:00:00Z",
        fresh: true,
      },
    });
    expect(await screen.findByText("默认路由与 DNS")).toBeInTheDocument();
    const textarea = screen.getByLabelText("默认 DNS（每行一个）") as HTMLTextAreaElement;
    fireEvent.click(screen.getByRole("button", { name: "自动获取并填入DNS" }));
    await waitFor(() => expect(mocks.runNetworkDiscover).toHaveBeenCalled());
    await waitFor(() =>
      expect(screen.getByText("未采集到 DNS，请检查宿主网络后重试。")).toBeInTheDocument(),
    );
    expect(textarea.value).toBe("114.114.114.114");
  });
});