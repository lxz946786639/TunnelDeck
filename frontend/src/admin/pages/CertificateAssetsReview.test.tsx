import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import CertificateAssets from "./CertificateAssets";
import { RouterProvider } from "../../lib/router";

const mocks = vi.hoisted(() => ({
  certificates: [] as Array<Record<string, unknown>>,
  requests: [] as Array<Record<string, unknown>>,
  refresh: vi.fn(),
  listCertificateRequests: vi.fn(),
  reviewCertificateRequest: vi.fn(),
  getCertificateAssetRoutingPolicy: vi.fn(),
  getCertificateAssetIPAllocation: vi.fn(),
  getCertificateVpnCredential: vi.fn(),
  getPoolAvailable: vi.fn(),
  openOp: vi.fn(),
  upsertOperation: vi.fn(),
  setCenterOpen: vi.fn(),
}));

vi.mock("../Inventory", () => ({
  useInventory: () => ({
    users: [],
    certificates: mocks.certificates,
    refresh: mocks.refresh,
  }),
  expiring: () => false,
  canRenew: () => false,
  canRotate: () => false,
  canRevoke: () => false,
  canDelete: () => true,
  Filter: () => null,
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
  useConfig: () => ({ defaults: null, serverRoutes: [] }),
}));

vi.mock("../../state/systemSettings", () => ({
  useSystemSettings: () => ({ certificate_limit_per_user: 3, password_min_length: 6 }),
}));

vi.mock("../../state/ops", () => ({
  useOps: () => ({ openOp: mocks.openOp, upsertOperation: mocks.upsertOperation, setCenterOpen: mocks.setCenterOpen }),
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
  getCertificateAssetTimeline: vi.fn(() => Promise.resolve({
    certificate: { id: "c-1", name: "n", platform: "Windows", state: "active", created_at: "2026-01-01T00:00:00Z" },
    requests: [],
    audits: [],
    operations: [],
    versions: [],
  })),
}));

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
  mocks.certificates = [];
  mocks.requests = [];
  mocks.listCertificateRequests.mockResolvedValue({ items: [baseRequest] });
  mocks.reviewCertificateRequest.mockResolvedValue({ ok: true, state: "rejected" });
  mocks.getCertificateAssetRoutingPolicy.mockResolvedValue({ active_policy: null, revisions: [] });
  mocks.getCertificateAssetIPAllocation.mockResolvedValue({ allocated: false });
  mocks.getCertificateVpnCredential.mockResolvedValue({ credential: { exists: false } });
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
    expect(screen.getByText("拒绝后证书将标记为「已拒绝签发」且不可使用；管理员可在证书列表对该证书重新签发。拒绝必须填写审批信息。")).toBeInTheDocument();
    expect(screen.getByText("申请信息")).toBeInTheDocument();
    // 申请列表行与弹窗摘要各出现一次，只要求弹窗内可见
    expect(screen.getAllByText("办公需要").length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText("系统自动生成")).toBeInTheDocument();
  });

  it("disables the reject button while the review note is empty", async () => {
    await openRejectModal();
    const button = screen.getByRole("button", { name: "确认拒绝" });
    expect(button).toBeDisabled();
    fireEvent.change(screen.getByPlaceholderText(/请说明拒绝原因/), { target: { value: "申请信息不完整" } });
    await waitFor(() => expect(button).toBeEnabled());
  });

  it("submits the rejection with the review note", async () => {
    await openRejectModal();
    fireEvent.change(screen.getByPlaceholderText(/请说明拒绝原因/), { target: { value: "申请信息不完整" } });
    fireEvent.click(screen.getByRole("button", { name: "确认拒绝" }));
    await waitFor(() =>
      expect(mocks.reviewCertificateRequest).toHaveBeenCalledWith("r-1", "reject", { review_note: "申请信息不完整" }),
    );
  });
});
