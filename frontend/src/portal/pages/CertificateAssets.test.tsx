import { render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import CertificateAssets, { certificateReissuable, certificateRevoked, expiryText } from "./CertificateAssets";
import { RouterProvider } from "../../lib/router";

const mocks = vi.hoisted(() => ({
  certificates: [] as Array<Record<string, unknown>>,
  requests: [] as Array<Record<string, unknown>>,
  oneTimeCredentials: [] as Array<Record<string, unknown>>,
  sessions: [] as Array<Record<string, unknown>>,
  stale: false,
  error: "",
  refresh: vi.fn(),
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
  }),
}));

vi.mock("../../state/session", () => ({
  useSession: () => ({ session: { displayName: "张三" } }),
}));

vi.mock("../../state/systemSettings", () => ({
  useSystemSettings: () => ({ certificate_limit_per_user: 3 }),
}));

vi.mock("../../api/portal", () => ({
  myCertificateVpnCredential: vi.fn(() => Promise.resolve({ credential: { exists: false } })),
  deleteMyCertificateAsset: vi.fn(),
  getPoolAvailable: vi.fn(() => Promise.resolve({
    pool: { name: "default", cidr: "10.8.0.0/24", server_address: "10.8.0.1" },
    available: ["10.8.0.2", "10.8.0.3"],
    next: "10.8.0.2",
  })),
}));

const base = {
  id: "c-1",
  name: "工作电脑",
  platform: "Windows",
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
    expect(screen.getByText("已吊销 · 请重新申请")).toBeInTheDocument();
    // Credential reads, download and rename are closed for revoked certificates:
    // they only return through the reissue flow.
    expect(screen.queryByRole("button", { name: "下载配置" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "改名" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "查看初始凭据" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "查看一次性凭据" })).not.toBeInTheDocument();
  });

  it("keeps download, rename and credential entries for valid certificates", () => {
    mocks.certificates = [{ ...base, certStatus: "valid", current_cn: "td-dev-1", not_after: "2027-12-21T00:00:00Z" }];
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
    expect(screen.getByText("已停用 · 请重新申请")).toBeInTheDocument();
  });

  it("hides route editor in reissue dialog", async () => {
    const { fireEvent } = await import("@testing-library/react");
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
  it("hides credential button after one-time credential is acknowledged", () => {
    mocks.certificates = [{ ...base, certStatus: "valid", current_cn: "td-dev-1", not_after: "2027-12-21T00:00:00Z" }];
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
    mocks.certificates = [{ ...base, certStatus: "valid", current_cn: "td-dev-1", not_after: "2027-12-21T00:00:00Z" }];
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
  });});
