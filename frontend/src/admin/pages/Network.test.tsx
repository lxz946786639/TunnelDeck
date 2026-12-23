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
  discoverNetwork: vi.fn(),
  runNetworkDiscover: vi.fn(),
  refreshDefaults: vi.fn(),
  refresh: vi.fn(),
}));

vi.mock("../../api/admin", () => ({
  getNetworkDefaults: mocks.getNetworkDefaults,
  saveNetworkDefaults: mocks.saveNetworkDefaults,
  getPoolUsage: mocks.getPoolUsage,
  getNatStatus: mocks.getNatStatus,
  probeHostNat: mocks.probeHostNat,
  applyHostNat: mocks.applyHostNat,
  applyNetworkDefaults: mocks.applyNetworkDefaults,
  discoverNetwork: mocks.discoverNetwork,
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
    serverRoutes: [],
    serverRoutesLoading: false,
    serverRoutesError: "",
    refreshServerRoutes: vi.fn(),
  }),
}));

function setup(probe: unknown) {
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
  mocks.discoverNetwork.mockResolvedValue({ probe });
  mocks.runNetworkDiscover.mockResolvedValue({ probe });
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

  it("retires the default push route field", async () => {
    setup(null);
    expect(await screen.findByText("默认路由与 DNS")).toBeInTheDocument();
    expect(screen.queryByText("默认推送路由（IPv4 CIDR，每行一个）")).not.toBeInTheDocument();
    expect(screen.queryByText("填入默认推送路由")).not.toBeInTheDocument();
    expect(screen.getByText("默认 DNS（每行一个）")).toBeInTheDocument();
    expect(screen.getByText("批准路由范围（每行一个）")).toBeInTheDocument();
  });

  it("shows the compact discovery card and fills defaults from a cached probe", async () => {
    setup({
      exists: true,
      routes: ["172.16.20.0/24"],
      dns: ["114.114.114.114"],
      collected_at: "2026-12-15T14:59:34Z",
      fresh: true,
    });
    expect(await screen.findByText("发现 DNS / 批准范围")).toBeInTheDocument();
    expect(screen.getByText("填入默认 DNS")).toBeInTheDocument();
    expect(screen.getByText("填入批准路由范围")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "填入默认 DNS" }));
    fireEvent.click(screen.getByRole("button", { name: "填入批准路由范围" }));
    fireEvent.click(screen.getByRole("button", { name: "保存默认值" }));
    await waitFor(() => expect(mocks.saveNetworkDefaults).toHaveBeenCalled());
    const saved = mocks.saveNetworkDefaults.mock.calls[0][0] as {
      dns_servers: string[];
      allowed_routes: string[];
    };
    expect(saved.dns_servers).toContain("114.114.114.114");
    expect(saved.allowed_routes).toContain("172.16.20.0/24");
  });

  it("guides to the service configuration page when no cache exists", async () => {
    setup({ exists: false, routes: [], dns: [], fresh: false });
    expect(await screen.findByText("发现 DNS / 批准范围")).toBeInTheDocument();
    expect(
      screen.getByText(/暂无采集缓存，请到“服务配置”页运行自动发现/),
    ).toBeInTheDocument();
  });
});
