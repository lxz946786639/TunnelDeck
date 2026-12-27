import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import CertificateAssets from "./CertificateAssets";
import { RouterProvider } from "../../lib/router";

const defaultAllowedRoutes = ["10.8.0.0/24", "10.9.0.0/24", "192.168.10.0/24"];

const mocks = vi.hoisted(() => ({
  certificates: [] as Array<Record<string, unknown>>,
  requests: [] as Array<Record<string, unknown>>,
  networkDefaults: {
    mode: "full_tunnel",
    dns_servers: [],
    allowed_routes: ["10.8.0.0/24", "10.9.0.0/24", "192.168.10.0/24"],
    default_routes: [],
    allowed_dns: [],
    nat_enabled: true,
    nat_chain: "TunnelDeck",
    forward_enabled: true,
  },
  refreshDefaults: vi.fn(),
  refresh: vi.fn(),
  listCertificateRequests: vi.fn(),
  reviewCertificateRequest: vi.fn(),
  getCertificateAssetRoutingPolicy: vi.fn(),
  getCertificateAssetIPAllocation: vi.fn(),
  getCertificateVpnCredential: vi.fn(),
  getPoolAvailable: vi.fn(),
  openOp: vi.fn(),
  getTempCertificateSettings: vi.fn(),
  saveTempCertificateSettings: vi.fn(),
  upsertOperation: vi.fn(),
  canRevoke: vi.fn(() => true),
  // 与 Inventory 真实门禁保持一致：续期仅允许已过期证书；轮换允许
  // 有效/即将到期/已过期。
  canRenew: (d: { unissued?: boolean; certStatus?: string }) =>
    !d.unissued && d.certStatus === "expired",
  canRotate: (d: { unissued?: boolean; certStatus?: string }) =>
    !d.unissued && ["valid", "expiring", "expired"].includes(d.certStatus ?? ""),
  setCenterOpen: vi.fn(),
}));

vi.mock("../Inventory", () => ({
  useInventory: () => ({
    users: [],
    certificates: mocks.certificates,
    refresh: mocks.refresh,
  }),
  expiring: (d: { certStatus?: string; notAfter?: string }) =>
    ["valid", "expiring"].includes(d.certStatus ?? "") &&
    !!d.notAfter &&
    Date.parse(d.notAfter) <= Date.now() + 30 * 86400000,
  canRenew: mocks.canRenew,
  canRotate: mocks.canRotate,
  canRevoke: mocks.canRevoke,
  canDelete: () => true,
  // 与 Inventory 真实门禁保持一致：仅有效/即将到期证书提供下载。
  canDownload: (d: { certStatus?: string }) => ["valid", "expiring"].includes(d.certStatus ?? ""),
  dueSoon: (d: { certStatus?: string; notAfter?: string }) =>
    ["valid", "expiring"].includes(d.certStatus ?? "") &&
    !!d.notAfter &&
    Date.parse(d.notAfter) <= Date.now() + 30 * 86400000,
  // 过滤用例需要真实下拉：渲染为原生 select，aria-label 与真实 Filter 一致
  Filter: ({ label, value, set, options }: {
    label: string;
    value: string;
    set: (v: string) => void;
    options: Array<string | { value: string; label: string }>;
  }) => (
    <select aria-label={label} value={value} onChange={(e) => set(e.target.value)}>
      <option value="">{label}</option>
      {options.map((o) => {
        const opt = typeof o === "string" ? { value: o, label: o } : o;
        return (
          <option key={opt.value} value={opt.value}>
            {opt.label}
          </option>
        );
      })}
    </select>
  ),
  Cert: () => null,
}));

vi.mock("../IssueWizard", () => ({
  default: () => null,
  issuable: () => false,
}));

vi.mock("../PolicyForm", () => ({
  PolicyAdjust: () => null,
  PolicyHistory: () => null,
  PolicyEditor: () => null,
  PolicyFacts: () => null,
  Prechecks: () => null,
}));

vi.mock("../ConfigStore", () => ({
  useConfig: () => ({
    defaults: mocks.networkDefaults,
    defaultsLoading: false,
    defaultsError: "",
    refreshDefaults: mocks.refreshDefaults,
    serverRoutes: [],
  }),
}));

vi.mock("../../state/systemSettings", () => ({
  useSystemSettings: () => ({ certificate_limit_per_user: 3, password_min_length: 6 }),
  invalidateSystemSettings: vi.fn(),
}));

vi.mock("../../state/ops", () => ({
  useOps: () => ({
    openOp: mocks.openOp,
    upsertOperation: mocks.upsertOperation,
    setCenterOpen: mocks.setCenterOpen,
  }),
  useRefreshOnOpsComplete: (cb: () => void) => {
    void cb;
  },
}));

vi.mock("../../api/admin", () => ({
  listCertificateRequests: mocks.listCertificateRequests,
  reviewCertificateRequest: mocks.reviewCertificateRequest,
  getCertificateAssetRoutingPolicy: mocks.getCertificateAssetRoutingPolicy,
  getCertificateAssetIPAllocation: mocks.getCertificateAssetIPAllocation,
  getCertificateVpnCredential: mocks.getCertificateVpnCredential,
  getPoolAvailable: mocks.getPoolAvailable,
  getTempCertificateSettings: mocks.getTempCertificateSettings,
  saveTempCertificateSettings: mocks.saveTempCertificateSettings,
  getCertificateAssetTimeline: vi.fn(() =>
    Promise.resolve({
      certificate: {
        id: "c-1",
        name: "n",
        platform: "Windows",
        state: "active",
        created_at: "2026-01-01T00:00:00Z",
      },
      requests: [],
      audits: [],
      operations: [],
      versions: [],
    }),
  ),
}));

const baseCert = {
  id: "c-1",
  userId: "u-1",
  name: "临时工作电脑",
  certificateType: "temp",
  platform: "Windows",
  certificateId: "cert-1",
  certCN: "zhangsan-Ab12Cd",
  certSerial: "TD-12345678",
  certStatus: "valid",
  notBefore: "2026-01-01T00:00:00Z",
  notAfter: "2027-12-21T00:00:00Z",
  fixedIp: null,
  configReady: true,
  unissued: false,
  failed: false,
  disconnected: false,
  memo: "",
  certificateState: "active",
  vpnUsername: "zhangsan-Ab12Cd",
  vpnCredentialState: "active",
  policy: { mode: "split_tunnel", route_cidrs: ["10.8.0.0/24"], dns_servers: [], inherited: false },
};

const baseRequest = {
  id: "r-1",
  user_id: "u-1",
  certificate_id: "c-1",
  kind: "new_certificate",
  certificate_name: "工作电脑",
  platform: "Windows",
  reason: "办公需要",
  validity_days: 365,
  fixed_ip: "",
  vpn_credential_mode: "auto",
  credential_delivery_ready: false,
  state: "pending",
  created_at: "2026-02-01T09:00:00Z",
};

beforeEach(() => {
  mocks.networkDefaults.allowed_routes = [...defaultAllowedRoutes];
  mocks.certificates = [];
  mocks.requests = [];
  mocks.listCertificateRequests.mockResolvedValue({ items: [baseRequest] });
  mocks.reviewCertificateRequest.mockResolvedValue({ ok: true, state: "rejected" });
  mocks.getCertificateAssetRoutingPolicy.mockResolvedValue({ active_policy: null, revisions: [] });
  mocks.getCertificateAssetIPAllocation.mockResolvedValue({ allocated: false });
  mocks.getCertificateVpnCredential.mockResolvedValue({ credential: { exists: false } });
  mocks.getTempCertificateSettings.mockResolvedValue({
    settings: {
      temp_cert_enabled: true,
      temp_cert_allowed_routes: ["10.8.0.0/24"],
      temp_cert_validity_hours: 12,
      temp_cert_limit_per_user: 2,
    },
  });
  mocks.saveTempCertificateSettings.mockResolvedValue({ ok: true });
  mocks.canRevoke.mockReturnValue(true);
  mocks.getPoolAvailable.mockResolvedValue({
    pool: { name: "default", cidr: "10.8.0.0/24", server_address: "10.8.0.1" },
    available: ["10.8.0.2", "10.8.0.3"],
    next: "10.8.0.2",
  });
});

async function openRejectModal() {
  render(<CertificateAssets />);
  // 默认展示证书列表 tab，申请数据加载后需先切换到签发申请 tab 才渲染申请行
  fireEvent.click(screen.getByRole("tab", { name: /签发申请/ }));
  await screen.findByText("工作电脑");
  fireEvent.click(await screen.findByRole("button", { name: "拒绝" }));
  await screen.findByText("拒绝证书申请 · 工作电脑");
}

async function openApproveModal() {
  render(<CertificateAssets />);
  fireEvent.click(screen.getByRole("tab", { name: /签发申请/ }));
  await screen.findByText("工作电脑");
  fireEvent.click(await screen.findByRole("button", { name: "审批" }));
  await screen.findByText("审批证书申请 · 工作电脑");
}

describe("admin certificate request review modal", () => {
  it("opens the operations recycle bin from the header shortcut", () => {
    window.location.hash = "#/admin/certificates";

    render(
      <RouterProvider>
        <CertificateAssets />
      </RouterProvider>,
    );

    fireEvent.click(screen.getByRole("button", { name: "回收站" }));
    expect(window.location.hash).toBe("#/admin/ops?tab=trash");
  });

  it("opens the reject modal with read-only request information", async () => {
    await openRejectModal();
    expect(
      screen.getByText(
        "拒绝后证书将标记为「已拒绝签发」且不可使用；管理员可在证书列表对该证书重新签发。拒绝必须填写审批信息。",
      ),
    ).toBeInTheDocument();
    expect(screen.getByText("申请信息")).toBeInTheDocument();
    // 申请列表行与弹窗摘要各出现一次，只要求弹窗内可见
    expect(screen.getAllByText("办公需要").length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText("系统自动生成")).toBeInTheDocument();
  });

  it("disables the reject button while the review note is empty", async () => {
    await openRejectModal();
    const button = screen.getByRole("button", { name: "确认拒绝" });
    expect(button).toBeDisabled();
    fireEvent.change(screen.getByPlaceholderText(/请说明拒绝原因/), {
      target: { value: "申请信息不完整" },
    });
    await waitFor(() => expect(button).toBeEnabled());
  });

  it("submits the rejection with the review note", async () => {
    await openRejectModal();
    fireEvent.change(screen.getByPlaceholderText(/请说明拒绝原因/), {
      target: { value: "申请信息不完整" },
    });
    fireEvent.click(screen.getByRole("button", { name: "确认拒绝" }));
    await waitFor(() =>
      expect(mocks.reviewCertificateRequest).toHaveBeenCalledWith("r-1", "reject", {
        review_note: "申请信息不完整",
      }),
    );
  });

  it("shows the applicant reason as read-only in the approve modal", async () => {
    await openApproveModal();
    // 申请理由为用户提交内容：以只读文本展示，不存在可编辑输入框
    expect(screen.getAllByText("办公需要").length).toBeGreaterThanOrEqual(1);
    expect(screen.queryByDisplayValue("办公需要")).not.toBeInTheDocument();
    expect(screen.getByText("用户提交申请时填写，审批时不可修改")).toBeInTheDocument();
  });

  it("prefills the approve review note with 同意 and enables approval by default", async () => {
    await openApproveModal();
    expect(screen.getByPlaceholderText(/可填写审批备注/)).toHaveValue("同意");
    expect(screen.getByRole("button", { name: "确认审批" })).toBeEnabled();
  });
});

describe("admin temporary certificate settings and immutability", () => {
  it("opens temp certificate settings dialog and saves routes chosen from the approved range or typed manually", async () => {
    render(
      <RouterProvider>
        <CertificateAssets />
      </RouterProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "临时证书配置" }));
    await screen.findByRole("heading", { name: "临时证书配置" });
    await waitFor(() => expect(mocks.getTempCertificateSettings).toHaveBeenCalledTimes(1));
    const dialog = screen.getByRole("dialog", { name: "临时证书配置" });
    expect(await within(dialog).findByDisplayValue("10.8.0.0/24")).toBeInTheDocument();

    const picker = within(dialog).getByLabelText("从批准范围选择") as HTMLSelectElement;
    const optionLabels = within(picker)
      .getAllByRole("option")
      .map((option) => option.textContent);
    expect(optionLabels).toEqual(["从批准范围选择…", "10.9.0.0/24", "192.168.10.0/24"]);

    fireEvent.change(picker, { target: { value: "10.9.0.0/24" } });
    expect(within(dialog).getByDisplayValue("10.9.0.0/24")).toBeInTheDocument();

    fireEvent.click(within(dialog).getByRole("button", { name: "添加网段" }));
    fireEvent.change(within(dialog).getAllByPlaceholderText("172.16.30.0/24").at(-1)!, {
      target: { value: "192.168.10.0/24" },
    });
    fireEvent.click(within(dialog).getAllByRole("button", { name: "删除该行" })[0]);

    fireEvent.change(within(dialog).getByLabelText(/有效期（小时）/), { target: { value: "48" } });
    fireEvent.change(within(dialog).getByLabelText(/每用户数量上限/), { target: { value: "3" } });
    fireEvent.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() =>
      expect(mocks.saveTempCertificateSettings).toHaveBeenCalledWith({
        temp_cert_enabled: true,
        temp_cert_allowed_routes: ["10.9.0.0/24", "192.168.10.0/24"],
        temp_cert_validity_hours: 48,
        temp_cert_limit_per_user: 3,
      }),
    );
  });

  it("validates manually typed CIDRs against format, duplicates and the approved range", async () => {
    render(
      <RouterProvider>
        <CertificateAssets />
      </RouterProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "临时证书配置" }));
    await screen.findByRole("heading", { name: "临时证书配置" });
    const dialog = screen.getByRole("dialog", { name: "临时证书配置" });
    await within(dialog).findByDisplayValue("10.8.0.0/24");

    fireEvent.click(within(dialog).getByRole("button", { name: "添加网段" }));
    const manual = within(dialog).getAllByPlaceholderText("172.16.30.0/24").at(-1)!;
    fireEvent.change(manual, { target: { value: "172.16.36.0/24" } });
    expect(within(dialog).getByText("不在服务端批准路由范围内")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "保存" }));
    expect(mocks.saveTempCertificateSettings).not.toHaveBeenCalled();

    fireEvent.change(manual, { target: { value: "not-a-cidr" } });
    expect(within(dialog).getByText(/格式无效，应为 IPv4 CIDR/)).toBeInTheDocument();
    fireEvent.change(manual, { target: { value: "10.8.0.0/24" } });
    expect(within(dialog).getByText(/与第 1 行重复/)).toBeInTheDocument();

    fireEvent.change(manual, { target: { value: "192.168.10.0/24" } });
    fireEvent.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() =>
      expect(mocks.saveTempCertificateSettings).toHaveBeenCalledWith({
        temp_cert_enabled: true,
        temp_cert_allowed_routes: ["10.8.0.0/24", "192.168.10.0/24"],
        temp_cert_validity_hours: 12,
        temp_cert_limit_per_user: 2,
      }),
    );
  });

  it("allows manual CIDR input when no approved ranges are configured", async () => {
    mocks.networkDefaults.allowed_routes = [];
    mocks.getTempCertificateSettings.mockResolvedValueOnce({
      settings: {
        temp_cert_enabled: true,
        temp_cert_allowed_routes: [],
        temp_cert_validity_hours: 12,
        temp_cert_limit_per_user: 2,
      },
    });
    render(
      <RouterProvider>
        <CertificateAssets />
      </RouterProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "临时证书配置" }));
    await screen.findByRole("heading", { name: "临时证书配置" });
    const dialog = screen.getByRole("dialog", { name: "临时证书配置" });
    expect(await within(dialog).findByText(/服务端尚未配置批准路由/)).toBeInTheDocument();
    expect(within(dialog).queryByLabelText("从批准范围选择")).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "保存" }));
    expect(within(dialog).getByText("启用临时证书时必须配置至少一个开放网段")).toBeInTheDocument();
    expect(mocks.saveTempCertificateSettings).not.toHaveBeenCalled();

    fireEvent.click(within(dialog).getByRole("button", { name: "添加网段" }));
    fireEvent.change(within(dialog).getAllByPlaceholderText("172.16.30.0/24").at(-1)!, {
      target: { value: "10.99.0.0/16" },
    });
    fireEvent.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() =>
      expect(mocks.saveTempCertificateSettings).toHaveBeenCalledWith({
        temp_cert_enabled: true,
        temp_cert_allowed_routes: ["10.99.0.0/16"],
        temp_cert_validity_hours: 12,
        temp_cert_limit_per_user: 2,
      }),
    );
  });

  it("shows remaining hours in the expiry column when less than one day remains", () => {
    const soon = new Date(Date.now() + 5 * 3600000 + 5 * 60000).toISOString();
    mocks.certificates = [
      { ...baseCert, id: "c-soon", name: "即将到期证书", certStatus: "valid", notAfter: soon },
    ];
    render(
      <RouterProvider>
        <CertificateAssets />
      </RouterProvider>,
    );
    const row = screen.getByText("即将到期证书").closest("tr") as HTMLTableRowElement;
    expect(within(row).getByText("剩余 5 小时")).toBeInTheDocument();
    expect(within(row).queryByText("30 天内到期")).not.toBeInTheDocument();
  });

  it("offers reissue and delete for failed normal certificates", () => {
    mocks.certificates = [
      {
        ...baseCert,
        id: "c-failed-normal",
        name: "失败普通证书",
        certificateType: "normal",
        certificateId: undefined,
        certCN: "td-dev-failed",
        certSerial: "",
        certStatus: "failed",
        notAfter: "",
        certificateState: "failed",
        unissued: false,
        failed: true,
      },
    ];
    render(
      <RouterProvider>
        <CertificateAssets />
      </RouterProvider>,
    );
    const row = screen.getByText("失败普通证书").closest("tr") as HTMLTableRowElement;
    expect(within(row).getByRole("button", { name: "重新签发" })).toBeInTheDocument();
    expect(within(row).getByRole("button", { name: "删除" })).toBeEnabled();
    expect(within(row).queryByText("证书信息缺失")).not.toBeInTheDocument();
  });

  it("offers delete but no reissue for failed temporary certificates", () => {
    mocks.certificates = [
      {
        ...baseCert,
        id: "c-failed-temp",
        name: "失败临时证书",
        certificateType: "temp",
        certificateId: undefined,
        certCN: "test1-LY7tG5",
        certSerial: "",
        certStatus: "failed",
        notAfter: "",
        certificateState: "failed",
        unissued: false,
        failed: true,
      },
    ];
    render(
      <RouterProvider>
        <CertificateAssets />
      </RouterProvider>,
    );
    const row = screen.getByText("失败临时证书").closest("tr") as HTMLTableRowElement;
    expect(within(row).queryByRole("button", { name: "重新签发" })).not.toBeInTheDocument();
    expect(within(row).getByRole("button", { name: "删除" })).toBeEnabled();
  });

  it("shows the temporary certificate restriction inside the detail drawer and loads its fixed routing policy", async () => {
    mocks.certificates = [baseCert];
    mocks.getCertificateAssetRoutingPolicy.mockResolvedValueOnce({
      active_policy: {
        id: "policy-temp",
        certificate_id: "c-1",
        version: 1,
        mode: "split_tunnel",
        route_cidrs: ["172.16.30.0/24"],
        dns_servers: [],
        inherited: false,
        source: "temp_cert_config",
        canonical_digest: "temp-policy",
        result: "applied",
        created_at: "2026-01-01T00:00:00Z",
        applied_at: "2026-01-01T00:00:00Z",
      },
      revisions: [],
    });
    render(
      <RouterProvider>
        <CertificateAssets />
      </RouterProvider>,
    );
    fireEvent.click(screen.getByText("临时工作电脑"));
    const drawer = await screen.findByRole("dialog", { name: "证书详情 · 临时工作电脑" });
    const restriction = within(drawer).getByText(
      /临时证书不允许修改名称、密码、路由策略、轮换或重签/,
    );
    expect(restriction.closest('[role="dialog"]')).toBe(drawer);
    expect(screen.getAllByText(/临时证书不允许修改名称、密码、路由策略、轮换或重签/)).toHaveLength(
      1,
    );
    expect(await within(drawer).findByText("172.16.30.0/24")).toBeInTheDocument();
    expect(within(drawer).queryByRole("button", { name: "路由策略" })).not.toBeInTheDocument();
    expect(within(drawer).queryByRole("button", { name: "轮换" })).not.toBeInTheDocument();
    expect(within(drawer).queryByRole("button", { name: "续期" })).not.toBeInTheDocument();
    expect(within(drawer).queryByRole("button", { name: "重新签发" })).not.toBeInTheDocument();
  });

  it("hides immutable actions for temporary certificates while keeping download, revoke and delete", () => {
    mocks.certificates = [baseCert];
    render(
      <RouterProvider>
        <CertificateAssets />
      </RouterProvider>,
    );
    expect(screen.getByText("临时工作电脑")).toBeInTheDocument();
    expect(screen.getAllByText("临时").length).toBeGreaterThan(0);
    expect(screen.getByRole("button", { name: "下载证书" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "吊销" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "删除" })).toBeInTheDocument();
    const actionRow = screen
      .getByRole("button", { name: "下载证书" })
      .closest("tr") as HTMLTableRowElement;
    expect(within(actionRow).queryByRole("button", { name: "路由策略" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "轮换" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "续期" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "重新签发" })).not.toBeInTheDocument();
  });

  it("offers renewal only for expired normal certificates", () => {
    mocks.certificates = [
      {
        ...baseCert,
        id: "c-2",
        name: "工作笔记本",
        certificateType: "normal",
        certCN: "zhangsan-work",
        certStatus: "valid",
      },
      {
        ...baseCert,
        id: "c-3",
        name: "过期笔记本",
        certificateType: "normal",
        certCN: "zhangsan-old",
        certStatus: "expired",
      },
    ];
    render(
      <RouterProvider>
        <CertificateAssets />
      </RouterProvider>,
    );
    const validRow = screen.getByText("工作笔记本").closest("tr") as HTMLTableRowElement;
    expect(within(validRow).queryByRole("button", { name: "续期" })).not.toBeInTheDocument();
    expect(within(validRow).getByRole("button", { name: "轮换" })).toBeInTheDocument();
    const expiredRow = screen.getByText("过期笔记本").closest("tr") as HTMLTableRowElement;
    expect(within(expiredRow).getByRole("button", { name: "续期" })).toBeInTheDocument();
  });

  it("offers download only for certificates that can still connect (valid/expiring)", () => {
    mocks.certificates = [
      {
        ...baseCert,
        id: "c-2",
        name: "即将到期笔记本",
        certificateType: "normal",
        certCN: "zhangsan-soon",
        certStatus: "expiring",
      },
      {
        ...baseCert,
        id: "c-3",
        name: "过期笔记本",
        certificateType: "normal",
        certCN: "zhangsan-old",
        certStatus: "expired",
      },
      {
        ...baseCert,
        id: "c-4",
        name: "吊销笔记本",
        certificateType: "normal",
        certCN: "zhangsan-dead",
        certStatus: "revoked",
      },
    ];
    render(
      <RouterProvider>
        <CertificateAssets />
      </RouterProvider>,
    );
    const expiringRow = screen.getByText("即将到期笔记本").closest("tr") as HTMLTableRowElement;
    expect(within(expiringRow).getByRole("button", { name: "下载证书" })).toBeInTheDocument();
    const expiredRow = screen.getByText("过期笔记本").closest("tr") as HTMLTableRowElement;
    expect(within(expiredRow).queryByRole("button", { name: "下载证书" })).not.toBeInTheDocument();
    const revokedRow = screen.getByText("吊销笔记本").closest("tr") as HTMLTableRowElement;
    expect(within(revokedRow).queryByRole("button", { name: "下载证书" })).not.toBeInTheDocument();
  });

  it("hides the initial-password tag for temporary certificates that can never change the password", () => {
    mocks.certificates = [
      {
        ...baseCert,
        id: "c-2",
        name: "临时笔记本",
        certificateType: "temp",
        certCN: "zhangsan-temp-ab12cd",
        vpnCredentialState: "initial",
      },
      {
        ...baseCert,
        id: "c-3",
        name: "普通笔记本",
        certificateType: "normal",
        certCN: "zhangsan-normal",
        vpnCredentialState: "initial",
      },
    ];
    render(
      <RouterProvider>
        <CertificateAssets />
      </RouterProvider>,
    );
    const tempRow = screen.getByText("临时笔记本").closest("tr") as HTMLTableRowElement;
    expect(within(tempRow).queryByText("初始密码未修改")).not.toBeInTheDocument();
    const normalRow = screen.getByText("普通笔记本").closest("tr") as HTMLTableRowElement;
    expect(within(normalRow).getByText("初始密码未修改")).toBeInTheDocument();
  });
});


describe("admin certificate list and request filters", () => {
  const twoCerts = [
    {
      ...baseCert,
      id: "c-expired",
      name: "过期证书",
      certificateType: "normal",
      certCN: "zhangsan-expired",
      certStatus: "expired",
      notAfter: "2026-03-01T00:00:00Z",
    },
    { ...baseCert, id: "c-valid", name: "有效证书", certificateType: "normal" },
    { ...baseCert, id: "c-temp", name: "临时访客证书", certificateType: "temp" },
  ];

  it("filters the certificate list by status", () => {
    mocks.certificates = twoCerts;
    render(
      <RouterProvider>
        <CertificateAssets />
      </RouterProvider>,
    );
    expect(screen.getByText("有效证书")).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("全部状态"), { target: { value: "expired" } });

    expect(screen.getByText("过期证书")).toBeInTheDocument();
    expect(screen.queryByText("有效证书")).not.toBeInTheDocument();
  });

  it("filters the certificate list by ownership", () => {
    mocks.certificates = twoCerts;
    render(
      <RouterProvider>
        <CertificateAssets />
      </RouterProvider>,
    );

    fireEvent.change(screen.getByLabelText("全部归属"), { target: { value: "独立证书" } });

    expect(screen.queryByText("有效证书")).not.toBeInTheDocument();
    expect(screen.getByText("没有符合条件的证书")).toBeInTheDocument();
  });

  it("filters the certificate list by type", () => {
    mocks.certificates = twoCerts;
    render(
      <RouterProvider>
        <CertificateAssets />
      </RouterProvider>,
    );

    fireEvent.change(screen.getByLabelText("全部类型"), { target: { value: "temp" } });
    expect(screen.getByText("临时访客证书")).toBeInTheDocument();
    expect(screen.queryByText("有效证书")).not.toBeInTheDocument();
    expect(screen.queryByText("过期证书")).not.toBeInTheDocument();
  });

  it("filters the certificate list by the expiry date range", () => {
    mocks.certificates = twoCerts;
    render(
      <RouterProvider>
        <CertificateAssets />
      </RouterProvider>,
    );
    expect(screen.getByText("有效证书")).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("到期时间下限"), { target: { value: "2026-02-28" } });
    fireEvent.change(screen.getByLabelText("到期时间上限"), { target: { value: "2026-03-01" } });

    expect(screen.getByText("过期证书")).toBeInTheDocument();
    expect(screen.queryByText("有效证书")).not.toBeInTheDocument();
  });

  it("combines the expiring shortcut with the date range and resets everything", async () => {
    mocks.certificates = twoCerts;
    render(
      <RouterProvider>
        <CertificateAssets />
      </RouterProvider>,
    );

    fireEvent.change(screen.getByLabelText("全部状态"), { target: { value: "expired" } });
    fireEvent.click(screen.getByRole("button", { name: "重置" }));

    expect((screen.getByLabelText("全部状态") as HTMLSelectElement).value).toBe("");
    expect((screen.getByLabelText("到期时间下限") as HTMLInputElement).value).toBe("");
    expect((screen.getByLabelText("到期时间上限") as HTMLInputElement).value).toBe("");
    expect(screen.getByText("有效证书")).toBeInTheDocument();
    expect(screen.getByText("过期证书")).toBeInTheDocument();
  });

  it("filters certificate requests by state and applicant", async () => {
    mocks.listCertificateRequests.mockResolvedValue({
      items: [
        { ...baseRequest, id: "r-1" },
        {
          ...baseRequest,
          id: "r-2",
          certificate_name: "备用电脑",
          user_id: "u-2",
          state: "approved",
          display_state: "approved",
        },
      ],
    });
    render(
      <RouterProvider>
        <CertificateAssets />
      </RouterProvider>,
    );
    fireEvent.click(screen.getByRole("tab", { name: /签发申请/ }));
    await screen.findByText("备用电脑");
    expect(screen.getByText("工作电脑")).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("全部状态"), { target: { value: "approved" } });

    expect(screen.getByText("备用电脑")).toBeInTheDocument();
    expect(screen.queryByText("工作电脑")).not.toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("全部申请人"), { target: { value: "u-1" } });

    expect(screen.queryByText("备用电脑")).not.toBeInTheDocument();
    expect(screen.getByText("暂无证书申请")).toBeInTheDocument();
  });
});
