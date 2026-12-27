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

// 操作引导入口依赖 Onboarding context，本文件只关注概览内容，直接置空。
vi.mock("../Onboarding", () => ({
  OnboardingEntry: () => null,
}));

// 可用性卡片有独立测试文件（AvailabilityCard.test.tsx），此处以哨兵替换，
// 概览测试只关注卡片出现在首页内容中。
vi.mock("../AvailabilityCard", () => ({
  default: () => <div data-testid="availability-card" />,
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
    expect(screen.getByRole("link", { name: "去续期" })).toHaveAttribute(
      "href",
      "#/portal/certificates/c-temp-expired",
    );
    expect(screen.queryByText("申请重签")).not.toBeInTheDocument();
  });
});

describe("Portal Overview recent connection activity", () => {
  const liveConn = () => ({
    id: "s-live",
    userId: "u-test",
    certificateId: "c-live",
    startedAt: new Date(Date.now() - 60000).toISOString(),
    endedAt: null,
    sourceAddr: "127.0.0.1",
    vpn: "10.8.0.2",
    bytesIn: 1024,
    bytesOut: 2048,
    inferred: false,
  });
  const liveCert = () => ({
    id: "c-live",
    name: "work-pc",
    certStatus: "valid",
    notAfter: "2027-12-21T00:00:00Z",
    config_ready: true,
    platform: "Windows",
  });

  it("marks the ongoing session with the breathing green online badge", () => {
    mocks.portal.certificates = [liveCert() as never];
    mocks.portal.sessions = [liveConn() as never];
    render(<Overview />);
    // Top status card plus the recent-connection row both carry the online badge.
    const tags = screen.getAllByText("在线");
    expect(tags.length).toBeGreaterThanOrEqual(2);
    expect(tags.every((el) => el.className.includes("text-ok"))).toBe(true);
    // Every badge renders the breathing halo dot (OnlineBadge), not a plain tag.
    expect(tags.every((el) => el.querySelector(".animate-breathe") !== null)).toBe(true);
    expect(screen.queryByText("进行中")).not.toBeInTheDocument();
  });

  it("never fakes online state while collection is stale", () => {
    mocks.portal.certificates = [liveCert() as never];
    mocks.portal.sessions = [liveConn() as never];
    mocks.portal.stale = true;
    render(<Overview />);
    // Stale collection degrades to skeletons: no online claim anywhere.
    expect(screen.queryByText("在线")).not.toBeInTheDocument();
    expect(screen.queryByText("进行中")).not.toBeInTheDocument();
  });
});

describe("Portal Overview availability card", () => {
  it("renders the availability card among the overview content", () => {
    render(<Overview />);
    expect(screen.getByTestId("availability-card")).toBeInTheDocument();
  });
});
