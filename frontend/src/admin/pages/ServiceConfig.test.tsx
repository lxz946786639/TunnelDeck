import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ToastProvider } from "../../ds/overlay";
import type { ApiHostProbeResult, ApiServerRoute } from "../../api/types";
import ServiceConfig from "./ServiceConfig";

const mocks = vi.hoisted(() => ({
  getServiceStatus: vi.fn(),
  getServerConfigDetail: vi.fn(),
  listServerRoutes: vi.fn(),
  createServerRoute: vi.fn(),
  importServerRoutes: vi.fn(),
  deleteServerRoute: vi.fn(),
  discoverNetwork: vi.fn(),
  runNetworkDiscover: vi.fn(),
  listServerConfigRevisions: vi.fn(),
  deleteServerConfigRevision: vi.fn(),
  previewServerConfig: vi.fn(),
  applyServerConfig: vi.fn(),
  rollbackServerConfig: vi.fn(),
  getServerConfigDefaults: vi.fn(),
  refresh: vi.fn(),
  refreshServerRoutes: vi.fn(),
}));

vi.mock("../../api/admin", () => ({
  getServiceStatus: mocks.getServiceStatus,
  getServerConfigDetail: mocks.getServerConfigDetail,
  listServerRoutes: mocks.listServerRoutes,
  createServerRoute: mocks.createServerRoute,
  importServerRoutes: mocks.importServerRoutes,
  deleteServerRoute: mocks.deleteServerRoute,
  discoverNetwork: mocks.discoverNetwork,
  runNetworkDiscover: mocks.runNetworkDiscover,
  listServerConfigRevisions: mocks.listServerConfigRevisions,
  deleteServerConfigRevision: mocks.deleteServerConfigRevision,
  getServerConfigDefaults: mocks.getServerConfigDefaults,
  previewServerConfig: mocks.previewServerConfig,
  applyServerConfig: mocks.applyServerConfig,
  rollbackServerConfig: mocks.rollbackServerConfig,
}));

vi.mock("../../state/ops", () => ({
  useOps: () => ({ refresh: mocks.refresh }),
  useRefreshOnOpsComplete: (cb: () => void) => {
    void cb;
  },
}));

vi.mock("../ConfigStore", () => ({
  useConfig: () => ({
    refreshServerRoutes: mocks.refreshServerRoutes,
  }),
}));

const routeFixture = {
  id: "11111111-1111-1111-1111-111111111111",
  network: "172.16.20.0",
  mask: "255.255.255.0",
  created_at: "2026-12-15T14:59:34Z",
  updated_at: "2026-12-15T14:59:34Z",
};

function setup(
  overrides: {
    probe?: ApiHostProbeResult;
    routes?: ApiServerRoute[];
  } = {},
) {
  mocks.getServiceStatus.mockResolvedValue({
    online: true,
    version: "OpenVPN 2.6.14",
    sessions: 2,
    pid: 255453,
    uptime: "22小时43分钟",
    device: "tun1",
    virtual_address: "10.8.0.0/255.255.255.0",
    checked_at: "2026-12-23T00:00:00Z",
  });
  mocks.getServerConfigDetail.mockResolvedValue({
    lines: ["# 基础配置项", "port 1194", "proto tcp"],
    total: 3,
  });
  mocks.listServerRoutes.mockResolvedValue({
    routes: overrides.routes ?? [routeFixture],
  });
  mocks.createServerRoute.mockResolvedValue({ route: routeFixture });
  mocks.importServerRoutes.mockResolvedValue({ imported: [routeFixture], count: 1 });
  mocks.deleteServerRoute.mockResolvedValue({ deleted: true, id: routeFixture.id });
  mocks.discoverNetwork.mockResolvedValue({
    probe: overrides.probe ?? {
      exists: true,
      routes: ["172.16.20.0/24"],
      dns: ["114.114.114.114"],
      collected_at: "2026-12-15T14:59:34Z",
      fresh: true,
    },
  });
  mocks.runNetworkDiscover.mockResolvedValue({
    probe: {
      exists: true,
      routes: ["172.16.20.0/24"],
      dns: ["114.114.114.114"],
      collected_at: "2026-12-23T00:00:00Z",
      fresh: true,
    },
  });
  mocks.listServerConfigRevisions.mockResolvedValue({
    items: [
      {
        id: "22222222-2222-2222-2222-222222222222",
        version: 2,
        state: "applied",
        values: { protocol: "tcp", port: 1194 },
        created_at: "2026-12-22T09:53:00Z",
        applied_at: "2026-12-22T09:53:00Z",
      },
      {
        id: "33333333-3333-3333-3333-333333333333",
        version: 3,
        state: "draft",
        values: { protocol: "tcp", port: 1194, max_clients: 253 },
        created_at: "2026-12-23T10:00:00Z",
        applied_at: null,
      },
    ],
  });
  mocks.deleteServerConfigRevision.mockResolvedValue({
    ok: true,
    id: "33333333-3333-3333-3333-333333333333",
  });
  mocks.previewServerConfig.mockResolvedValue({
    revision_id: "33333333-3333-3333-3333-333333333333",
  });
  mocks.applyServerConfig.mockResolvedValue({ operation_id: "op-1" });
  mocks.rollbackServerConfig.mockResolvedValue({ operation_id: "op-2" });
  mocks.getServerConfigDefaults.mockResolvedValue({ values: {} });
  render(
    <ToastProvider>
      <ServiceConfig />
    </ToastProvider>,
  );
}

describe("ServiceConfig page", () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it("renders the service information card from /server/status", async () => {
    setup();
    expect(await screen.findByText("服务信息")).toBeInTheDocument();
    expect(await screen.findByText("在线")).toBeInTheDocument();
    expect(screen.getByText("255453")).toBeInTheDocument();
    expect(screen.getByText("tun1")).toBeInTheDocument();
    expect(screen.getByText("1194/tcp")).toBeInTheDocument();
    expect(screen.getByText("22小时43分钟")).toBeInTheDocument();
    expect(screen.getByText("10.8.0.0/255.255.255.0")).toBeInTheDocument();
  });

  it("renders the route table and opens the create-route modal", async () => {
    setup();
    expect(await screen.findByText("路由信息")).toBeInTheDocument();
    expect(screen.getByText("172.16.20.0")).toBeInTheDocument();
    expect(screen.getByText("255.255.255.0")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "新增路由" }));
    expect((await screen.findAllByText("新增路由")).length).toBeGreaterThan(0);
    fireEvent.change(screen.getByPlaceholderText("172.16.20.0/24"), {
      target: { value: "172.16.10.0/24" },
    });
    fireEvent.click(screen.getByRole("button", { name: "添加" }));
    await waitFor(() => expect(mocks.createServerRoute).toHaveBeenCalledWith("172.16.10.0/24"));
    await waitFor(() => expect(mocks.listServerRoutes).toHaveBeenCalledTimes(2));
    // 路由变更后应同步共享的 ConfigStore，网络管理页无需刷新即可看到新路由。
    await waitFor(() => expect(mocks.refreshServerRoutes).toHaveBeenCalled());
  });

  it("shows the built-in default for max_clients when the server has none", async () => {
    setup();
    expect(await screen.findByText("服务参数")).toBeInTheDocument();
    // 当前生效版本未配置 max_clients，表单应展示默认值 253。
    expect(screen.getByLabelText("客户端上限")).toHaveValue("253");
  });

  it("defaults client-to-client to enabled when the server has none", async () => {
    setup();
    expect(await screen.findByText("服务参数")).toBeInTheDocument();
    // 当前生效版本未配置 client_to_client，表单应默认展示"开启"。
    expect(screen.getByLabelText("客户端互访")).toHaveValue("true");
  });

  it("seeds the virtual subnet field from the live status and submits edits", async () => {
    setup();
    expect(await screen.findByText("服务参数")).toBeInTheDocument();
    // 历史生效版本没有 server 字段：表单应回退展示服务状态里的实时虚拟地址。
    const input = screen.getByLabelText("虚拟地址网段");
    expect(input).toHaveValue("10.8.0.0/255.255.255.0");
    expect(input).toBeEnabled();
    fireEvent.change(input, { target: { value: "10.9.0.0/255.255.255.0" } });
    fireEvent.click(screen.getByRole("button", { name: "预检并生成版本" }));
    await waitFor(() =>
      expect(mocks.previewServerConfig).toHaveBeenCalledWith(
        expect.objectContaining({ server: "10.9.0.0/255.255.255.0" }),
      ),
    );
  });

  it("uses field labels in the changed summary instead of raw keys", async () => {
    setup();
    expect(await screen.findByText("服务参数")).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("虚拟地址网段"), {
      target: { value: "10.9.0.0/255.255.255.0" },
    });
    // 卡片内的修改摘要使用中文标签，不出现内部 key "server"。
    expect(screen.getByText("已修改 1 项：虚拟地址网段")).toBeInTheDocument();
    expect(screen.queryByText(/已修改 1 项：server/)).not.toBeInTheDocument();
  });

  it("warns about a subnet change without the reissue notice", async () => {
    setup();
    expect(await screen.findByText("服务参数")).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("虚拟地址网段"), {
      target: { value: "10.9.0.0/255.255.255.0" },
    });
    fireEvent.click(screen.getByRole("button", { name: "预检并生成版本" }));
    expect(await screen.findByText("包含影响客户端连接的关键参数")).toBeInTheDocument();
    // 网段变更的 .ovpn 不需要重发：逐字段影响说明在，"重新签发"结语不在。
    expect(screen.getAllByText(/客户端重连即生效/).length).toBeGreaterThan(0);
    expect(
      screen.queryByText(/应用后需要重新签发或下载客户端配置才能恢复连接/),
    ).not.toBeInTheDocument();
  });

  it("shows the reissue notice when the listen protocol changes", async () => {
    setup();
    expect(await screen.findByText("服务参数")).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("监听协议"), { target: { value: "udp" } });
    fireEvent.click(screen.getByRole("button", { name: "预检并生成版本" }));
    expect(await screen.findByText("包含影响客户端连接的关键参数")).toBeInTheDocument();
    expect(
      await screen.findByText(/应用后需要重新签发或下载客户端配置才能恢复连接/),
    ).toBeInTheDocument();
  });

  it("does not flag fields missing from the applied revision as modified", async () => {
    setup();
    expect(await screen.findByText("服务参数")).toBeInTheDocument();
    // 回归：当前生效版本缺少 max_clients 时，未做任何编辑不应提示“已修改”。
    expect(screen.queryByText(/已修改/)).not.toBeInTheDocument();
    // 用户真正修改参数后，修改提示照常出现。
    fireEvent.change(screen.getByLabelText("监听协议"), { target: { value: "udp" } });
    expect(await screen.findByText(/预检通过后确认应用/)).toBeInTheDocument();
  });

  it("deletes a route after the confirm dialog", async () => {
    setup();
    expect(await screen.findByText("路由信息")).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole("button", { name: "删除" })[0]);
    expect(await screen.findByText("删除服务端路由")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("checkbox"));
    fireEvent.click(screen.getByRole("button", { name: "删除路由" }));
    await waitFor(() => expect(mocks.deleteServerRoute).toHaveBeenCalledWith(routeFixture.id));
  });

  it("opens the configuration history dialog with the revision table", async () => {
    setup();
    expect(await screen.findByText("服务信息")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "配置版本历史" }));
    expect((await screen.findAllByText("配置版本历史")).length).toBeGreaterThan(0);
    expect(screen.getByText("v2")).toBeInTheDocument();
    expect(screen.getByText("已应用")).toBeInTheDocument();
  });

  it("deletes a draft revision from the history dialog after confirmation", async () => {
    setup();
    expect(await screen.findByText("服务信息")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "配置版本历史" }));
    await screen.findByText("v3");
    // 仅草稿行有删除入口，已应用行没有。
    expect(screen.getAllByRole("button", { name: "删除此版本" })).toHaveLength(1);
    fireEvent.click(screen.getByRole("button", { name: "删除此版本" }));
    expect(await screen.findByText("删除草稿版本")).toBeInTheDocument();
    // ConfirmDialog 在路由对话框之后渲染，取最后一个 dialog 作用域操作。
    const dialogs = screen.getAllByRole("dialog");
    const confirmDialog = dialogs[dialogs.length - 1];
    fireEvent.click(within(confirmDialog).getByRole("checkbox"));
    fireEvent.click(within(confirmDialog).getByRole("button", { name: "删除" }));
    await waitFor(() =>
      expect(mocks.deleteServerConfigRevision).toHaveBeenCalledWith(
        "33333333-3333-3333-3333-333333333333",
      ),
    );
    // 删除成功后列表应重新加载。
    await waitFor(() => expect(mocks.listServerConfigRevisions).toHaveBeenCalledTimes(2));
  });

  it("clears the preview banner when the previewed draft revision is deleted", async () => {
    setup();
    expect(await screen.findByText("服务信息")).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("监听协议"), { target: { value: "udp" } });
    fireEvent.click(screen.getByRole("button", { name: "预检并生成版本" }));
    expect(await screen.findByText("预检通过，已生成配置版本")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "配置版本历史" }));
    await screen.findByText("v3");
    fireEvent.click(screen.getByRole("button", { name: "删除此版本" }));
    const dialogs = screen.getAllByRole("dialog");
    const confirmDialog = dialogs[dialogs.length - 1];
    fireEvent.click(within(confirmDialog).getByRole("checkbox"));
    fireEvent.click(within(confirmDialog).getByRole("button", { name: "删除" }));
    await waitFor(() =>
      expect(mocks.deleteServerConfigRevision).toHaveBeenCalledWith(
        "33333333-3333-3333-3333-333333333333",
      ),
    );
    // 被删的正是当前预检版本时，预检条应失效。
    await waitFor(() =>
      expect(screen.queryByText("预检通过，已生成配置版本")).not.toBeInTheDocument(),
    );
  });

  it("opens the server configuration detail dialog with numbered lines", async () => {
    setup();
    expect(await screen.findByText("服务信息")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "服务器配置详情" }));
    expect((await screen.findAllByText("服务器配置详情")).length).toBeGreaterThan(0);
    expect(await screen.findByText("port 1194")).toBeInTheDocument();
    expect(screen.getByText("proto tcp")).toBeInTheDocument();
  });

  it("keeps deployment-fixed fields read-only and invalidates stale previews", async () => {
    setup();
    expect(await screen.findByText("服务信息")).toBeInTheDocument();

    expect(screen.getByLabelText("监听端口")).toBeDisabled();
    expect(screen.getByLabelText("拓扑")).toBeDisabled();
    expect(screen.getByLabelText("拓扑")).toHaveValue("subnet");
    expect(screen.getByLabelText("重复 CN")).toBeDisabled();

    fireEvent.change(screen.getByLabelText("监听协议"), { target: { value: "udp" } });
    fireEvent.click(screen.getByRole("button", { name: "预检并生成版本" }));
    expect(await screen.findByText(/新版本已登记/)).toBeInTheDocument();
    expect(mocks.previewServerConfig).toHaveBeenCalledWith(
      expect.objectContaining({ protocol: "udp", topology: "subnet" }),
    );

    fireEvent.change(screen.getByLabelText("监听协议"), { target: { value: "tcp" } });
    expect(screen.queryByText(/新版本已登记/)).not.toBeInTheDocument();
  });

  it("imports selected discovered routes from the discovery dialog", async () => {
    setup({
      probe: {
        exists: true,
        routes: ["172.16.30.0/24"],
        dns: ["114.114.114.114"],
        collected_at: "2026-12-15T14:59:34Z",
        fresh: true,
      },
    });
    expect(await screen.findByText("路由信息")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "自动发现" }));
    expect((await screen.findAllByText("自动发现宿主机路由 / DNS")).length).toBeGreaterThan(0);
    expect(await screen.findByText("检测网络路由")).toBeInTheDocument();
    const checkbox = await screen.findByRole("checkbox");
    await waitFor(() => expect(checkbox).toBeChecked());
    fireEvent.click(screen.getByRole("button", { name: /导入选中路由/ }));
    await waitFor(() => expect(mocks.importServerRoutes).toHaveBeenCalledWith(["172.16.30.0/24"]));
    await waitFor(() => expect(mocks.listServerRoutes).toHaveBeenCalledTimes(2));
  });

  it("marks exact duplicates as already existing and unchecks them by default", async () => {
    setup({
      probe: {
        exists: true,
        routes: ["172.16.20.0/24", "172.16.30.0/24"],
        dns: ["114.114.114.114"],
        collected_at: "2026-12-15T14:59:34Z",
        fresh: true,
      },
    });
    expect(await screen.findByText("路由信息")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "自动发现" }));
    expect(await screen.findByText("采集结果新鲜")).toBeInTheDocument();
    expect(await screen.findByText("已存在")).toBeInTheDocument();
    const checkboxes = await waitFor(() => {
      const all = screen.getAllByRole("checkbox");
      expect(all).toHaveLength(2);
      return all;
    });
    expect(checkboxes[0]).not.toBeChecked();
    await waitFor(() => expect(checkboxes[1]).toBeChecked());
  });

  it("warns about overlapping segments but still allows importing them", async () => {
    setup({
      probe: {
        exists: true,
        routes: ["172.16.20.0/25"],
        dns: ["114.114.114.114"],
        collected_at: "2026-12-15T14:59:34Z",
        fresh: true,
      },
    });
    expect(await screen.findByText("路由信息")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "自动发现" }));
    expect(await screen.findByText("重叠")).toBeInTheDocument();
    const checkbox = await waitFor(() => {
      const all = screen.getAllByRole("checkbox");
      expect(all).toHaveLength(1);
      return all[0];
    });
    await waitFor(() => expect(checkbox).toBeChecked());
    fireEvent.click(screen.getByRole("button", { name: /导入选中路由/ }));
    await waitFor(() => expect(mocks.importServerRoutes).toHaveBeenCalledWith(["172.16.20.0/25"]));
  });
});
