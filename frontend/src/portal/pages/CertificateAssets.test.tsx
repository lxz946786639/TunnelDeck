import { render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import CertificateAssets, { certificateReissuable, expiryText } from "./CertificateAssets";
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
});

describe("CertificateAssets page", () => {
  it("shows a reissue entry for revoked certificates", () => {
    mocks.certificates = [{ ...base, certStatus: "revoked", current_cn: "td-dev-1" }];
    render(
      <RouterProvider>
        <CertificateAssets id="" />
      </RouterProvider>,
    );
    expect(screen.getByRole("button", { name: "申请重签" })).toBeInTheDocument();
    expect(screen.getByText("已吊销 · 请重新申请")).toBeInTheDocument();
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
});
