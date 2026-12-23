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
