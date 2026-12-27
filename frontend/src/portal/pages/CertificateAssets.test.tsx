import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import CertificateAssets, {
  certificateDeletable,
  certificateDownloadable,
  certificateReissuable,
  certificateRevoked,
  expiryText,
} from "./CertificateAssets";
import { RouterProvider } from "../../lib/router";
import { ApiClientError } from "../../api/client";

const openTypeChoice = () =>
  fireEvent.click(screen.getAllByRole("button", { name: "申请新增证书" })[0]);

const mocks = vi.hoisted(() => ({
  certificates: [] as Array<Record<string, unknown>>,
  requests: [] as Array<Record<string, unknown>>,
  oneTimeCredentials: [] as Array<Record<string, unknown>>,
  sessions: [] as Array<Record<string, unknown>>,
  stale: false,
  error: "",
  refresh: vi.fn(),
  tempEnabled: true,
  tempRoutes: ["10.8.0.0/24"],
  renewMyCertificateAsset: vi.fn(),
  myCertificateOperation: vi.fn(),
  quickRequest: vi.fn(() =>
    Promise.resolve({
      request_id: "r-temp",
      certificate_id: "c-temp",
      operation_id: "op-1",
      request: {
        id: "r-temp",
        certificateId: "c-temp",
        certificateType: "temp",
        kind: "quick_temp",
        certificateName: "zhangsan-Ab12Cd",
        status: "approved",
        displayState: "issuing",
        credentialDeliveryReady: false,
      },
    }),
  ),
  renameCertificateAsset: vi.fn(),
  addRequest: vi.fn(),
  revealRequestPassword: vi.fn(),
  markCredentialSaved: vi.fn(),
  myCertificateInitialPassword: vi.fn(),
}));

vi.mock("../store", () => ({
  usePortal: () => ({
    certificates: mocks.certificates,
    requests: mocks.requests,
    oneTimeCredentials: mocks.oneTimeCredentials,
    sessions: mocks.sessions,
    stale: mocks.stale,
    error: mocks.error,
    refresh: mocks.refresh,
    quickRequest: mocks.quickRequest,
    renameCertificateAsset: mocks.renameCertificateAsset,
    addRequest: mocks.addRequest,
    revealRequestPassword: mocks.revealRequestPassword,
    markCredentialSaved: mocks.markCredentialSaved,
  }),
}));

vi.mock("../../state/session", () => ({
  useSession: () => ({ session: { displayName: "张三" } }),
}));

vi.mock("../../state/systemSettings", () => ({
  useSystemSettings: () => ({
    certificate_limit_per_user: 3,
    password_min_length: 6,
    temp_cert_enabled: mocks.tempEnabled,
    temp_cert_allowed_routes: mocks.tempRoutes,
    temp_cert_validity_hours: 12,
    temp_cert_limit_per_user: 1,
  }),
}));

vi.mock("../../api/portal", () => ({
  myCertificateVpnCredential: vi.fn(() => Promise.resolve({ credential: { exists: false } })),
  myCertificateInitialPassword: mocks.myCertificateInitialPassword,
  myCertificateRequestDetail: vi.fn(() => Promise.resolve({ audits: [], operations: [] })),
  deleteMyCertificateAsset: vi.fn(),
  myCertificateOperation: mocks.myCertificateOperation,
  renewMyCertificateAsset: mocks.renewMyCertificateAsset,
  getPoolAvailable: vi.fn(() =>
    Promise.resolve({
      pool: { name: "default", cidr: "10.8.0.0/24", server_address: "10.8.0.1" },
      available: ["10.8.0.2", "10.8.0.3"],
      next: "10.8.0.2",
    }),
  ),
}));

const base = {
  id: "c-1",
  name: "工作电脑",
  platform: "Windows",
  certificate_type: "normal",
  config_ready: true,
  created_at: "2026-01-01T00:00:00Z",
  device_description: "",
  note: "",
};

beforeEach(() => {
  window.history.replaceState(null, "", window.location.pathname);
  mocks.certificates = [];
  mocks.requests = [];
  mocks.oneTimeCredentials = [];
  mocks.sessions = [];
  mocks.stale = false;
  mocks.error = "";
  mocks.tempEnabled = true;
  mocks.tempRoutes = ["10.8.0.0/24"];
  mocks.quickRequest.mockClear();
  mocks.refresh.mockClear();
  mocks.renewMyCertificateAsset.mockReset();
  mocks.myCertificateOperation.mockReset();
  mocks.myCertificateOperation.mockResolvedValue({
    operation: { id: "op-renew", type: "certificate_renew", state: "queued" },
  });
  mocks.myCertificateInitialPassword.mockReset();
  mocks.myCertificateInitialPassword.mockRejectedValue(
    new ApiClientError("初始密码尚未就绪，请稍后重试", 409, {
      error: { code: "INITIAL_PASSWORD_UNAVAILABLE", message: "初始密码尚未就绪，请稍后重试" },
    } as never),
  );
});

describe("certificate reissuable predicate", () => {
  it("allows reissue for revoked and disabled certificates", () => {
    expect(certificateReissuable({ ...base, certStatus: "revoked" } as never)).toBe(true);
    expect(certificateReissuable({ ...base, certStatus: "disabled" } as never)).toBe(true);
    expect(certificateReissuable({ ...base, certStatus: "expired" } as never)).toBe(true);
    expect(certificateReissuable({ ...base, certStatus: "pending" } as never)).toBe(false);
  });

  it("guides the user to reissue revoked and disabled certificates", () => {
    expect(expiryText({ ...base, certStatus: "revoked" } as never)).toContain("请重新申请");
    expect(expiryText({ ...base, certStatus: "disabled" } as never)).toContain("请重新申请");
  });

  it("offers download only while the certificate can still be used for connections", () => {
    expect(certificateDownloadable({ ...base, certStatus: "valid" } as never)).toBe(true);
    expect(certificateDownloadable({ ...base, certStatus: "expiring" } as never)).toBe(true);
    expect(certificateDownloadable({ ...base, certStatus: "expired" } as never)).toBe(false);
    expect(certificateDownloadable({ ...base, certStatus: "revoked" } as never)).toBe(false);
    expect(certificateDownloadable({ ...base, certStatus: "disabled" } as never)).toBe(false);
    expect(certificateDownloadable({ ...base, certStatus: "pending" } as never)).toBe(false);
  });

  it("allows reissue and deletion recovery for failed certificates", () => {
    expect(certificateReissuable({ ...base, certStatus: "failed" } as never)).toBe(true);
    expect(certificateDeletable({ ...base, certStatus: "failed" } as never)).toBe(true);
    expect(certificateDeletable({ ...base, certStatus: "valid" } as never)).toBe(false);
    expect(
      expiryText({ ...base, certificate_type: "normal", certStatus: "failed" } as never),
    ).toContain("重签");
    expect(
      expiryText({ ...base, certificate_type: "temp", certStatus: "failed" } as never),
    ).toContain("删除后重新申请");
  });

  it("shows remaining hours when less than one day remains", () => {
    const inFiveHours = new Date(Date.now() + 5 * 3600000 + 5 * 60000).toISOString();
    expect(
      expiryText({ ...base, certStatus: "expiring", notAfter: inFiveHours } as never),
    ).toContain("到期（剩余 5 小时）");
    const inTwoDays = new Date(Date.now() + 2 * 86400000 + 5 * 60000).toISOString();
    expect(expiryText({ ...base, certStatus: "expiring", notAfter: inTwoDays } as never)).toContain(
      "到期（剩余 2 天）",
    );
    const past = new Date(Date.now() - 60000).toISOString();
    expect(expiryText({ ...base, certStatus: "expired", notAfter: past } as never)).toContain(
      "过期",
    );
  });

  it("identifies revoked certificates for the credential-close gate", () => {
    expect(certificateRevoked({ ...base, certStatus: "revoked" } as never)).toBe(true);
    expect(certificateRevoked({ ...base, certStatus: "disabled" } as never)).toBe(false);
    expect(certificateRevoked({ ...base, certStatus: "valid" } as never)).toBe(false);
  });
});

describe("CertificateAssets page", () => {
  it("keeps only reissue and delete for revoked certificates", () => {
    mocks.certificates = [{ ...base, certStatus: "revoked", current_cn: "td-dev-1" }];
    mocks.requests = [
      {
        id: "r-1",
        certificateId: "c-1",
        kind: "reissue",
        status: "approved",
        credentialDeliveryReady: true,
        passwordRevealedAt: null,
      },
    ];
    mocks.oneTimeCredentials = [{ requestId: "r-1", saved: true }];
    render(
      <RouterProvider>
        <CertificateAssets id="" />
      </RouterProvider>,
    );
    expect(screen.getByRole("button", { name: "申请重签" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "删除证书" })).toBeInTheDocument();
    expect(screen.getByText("已吊销")).toBeInTheDocument();
    expect(screen.getByText("请重新申请")).toBeInTheDocument();
    // Credential reads, download and rename are closed for revoked certificates:
    // they only return through the reissue flow.
    expect(screen.queryByRole("button", { name: "下载配置" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "改名" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "查看初始凭据" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "查看一次性凭据" })).not.toBeInTheDocument();
  });

  it("keeps download, rename and credential entries for valid certificates", () => {
    mocks.certificates = [
      { ...base, certStatus: "valid", current_cn: "td-dev-1", not_after: "2027-12-21T00:00:00Z" },
    ];
    mocks.requests = [
      {
        id: "r-2",
        certificateId: "c-1",
        kind: "reissue",
        status: "approved",
        credentialDeliveryReady: true,
        passwordRevealedAt: null,
      },
    ];
    render(
      <RouterProvider>
        <CertificateAssets id="" />
      </RouterProvider>,
    );
    expect(screen.getByRole("button", { name: "下载配置" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "改名" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "申请重签" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "查看初始凭据" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "删除证书" })).not.toBeInTheDocument();
  });

  it("shows a reissue entry for disabled certificates", () => {
    mocks.certificates = [{ ...base, certStatus: "disabled" }];
    render(
      <RouterProvider>
        <CertificateAssets id="" />
      </RouterProvider>,
    );
    expect(screen.getByRole("button", { name: "申请重签" })).toBeInTheDocument();
    expect(screen.getByText("已停用")).toBeInTheDocument();
    expect(screen.getByText("请重新申请")).toBeInTheDocument();
  });

  it("offers reissue and delete for failed normal certificates", () => {
    mocks.certificates = [
      {
        ...base,
        id: "c-failed-normal",
        name: "失败普通证书",
        certificate_type: "normal",
        certStatus: "failed",
        current_cn: "td-dev-failed",
      },
    ];
    render(
      <RouterProvider>
        <CertificateAssets id="" />
      </RouterProvider>,
    );
    expect(screen.getByText("签发失败")).toBeInTheDocument();
    expect(screen.getByText("可申请重签或删除")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "申请重签" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "删除证书" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "下载配置" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "改名" })).not.toBeInTheDocument();
  });

  it("offers delete but no reissue for failed temporary certificates", () => {
    mocks.certificates = [
      {
        ...base,
        id: "c-failed-temp",
        name: "失败临时证书",
        certificate_type: "temp",
        certStatus: "failed",
        current_cn: "test1-LY7tG5",
      },
    ];
    render(
      <RouterProvider>
        <CertificateAssets id="" />
      </RouterProvider>,
    );
    expect(screen.getByText("签发失败")).toBeInTheDocument();
    expect(screen.getByText("可删除后重新申请")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "删除证书" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "申请重签" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "下载配置" })).not.toBeInTheDocument();
  });

  it("frees the temporary quota when the latest issuance request failed", () => {
    mocks.certificates = [
      {
        ...base,
        id: "c-failed-temp",
        name: "失败临时证书",
        certificate_type: "temp",
        certStatus: "failed",
        current_cn: "test1-LY7tG5",
      },
    ];
    mocks.requests = [
      {
        id: "r-failed-temp",
        certificateId: "c-failed-temp",
        certificateType: "temp",
        kind: "quick_temp",
        certificateName: "test1-LY7tG5",
        status: "approved",
        displayState: "issue_failed",
        credentialDeliveryReady: false,
      },
    ];
    render(
      <RouterProvider>
        <CertificateAssets id="" />
      </RouterProvider>,
    );
    openTypeChoice();
    expect(screen.getByText(/当前名额：0 \/ 1/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "申请临时证书" })).toBeEnabled();
  });

  it("hides route editor in reissue dialog", () => {
    mocks.certificates = [{ ...base, certStatus: "revoked", current_cn: "td-dev-1" }];
    render(
      <RouterProvider>
        <CertificateAssets id="" />
      </RouterProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "申请重签" }));
    // The reissue dialog should NOT contain the route editor section.
    expect(screen.queryByText("访问网段（业务需求）")).not.toBeInTheDocument();
    // But it should contain the certificate name field and policy note.
    expect(screen.getByText("证书名称")).toBeInTheDocument();
    expect(screen.getByText(/路由策略沿用证书现有配置/)).toBeInTheDocument();
  });
  it("opens certificate type choice from 申请新增证书 and explains both types", () => {
    mocks.certificates = [
      { ...base, certStatus: "valid", current_cn: "td-dev-1", not_after: "2027-12-21T00:00:00Z" },
    ];
    render(
      <RouterProvider>
        <CertificateAssets id="" />
      </RouterProvider>,
    );
    openTypeChoice();
    expect(screen.getByText("选择证书类型")).toBeInTheDocument();
    expect(screen.getAllByText(/需管理员审批/).length).toBeGreaterThan(0);
    expect(screen.getAllByText(/免审批快速下发/).length).toBeGreaterThan(0);
    expect(screen.getByText(/用户名-temp-6位随机字母数字/)).toBeInTheDocument();
    expect(screen.getByText("需管理员审批后签发。")).toBeInTheDocument();
    expect(screen.getByText(/有效期固定 12 小时，到期后可续期/)).toBeInTheDocument();
    expect(screen.queryByText(/可自定义名称/)).not.toBeInTheDocument();
    expect(screen.queryByText(/可改名/)).not.toBeInTheDocument();
    expect(screen.queryByText(/不可改名/)).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "申请普通证书" })).toBeEnabled();
    expect(screen.getByRole("button", { name: "申请临时证书" })).toBeEnabled();
  });

  it("keeps 申请新增证书 available when normal quota is full and enters normal form", async () => {
    mocks.certificates = [
      {
        ...base,
        id: "c-1",
        certificate_type: "normal",
        certStatus: "valid",
        current_cn: "td-dev-1",
      },
      {
        ...base,
        id: "c-2",
        certificate_type: "normal",
        name: "工作电脑2",
        certStatus: "valid",
        current_cn: "td-dev-2",
      },
      {
        ...base,
        id: "c-3",
        certificate_type: "normal",
        name: "工作电脑3",
        certStatus: "valid",
        current_cn: "td-dev-3",
      },
    ];
    render(
      <RouterProvider>
        <CertificateAssets id="" />
      </RouterProvider>,
    );
    openTypeChoice();
    expect(screen.getByText("普通证书名额已满（含预占），不能申请普通证书。")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "申请普通证书" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "申请临时证书" })).toBeEnabled();
    fireEvent.click(screen.getByRole("button", { name: "取消" }));
    await waitFor(() => expect(screen.queryByText("选择证书类型")).not.toBeInTheDocument());
    mocks.certificates = [];
    openTypeChoice();
    fireEvent.click(screen.getByRole("button", { name: "申请普通证书" }));
    await waitFor(() => expect(screen.queryByText("选择证书类型")).not.toBeInTheDocument());
    expect(screen.getByRole("dialog", { name: "申请新增证书" })).toBeInTheDocument();
  });

  it("disables temporary option when config or quota is unavailable", () => {
    mocks.tempEnabled = false;
    render(
      <RouterProvider>
        <CertificateAssets id="" />
      </RouterProvider>,
    );
    openTypeChoice();
    expect(screen.getByRole("button", { name: "申请临时证书" })).toBeDisabled();
    expect(screen.getByText(/临时证书未开放/)).toBeInTheDocument();
  });

  it("submits quick temporary request and shows pending credential dialog", async () => {
    const created = {
      id: "r-temp",
      certificateId: "c-temp",
      certificateType: "temp",
      kind: "quick_temp",
      certificateName: "zhangsan-Ab12Cd",
      status: "approved",
      displayState: "issuing",
      credentialDeliveryReady: false,
    };
    mocks.quickRequest.mockResolvedValue({
      request_id: "r-temp",
      certificate_id: "c-temp",
      operation_id: "op-1",
      request: created,
    });
    render(
      <RouterProvider>
        <CertificateAssets id="" />
      </RouterProvider>,
    );
    openTypeChoice();
    fireEvent.click(screen.getByRole("button", { name: "申请临时证书" }));
    await waitFor(() => expect(mocks.quickRequest).toHaveBeenCalledTimes(1));
    expect(await screen.findByText("临时证书签发 / 密码投递中，请稍候")).toBeInTheDocument();
  });

  it("asks for confirmation before renewing and auto-refreshes the certificate state", async () => {
    const expired = {
      ...base,
      id: "c-temp",
      certificate_type: "temp",
      certStatus: "expired",
      current_cn: "zhangsan-Ab12Cd",
      certificate: { id: "cert-1" },
    };
    mocks.certificates = [expired];
    mocks.renewMyCertificateAsset.mockResolvedValue({ operation_id: "op-renew" });
    mocks.myCertificateOperation.mockResolvedValue({
      operation: { id: "op-renew", type: "certificate_renew", state: "succeeded" },
    });

    render(
      <RouterProvider>
        <CertificateAssets id="" />
      </RouterProvider>,
    );
    expect(screen.getByText("临时")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "改名" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "申请重签" })).not.toBeInTheDocument();
    expect(screen.getByText(/临时证书过期后无法连接，请及时关注并续期。/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "续期" }));
    expect(mocks.renewMyCertificateAsset).not.toHaveBeenCalled();
    let dialog = screen.getByRole("dialog", { name: /确认续期 12 小时/ });
    expect(within(dialog).getByText(/新到期时间：从当前时间起顺延 12 小时/)).toBeInTheDocument();
    expect(within(dialog).getByText(/会自动更新证书状态/)).toBeInTheDocument();

    fireEvent.click(within(dialog).getByRole("button", { name: "取消" }));
    await waitFor(() =>
      expect(screen.queryByRole("dialog", { name: /确认续期 12 小时/ })).not.toBeInTheDocument(),
    );
    expect(mocks.renewMyCertificateAsset).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole("button", { name: "续期" }));
    dialog = screen.getByRole("dialog", { name: /确认续期 12 小时/ });
    fireEvent.click(within(dialog).getByRole("button", { name: "确认续期" }));

    await waitFor(() => expect(mocks.renewMyCertificateAsset).toHaveBeenCalledWith("c-temp"));
    await waitFor(() => expect(mocks.myCertificateOperation).toHaveBeenCalled());
    expect(mocks.myCertificateOperation.mock.calls[0]?.[0]).toBe("op-renew");
    await waitFor(() => expect(mocks.refresh).toHaveBeenCalled());
    await waitFor(() => expect(screen.getByRole("button", { name: "续期" })).toBeEnabled());
    // Renewal invalidates the old .ovpn, so the download dialog opens right
    // away and hands the user the fresh profile.
    expect(screen.getByRole("dialog", { name: /下载证书配置/ })).toBeInTheDocument();
  });
  it("shows a re-download notice for a migrated temporary certificate until its new password is revealed", () => {
    mocks.certificates = [
      {
        ...base,
        id: "c-temp-mig",
        name: "test1-temp-Ab12Cd",
        certificate_type: "temp",
        certStatus: "valid",
        current_cn: "test1-temp-Ab12Cd",
        not_after: new Date(Date.now() + 6 * 3600000).toISOString(),
      },
    ];
    mocks.requests = [
      {
        id: "r-mig",
        certificateId: "c-temp-mig",
        certificateType: "temp",
        kind: "quick_temp",
        certificateName: "test1-temp-Ab12Cd",
        status: "approved",
        displayState: "completed",
        credentialDeliveryReady: true,
        passwordRevealedAt: null,
        reason: "临时证书命名规则迁移：证书已按新命名规则重建，请重新下载配置并查看新一次性密码",
      },
    ];
    render(
      <RouterProvider>
        <CertificateAssets id="" />
      </RouterProvider>,
    );
    expect(
      screen.getAllByText("临时证书已按新命名规则重建，请重新下载配置并查看新凭据。").length,
    ).toBeGreaterThan(0);
    expect(screen.getByRole("button", { name: "查看凭据" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "下载配置" })).toBeInTheDocument();
  });

  it("allows a temporary certificate credential to be viewed repeatedly", async () => {
    mocks.certificates = [
      {
        ...base,
        id: "c-temp-view",
        name: "zhangsan-temp-Ab12Cd",
        certificate_type: "temp",
        certStatus: "valid",
        current_cn: "zhangsan-temp-Ab12Cd",
        not_after: new Date(Date.now() + 6 * 3600000).toISOString(),
      },
    ];
    mocks.myCertificateInitialPassword.mockResolvedValue({
      certificate_id: "c-temp-view",
      vpn_username: "zhangsan-temp-Ab12Cd",
      password: "TempPass123!",
    });
    render(
      <RouterProvider>
        <CertificateAssets id="" />
      </RouterProvider>,
    );
    const viewButton = screen.getByRole("button", { name: "查看凭据" });
    fireEvent.click(viewButton);
    expect(await screen.findByText("TempPass123!")).toBeInTheDocument();
    let dialog = screen.getByRole("dialog");
    expect(within(dialog).getByText("zhangsan-temp-Ab12Cd")).toBeInTheDocument();
    const closeButtons = within(dialog).getAllByRole("button", { name: "关闭" });
    fireEvent.click(closeButtons[closeButtons.length - 1]);
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());

    fireEvent.click(viewButton);
    await waitFor(() => expect(mocks.myCertificateInitialPassword).toHaveBeenCalledTimes(2));
    expect(await screen.findByText("TempPass123!")).toBeInTheDocument();
    dialog = screen.getByRole("dialog");
    expect(within(dialog).getByText(/可随时再次查看/)).toBeInTheDocument();
    expect(within(dialog).queryByText(/仅.*一次/)).not.toBeInTheDocument();
  });

  it("hides credential button after one-time credential is acknowledged", () => {
    mocks.certificates = [
      { ...base, certStatus: "valid", current_cn: "td-dev-1", not_after: "2027-12-21T00:00:00Z" },
    ];
    mocks.requests = [
      {
        id: "r-3",
        certificateId: "c-1",
        kind: "reissue",
        status: "approved",
        credentialDeliveryReady: false,
        passwordRevealedAt: "2026-12-23T00:00:00Z",
      },
    ];
    // saved=true: credential acknowledged, button must disappear
    mocks.oneTimeCredentials = [{ requestId: "r-3", saved: true }];
    render(
      <RouterProvider>
        <CertificateAssets id="" />
      </RouterProvider>,
    );
    expect(screen.queryByRole("button", { name: "查看初始凭据" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "查看一次性凭据" })).not.toBeInTheDocument();
    expect(screen.queryByText("有一次性 VPN 凭据尚未保存")).not.toBeInTheDocument();
  });

  it("shows credential button for unsaved session credential", () => {
    mocks.certificates = [
      { ...base, certStatus: "valid", current_cn: "td-dev-1", not_after: "2027-12-21T00:00:00Z" },
    ];
    mocks.requests = [
      {
        id: "r-4",
        certificateId: "c-1",
        kind: "reissue",
        status: "approved",
        credentialDeliveryReady: false,
        passwordRevealedAt: "2026-12-23T00:00:00Z",
      },
    ];
    // saved=false: credential shown but not yet acknowledged
    mocks.oneTimeCredentials = [{ requestId: "r-4", saved: false }];
    render(
      <RouterProvider>
        <CertificateAssets id="" />
      </RouterProvider>,
    );
    expect(screen.getByRole("button", { name: "查看一次性凭据" })).toBeInTheDocument();
    expect(screen.getByText("有一次性 VPN 凭据尚未保存")).toBeInTheDocument();
  });

  it("opens the merged requests dialog from the certificate list header", () => {
    mocks.certificates = [
      { ...base, certStatus: "valid", current_cn: "td-dev-1", not_after: "2027-12-21T00:00:00Z" },
    ];
    mocks.requests = [
      {
        id: "r-5",
        certificateId: "c-1",
        kind: "new_certificate",
        certificateName: "工作电脑",
        platform: "Windows",
        reason: "",
        status: "approved",
        displayState: "completed",
        createdAt: "2026-12-25T08:45:00Z",
        validityDays: 365,
        fixedIp: "",
        vpnCredentialMode: "auto",
        credentialDeliveryReady: true,
      },
    ];
    render(
      <RouterProvider>
        <CertificateAssets id="" />
      </RouterProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "我的申请" }));
    const dialog = screen.getByRole("dialog");
    expect(within(dialog).getByText("我的申请")).toBeInTheDocument();
    expect(within(dialog).getByText("新增证书 · 工作电脑")).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "查看处理记录" })).toBeInTheDocument();
  });

  it("opens the filtered requests dialog from the certificate detail progress button", async () => {
    mocks.certificates = [
      {
        ...base,
        id: "c-1",
        certStatus: "valid",
        current_cn: "td-dev-1",
        not_after: "2027-12-21T00:00:00Z",
      },
    ];
    mocks.requests = [
      {
        id: "r-6",
        certificateId: "c-1",
        kind: "reissue",
        certificateName: "工作电脑",
        platform: "Windows",
        reason: "",
        status: "approved",
        displayState: "completed",
        createdAt: "2026-12-25T08:45:00Z",
        validityDays: 365,
        fixedIp: "",
        vpnCredentialMode: "auto",
        credentialDeliveryReady: true,
      },
    ];
    render(
      <RouterProvider>
        <CertificateAssets id="c-1" />
      </RouterProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "查看申请进度" }));
    // 单条相关申请：弹窗直接进入处理记录视图。
    const dialog = await screen.findByRole("dialog");
    await waitFor(() => expect(within(dialog).getByText("申请信息")).toBeInTheDocument());
    expect(within(dialog).getByText("申请处理记录")).toBeInTheDocument();
  });
});

describe("Certificate safety notices", () => {
  const validCert = {
    ...base,
    certStatus: "valid",
    current_cn: "td-dev-1",
    not_after: "2027-12-21T00:00:00Z",
  };

  it("shows the persistent safety banner with a link to the safety page", () => {
    mocks.certificates = [validCert];
    render(
      <RouterProvider>
        <CertificateAssets id="" />
      </RouterProvider>,
    );
    expect(screen.getByText(/请妥善保管证书，请勿外借，一机一用/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "查看安全须知" })).toHaveAttribute(
      "href",
      "#/portal/security",
    );
  });

  it("reminds one-device-one-use inside the download dialog", () => {
    mocks.certificates = [validCert];
    render(
      <RouterProvider>
        <CertificateAssets id="" />
      </RouterProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "下载配置" }));
    const dialog = screen.getByRole("dialog", { name: /下载证书配置/ });
    expect(within(dialog).getByText(/一机一用，不要外借或转发给他人/)).toBeInTheDocument();
  });
});
