import { render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import Overview from "./Overview";

const mocks = vi.hoisted(() => ({
  session: {
    userId: "u-test",
    login: "test",
    displayName: "test",
    role: "user" as const,
    accountType: "temp" as "temp" | "long",
    source: "registration" as const,
    verified: false,
    realName: "",
    validUntil: "2026-12-30T00:00:00Z",
    mustChangePassword: false,
    startedAt: "2026-12-23T00:00:00Z",
  },
  portal: {
    sample: "2026-12-23T00:00:00Z",
    certificates: [],
    sessions: [],
    requests: [],
    oneTimeCredentials: [],
    traffic: null,
    stale: false,
    error: "",
    refresh: vi.fn(),
  },
}));

vi.mock("../../state/session", () => ({
  useSession: () => ({ session: mocks.session }),
}));

vi.mock("../store", () => ({
  usePortal: () => mocks.portal,
}));

beforeEach(() => {
  mocks.session.accountType = "temp";
  mocks.portal.certificates = [];
  mocks.portal.requests = [];
  mocks.portal.sessions = [];
  mocks.portal.oneTimeCredentials = [];
  mocks.portal.stale = false;
  mocks.portal.error = "";
});

describe("Portal Overview account type", () => {
  it("shows temporary accounts as 临时账号", () => {
    render(<Overview />);
    expect(screen.getByText("临时账号")).toBeInTheDocument();
    expect(screen.queryByText("长期账号")).not.toBeInTheDocument();
  });

  it("shows long-term accounts as 长期账号", () => {
    mocks.session.accountType = "long";
    render(<Overview />);
    expect(screen.getByText("长期账号")).toBeInTheDocument();
    expect(screen.queryByText("临时账号")).not.toBeInTheDocument();
  });
});

describe("Portal Overview temporary certificate banner", () => {
  it("guides expired temporary certificates to renew instead of reissuing", () => {
    const past = new Date(Date.now() - 3600000).toISOString();
    mocks.portal.certificates = [
      {
        id: "c-temp-expired",
        name: "zhangsan-temp-Ab12Cd",
        certificate_type: "temp",
        certStatus: "expired",
        notAfter: past,
        config_ready: false,
        platform: "Linux",
      } as never,
    ];
    render(<Overview />);
    expect(screen.getByText("临时证书过期后无法连接，请及时关注并续期。")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "去续期" })).toHaveAttribute("href", "#/portal/certificates/c-temp-expired");
    expect(screen.queryByText("申请重签")).not.toBeInTheDocument();
  });
});
