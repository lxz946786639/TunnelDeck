import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { OnboardingEntry, PortalOnboardingProvider } from "./Onboarding";

const mocks = vi.hoisted(() => ({
  session: {
    userId: "u-test",
    login: "test",
    displayName: "test",
    role: "user" as const,
    accountType: "temp" as const,
    source: "registration" as const,
    verified: false,
    realName: "",
    mustChangePassword: false,
    onboardingCompletedAt: undefined as string | undefined,
    startedAt: "2026-12-25T00:00:00Z",
  },
  portal: {
    certificates: [] as unknown[],
    sessions: [] as unknown[],
    requests: [] as unknown[],
  },
  progress: vi.fn(),
  complete: vi.fn(),
}));

vi.mock("../state/session", () => ({
  useSession: () => ({ session: mocks.session }),
}));

vi.mock("./store", () => ({
  usePortal: () => mocks.portal,
}));

vi.mock("../api/portal", () => ({
  myOnboardingProgress: () => mocks.progress(),
  completeOnboarding: () => mocks.complete(),
}));

function mount() {
  return render(
    <PortalOnboardingProvider>
      <OnboardingEntry />
    </PortalOnboardingProvider>,
  );
}

beforeEach(() => {
  mocks.session.onboardingCompletedAt = undefined;
  mocks.portal.certificates = [];
  mocks.portal.sessions = [];
  mocks.portal.requests = [];
  mocks.progress.mockReset().mockResolvedValue({ client_package_downloaded: false });
  mocks.complete.mockReset().mockResolvedValue({ ok: true });
});

describe("PortalOnboarding auto-open", () => {
  it("opens the wizard on first visit and shows step progress", async () => {
    mount();
    const dialog = await screen.findByRole("dialog");
    expect(dialog).toBeInTheDocument();
    expect(screen.getByText("第 1 步，共 3 步")).toBeInTheDocument();
    expect(screen.getByText("当前还没有证书")).toBeInTheDocument();
  });

  it("does not auto-open for users who already completed the guide", () => {
    mocks.session.onboardingCompletedAt = "2026-12-25T00:00:00Z";
    mount();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });
});

describe("PortalOnboarding steps", () => {
  it("navigates through the three steps with real-data status lines", async () => {
    const user = userEvent.setup();
    mount();
    await screen.findByRole("dialog");

    await user.click(screen.getByRole("button", { name: /下一步/ }));
    expect(screen.getByText("第 2 步，共 3 步")).toBeInTheDocument();
    expect(screen.getByText("尚未检测到客户端下载记录")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: /下一步/ }));
    expect(screen.getByText("第 3 步，共 3 步")).toBeInTheDocument();
    expect(screen.getByText("暂无连接记录")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "完成引导" })).toBeInTheDocument();
  });

  it("shows certificate and connection counts from real data", async () => {
    mocks.portal.certificates = [{ id: "c1" }, { id: "c2" }];
    mocks.portal.sessions = [{ id: "s1", endedAt: "2026-12-24T00:00:00Z" }];
    const user = userEvent.setup();
    mount();
    await screen.findByRole("dialog");
    expect(screen.getByText("已登记 2 张证书")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: /下一步/ }));
    await user.click(screen.getByRole("button", { name: /下一步/ }));
    expect(screen.getByText("已有 1 次连接记录 · 当前未连接")).toBeInTheDocument();
  });

  it("marks a live session as online", async () => {
    mocks.portal.sessions = [{ id: "s1", endedAt: null }];
    const user = userEvent.setup();
    mount();
    await screen.findByRole("dialog");
    await user.click(screen.getByRole("button", { name: /下一步/ }));
    await user.click(screen.getByRole("button", { name: /下一步/ }));
    expect(screen.getByText("已有 1 次连接记录 · 当前在线")).toBeInTheDocument();
  });

  it("counts existing sessions as client-installed even without a download event", async () => {
    mocks.portal.sessions = [{ id: "s1", endedAt: "2026-12-24T00:00:00Z" }];
    const user = userEvent.setup();
    mount();
    await screen.findByRole("dialog");
    await user.click(screen.getByRole("button", { name: /下一步/ }));
    expect(screen.getByText("已有连接记录，客户端已安装并在用")).toBeInTheDocument();
  });
});

describe("PortalOnboarding completion", () => {
  it("calls the API on 完成引导 and closes the dialog", async () => {
    const user = userEvent.setup();
    mount();
    await screen.findByRole("dialog");
    await user.click(screen.getByRole("button", { name: /下一步/ }));
    await user.click(screen.getByRole("button", { name: /下一步/ }));
    await user.click(screen.getByRole("button", { name: "完成引导" }));
    expect(mocks.complete).toHaveBeenCalledOnce();
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    });
  });

  it("treats 跳过引导 and closing as completion too", async () => {
    const user = userEvent.setup();
    mount();
    await screen.findByRole("dialog");
    await user.click(screen.getByRole("button", { name: "跳过引导" }));
    expect(mocks.complete).toHaveBeenCalledOnce();
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    });
  });

  it("does not auto-open again after a fresh mount following completion", async () => {
    const user = userEvent.setup();
    const view = mount();
    await screen.findByRole("dialog");
    await user.click(screen.getByRole("button", { name: "跳过引导" }));
    await waitFor(() => {
      expect(mocks.complete).toHaveBeenCalledOnce();
    });
    // Simulate the next login: server-side completion is now known.
    mocks.session.onboardingCompletedAt = "2026-12-25T01:00:00Z";
    view.unmount();
    mount();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });
});

describe("OnboardingEntry", () => {
  it("shows the completed step count from real data", async () => {
    mocks.portal.certificates = [{ id: "c1" }];
    mount();
    expect(await screen.findByText("已完成 1 / 3 步")).toBeInTheDocument();
    await waitFor(() => {
      expect(mocks.progress).toHaveBeenCalled();
    });
  });

  it("shows the finished state when all steps are done", async () => {
    mocks.portal.certificates = [{ id: "c1" }];
    mocks.portal.sessions = [{ id: "s1", endedAt: "2026-12-24T00:00:00Z" }];
    mocks.progress.mockResolvedValue({ client_package_downloaded: true });
    mount();
    expect(await screen.findByText("已完成全部步骤")).toBeInTheDocument();
  });

  it("shows the finished state from sessions alone when the download was anonymous", async () => {
    mocks.portal.certificates = [{ id: "c1" }];
    mocks.portal.sessions = [{ id: "s1", endedAt: "2026-12-24T00:00:00Z" }];
    mocks.progress.mockResolvedValue({ client_package_downloaded: false });
    mount();
    expect(await screen.findByText("已完成全部步骤")).toBeInTheDocument();
  });

  it("reopens the wizard from the persistent entry", async () => {
    mocks.session.onboardingCompletedAt = "2026-12-25T00:00:00Z";
    const user = userEvent.setup();
    mount();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "查看引导" }));
    expect(await screen.findByRole("dialog")).toBeInTheDocument();
  });
});
