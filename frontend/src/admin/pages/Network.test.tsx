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
  ops: [] as { type: string; status: string; updatedAt: string; error_message?: string }[],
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
  useOps: () => ({ refresh: mocks.refresh, ops: mocks.ops }),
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

const routeA = {
  id: "route-a",
  network: "172.16.20.0",
  mask: "255.255.255.0",
  cidr: "172.16.20.0/24",
};
const routeB = {
  id: "route-b",
  network: "192.168.122.0",
  mask: "255.255.255.0",
  cidr: "192.168.122.0/24",
};

type SetupOverrides = {
  probe?: unknown;
  routes?: typeof mocks.configState.serverRoutes;
  natDefaults?: {
    nat_enabled?: boolean;
    forward_enabled?: boolean;
    nat_chain?: string;
    updated_at?: string;
  };
  natActual?: {
    exists?: boolean;
    stale?: boolean;
    forward_enabled?: boolean;
    chain?: string;
    probed_at?: string;
  };
  ops?: { type: string; status: string; updatedAt: string; error_message?: string }[];
};

function setup(overrides: SetupOverrides = {}) {
  mocks.ops = overrides.ops ?? [];
  mocks.configState.serverRoutes = overrides.routes ?? [];
  mocks.configState.serverRoutesLoading = false;
  mocks.configState.serverRoutesError = "";
  mocks.getNetworkDefaults.mockResolvedValue({
    defaults: {
      mode: "split_tunnel",
      dns_servers: ["114.114.114.114"],
      allowed_routes: ["172.16.0.0/16"],
      default_routes: [],
      allowed_dns: [],
      nat_enabled: overrides.natDefaults?.nat_enabled ?? false,
      nat_chain: "TunnelDeck",
      forward_enabled: overrides.natDefaults?.forward_enabled ?? false,
      updated_at: overrides.natDefaults?.updated_at,
    },
  });
  mocks.getPoolUsage.mockResolvedValue({
    pool: {
      pool_id: "pool-1",
      name: "default",
      cidr: "10.8.0.0/24",
      server_address: "10.8.0.1",
      total: 254,
      fixed_used: 3,
      dynamic_used: 5,
      used: 8,
      available: 245,
      usage_ratio: 0.0316,
    },
  });
  mocks.getNatStatus.mockResolvedValue({
    nat: {
      expected: { enabled: false, forward_enabled: false, chain: "TunnelDeck" },
      actual: {
        exists: overrides.natActual?.exists ?? false,
        stale: overrides.natActual?.stale ?? true,
        forward_enabled: overrides.natActual?.forward_enabled ?? false,
        chain: overrides.natActual?.chain ?? "",
        probed_at: overrides.natActual?.probed_at ?? "",
      },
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

  it("splits pool usage into fixed allocations and online dynamic leases", async () => {
    setup();
    expect(await screen.findByText("地址池用量")).toBeInTheDocument();
    expect(screen.getByText("固定 IP 分配记录 + 当前在线会话的动态占用")).toBeInTheDocument();
    const fixed = await screen.findByText("固定分配");
    expect(fixed.parentElement?.querySelector("dd")?.textContent).toBe("3");
    const dynamic = screen.getByText("在线动态");
    expect(dynamic.parentElement?.querySelector("dd")?.textContent).toBe("5");
    const available = screen.getByText("可用");
    expect(available.parentElement?.querySelector("dd")?.textContent).toBe("245");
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

  it("keeps typed newlines in the DNS textareas and saves the parsed lists", async () => {
    setup();
    expect(await screen.findByText("默认路由与 DNS")).toBeInTheDocument();
    const dnsTextarea = (await screen.findByLabelText("默认 DNS（每行一个）")) as HTMLTextAreaElement;
    const allowedTextarea = screen.getByLabelText("批准 DNS 范围（每行一个）") as HTMLTextAreaElement;
    // 行尾回车必须保留在文本域里（此前受控值直接 join 列表，换行被解析-回写
    // 立刻过滤掉，无法换行追加新条目），且解析后的列表要正确进入保存载荷。
    fireEvent.change(dnsTextarea, { target: { value: "114.114.114.114\n223.5.5.5" } });
    fireEvent.change(allowedTextarea, { target: { value: "114.114.114.114\n223.5.5.5" } });
    expect(dnsTextarea.value).toBe("114.114.114.114\n223.5.5.5");
    expect(allowedTextarea.value).toBe("114.114.114.114\n223.5.5.5");
    fireEvent.click(screen.getByRole("button", { name: "保存默认值" }));
    await waitFor(() => expect(mocks.saveNetworkDefaults).toHaveBeenCalled());
    const saved = mocks.saveNetworkDefaults.mock.calls[0][0] as {
      dns_servers: string[];
      allowed_dns: string[];
    };
    expect(saved.dns_servers).toEqual(["114.114.114.114", "223.5.5.5"]);
    expect(saved.allowed_dns).toEqual(["114.114.114.114", "223.5.5.5"]);
  });

  it("selects default push routes from the approved scope and saves them", async () => {
    setup({
      routes: [routeA, routeB],
    });
    expect(await screen.findByText("默认路由与 DNS")).toBeInTheDocument();
    // routeA（172.16.20.0/24）在默认批准范围 172.16.0.0/16 内；勾选 routeB 使其也进入批准范围
    // 批准路由范围列表：routeA 已勾选，routeB 未勾选
    const routeBCheckbox = await screen.findByRole("checkbox", { name: "192.168.122.0/24" });
    fireEvent.click(routeBCheckbox);
    // 默认推送网段列表出现（split_tunnel 模式），候选含批准范围内的 routeA 与 routeB
    expect(screen.getByText("默认推送网段")).toBeInTheDocument();
    // split_tunnel 模式：批准范围列表[0]=routeA(未勾), [1]=routeB(已勾)；
    // 默认推送候选只含批准范围内的项。先勾选 routeA 使其进入批准范围，
    // 再在推送候选里勾选 routeA。
    const scopeCheckboxes = await screen.findAllByRole("checkbox");
    fireEvent.click(scopeCheckboxes[0]);
    // 现在批准范围 = {routeA, routeB}；推送候选出现 routeA、routeB 两项。
    const pushCheckboxes = await screen.findAllByRole("checkbox");
    // 顺序：批准范围[0]=routeA(已勾), [1]=routeB(已勾), 推送候选[2]=routeA, [3]=routeB, NAT[4], 转发[5]
    fireEvent.click(pushCheckboxes[2]);
    fireEvent.click(screen.getByRole("button", { name: "保存默认值" }));
    await waitFor(() => expect(mocks.saveNetworkDefaults).toHaveBeenCalled());
    const saved = mocks.saveNetworkDefaults.mock.calls[0][0] as {
      allowed_routes: string[];
      default_routes: string[];
    };
    expect(saved.allowed_routes).toEqual(
      expect.arrayContaining(["172.16.20.0/24", "192.168.122.0/24"]),
    );
    expect(saved.allowed_routes).toHaveLength(2);
    expect(saved.default_routes).toEqual(["172.16.20.0/24"]);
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

  it("flags disabled NAT and forwarding as an anomaly with impact hints", async () => {
    setup();
    expect(
      await screen.findByText("NAT / 内核转发异常，客户端可能无法访问网络"),
    ).toBeInTheDocument();
    expect(screen.getByText(/NAT 未启用/, { selector: "li" })).toBeInTheDocument();
    expect(screen.getByText(/内核转发未启用/, { selector: "li" })).toBeInTheDocument();
    expect(screen.getByText(/宿主实际状态未知/, { selector: "li" })).toBeInTheDocument();
    // 无任务记录时，宿主与证书应用状态都显示“尚无应用记录”
    expect(screen.getAllByText("尚无应用记录")).toHaveLength(2);
  });

  it("shows healthy state and apply statuses when host matches expected", async () => {
    setup({
      natDefaults: { nat_enabled: true, forward_enabled: true },
      natActual: {
        exists: true,
        stale: false,
        forward_enabled: true,
        chain: "TunnelDeck",
        probed_at: "2026-12-24T05:00:00Z",
      },
      ops: [
        { type: "network_nat_apply", status: "succeeded", updatedAt: "2026-12-24T04:00:00Z" },
        { type: "network_apply", status: "succeeded", updatedAt: "2026-12-24T04:30:00Z" },
      ],
    });
    expect(
      await screen.findByText(
        "NAT 与内核转发均已在宿主机生效，VPN 客户端可正常访问批准网段与出口流量。",
      ),
    ).toBeInTheDocument();
    expect(screen.getByText("NAT 已生效")).toBeInTheDocument();
    expect(screen.getByText("宿主机已与配置同步")).toBeInTheDocument();
    expect(screen.getByText("已应用")).toBeInTheDocument();
  });

  it("marks host state as failed when the last apply task failed", async () => {
    setup({
      natDefaults: { nat_enabled: true, forward_enabled: true },
      natActual: {
        exists: false,
        stale: false,
        forward_enabled: true,
        chain: "",
        probed_at: "2026-12-24T05:00:00Z",
      },
      ops: [
        {
          type: "network_nat_apply",
          status: "failed",
          updatedAt: "2026-12-24T04:00:00Z",
          error_message: "docker socket unavailable",
        },
      ],
    });
    expect(
      await screen.findByText("NAT / 内核转发异常，客户端可能无法访问网络"),
    ).toBeInTheDocument();
    expect(screen.getByText(/宿主机上规则未生效/, { selector: "li" })).toBeInTheDocument();
    expect(screen.getByText("上次应用失败")).toBeInTheDocument();
    expect(screen.getByText("docker socket unavailable")).toBeInTheDocument();
  });

  it("warns when defaults changed after the last certificate apply", async () => {
    setup({
      natDefaults: { nat_enabled: true, forward_enabled: true, updated_at: "2026-12-24T06:00:00Z" },
      natActual: {
        exists: true,
        stale: false,
        forward_enabled: true,
        chain: "TunnelDeck",
        probed_at: "2026-12-24T05:00:00Z",
      },
      ops: [
        { type: "network_nat_apply", status: "succeeded", updatedAt: "2026-12-24T04:00:00Z" },
        { type: "network_apply", status: "succeeded", updatedAt: "2026-12-24T04:30:00Z" },
      ],
    });
    expect(await screen.findByText("已应用，之后默认值有更新未重新应用")).toBeInTheDocument();
  });

  it("blocks saving when the NAT chain name is invalid", async () => {
    setup();
    expect(await screen.findByText("NAT 规则链")).toBeInTheDocument();
    const input = screen.getByLabelText("NAT 规则链");
    fireEvent.change(input, { target: { value: "bad;chain" } });
    expect(
      screen.getByText("只允许字母、数字、下划线和连字符，长度 1-28 位。"),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "保存默认值" })).toBeDisabled();
  });

  it("blocks reserved chain names that would wipe host firewall rules", async () => {
    setup();
    expect(await screen.findByText("NAT 规则链")).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("NAT 规则链"), { target: { value: "POSTROUTING" } });
    expect(await screen.findByText(/会清空并删除它，破坏宿主防火墙规则/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "保存默认值" })).toBeDisabled();
  });

  it("falls back to the default chain name when the NAT chain is left empty", async () => {
    setup();
    expect(await screen.findByText("NAT 规则链")).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("NAT 规则链"), { target: { value: "" } });
    fireEvent.click(screen.getByRole("button", { name: "保存默认值" }));
    await waitFor(() => expect(mocks.saveNetworkDefaults).toHaveBeenCalled());
    const payload = mocks.saveNetworkDefaults.mock.calls[0][0];
    expect(payload.nat_chain).toBe("TunnelDeck");
  });

  it("guards the host-apply button while the form is dirty", async () => {
    setup();
    expect(await screen.findByText("NAT 规则链")).toBeInTheDocument();
    // 切换「启用 NAT」制造未保存修改（defaults 与 savedDefaults 不一致）
    fireEvent.click(screen.getByRole("checkbox", { name: "启用 NAT（地址伪装）" }));
    fireEvent.click(screen.getByRole("button", { name: "应用到宿主机" }));
    expect(await screen.findByText("存在未保存的修改")).toBeInTheDocument();
    expect(mocks.applyHostNat).not.toHaveBeenCalled();
  });

  it("guards the cert-apply button while the form is dirty", async () => {
    setup();
    expect(await screen.findByText("NAT 规则链")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("checkbox", { name: "启用 NAT（地址伪装）" }));
    fireEvent.click(screen.getByRole("button", { name: "应用到证书" }));
    expect(await screen.findByText("存在未保存的修改")).toBeInTheDocument();
    expect(mocks.applyNetworkDefaults).not.toHaveBeenCalled();
  });

  it("guards the probe button while the form is dirty", async () => {
    setup();
    expect(await screen.findByText("NAT 规则链")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("checkbox", { name: "启用 NAT（地址伪装）" }));
    fireEvent.click(screen.getByRole("button", { name: "检测实际状态" }));
    expect(await screen.findByText("存在未保存的修改")).toBeInTheDocument();
    expect(mocks.probeHostNat).not.toHaveBeenCalled();
  });

  it("saves from the guard dialog and closes it without applying", async () => {
    setup();
    expect(await screen.findByText("NAT 规则链")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("checkbox", { name: "启用 NAT（地址伪装）" }));
    fireEvent.click(screen.getByRole("button", { name: "应用到宿主机" }));
    expect(await screen.findByText("存在未保存的修改")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("checkbox", { name: /我已了解未保存的修改将丢失/ }));
    fireEvent.click(screen.getByRole("button", { name: "保存修改" }));
    await waitFor(() => expect(mocks.saveNetworkDefaults).toHaveBeenCalled());
    await waitFor(() =>
      expect(screen.queryByText("存在未保存的修改")).not.toBeInTheDocument(),
    );
    // 保存后不自动续跑应用，需用户再点一次
    expect(mocks.applyHostNat).not.toHaveBeenCalled();
  });

  it("opens the normal apply confirm when the form is not dirty", async () => {
    setup();
    expect(await screen.findByText("NAT 规则链")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "应用到宿主机" }));
    expect(await screen.findByText("应用 NAT 到宿主机")).toBeInTheDocument();
    expect(screen.queryByText("存在未保存的修改")).not.toBeInTheDocument();
  });
});
