import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import Security from "./Security";

const mocks = vi.hoisted(() => ({
  updateDisplayName: vi.fn(),
  logout: vi.fn(),
  myVerificationRequest: vi.fn(),
  submitVerification: vi.fn(),
  session: {
    userId: "u-1",
    login: "zhang.san",
    displayName: "张三",
    role: "user" as const,
    accountType: "long" as "long" | "temp",
    source: "manual" as "manual" | "registration",
    verified: false,
    realName: "",
    mustChangePassword: false,
    startedAt: "2026-01-01T00:00:00Z",
  },
}));

vi.mock("../../state/session", () => ({
  useSession: () => ({
    session: mocks.session,
    logout: mocks.logout,
    updateDisplayName: mocks.updateDisplayName,
  }),
}));

vi.mock("../../api/portal", () => ({
  myVerificationRequest: mocks.myVerificationRequest,
  submitVerification: mocks.submitVerification,
  updateMyProfile: vi.fn(),
  mySystemSettings: vi.fn(() => Promise.resolve({ settings: null })),
}));

vi.mock("../../api/admin", () => ({
  getSystemSettings: vi.fn(() => Promise.resolve({ settings: null })),
}));

beforeEach(() => {
  mocks.updateDisplayName.mockReset().mockResolvedValue(undefined);
  mocks.logout.mockReset();
  mocks.myVerificationRequest.mockReset().mockResolvedValue({ request: null });
  mocks.submitVerification.mockReset();
  mocks.session.accountType = "long";
  mocks.session.source = "manual";
  mocks.session.verified = false;
  mocks.session.realName = "";
});

describe("Security profile card", () => {
  it("lets the user edit their display name and saves it", async () => {
    render(<Security />);
    expect(screen.queryByRole("button", { name: "认证" })).not.toBeInTheDocument();
    const input = screen.getByDisplayValue("张三");
    expect(input).toBeInTheDocument();
    fireEvent.change(input, { target: { value: "李四" } });
    fireEvent.click(screen.getByRole("button", { name: "保存姓名" }));
    await waitFor(() => expect(mocks.updateDisplayName).toHaveBeenCalledWith("李四"));
  });

  it("shows a confirmation after saving", async () => {
    render(<Security />);
    const input = screen.getByDisplayValue("张三");
    fireEvent.change(input, { target: { value: "李四" } });
    fireEvent.click(screen.getByRole("button", { name: "保存姓名" }));
    expect(
      await screen.findByText("姓名已更新，页面顶部与菜单会同步显示新姓名。"),
    ).toBeInTheDocument();
  });
});

describe("Security real-name verification", () => {
  it("submits a real-name application for a registered temporary user", async () => {
    mocks.session.accountType = "temp";
    mocks.session.source = "registration";
    mocks.submitVerification.mockResolvedValue({
      request: {
        id: "v-1",
        user_id: "u-1",
        username: "zhang.san",
        real_name: "李四",
        state: "pending",
        created_at: "2026-01-02T00:00:00Z",
      },
    });
    render(<Security />);
    fireEvent.click(await screen.findByRole("button", { name: "认证" }));
    const dialog = await screen.findByRole("dialog", { name: "实名认证" });
    const input = await within(dialog).findByPlaceholderText("请输入真实姓名");
    fireEvent.change(input, { target: { value: "李四" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "提交认证申请" }));
    await waitFor(() => expect(mocks.submitVerification).toHaveBeenCalledWith("李四"));
    expect(await within(dialog).findByText(/认证申请待管理员审批/)).toBeInTheDocument();
    expect(within(dialog).getByText(/申请姓名：李四/)).toBeInTheDocument();
    expect(within(dialog).queryByRole("button", { name: "提交认证申请" })).not.toBeInTheDocument();
  });
});

describe("Security verification review notes", () => {
  it("shows the rejection review note in the verification dialog", async () => {
    mocks.session.accountType = "temp";
    mocks.session.source = "registration";
    mocks.session.verified = false;
    mocks.myVerificationRequest.mockResolvedValue({
      request: {
        id: "v-reject",
        user_id: "u-1",
        username: "zhang.san",
        display_name: "张三",
        source: "registration",
        role: "user",
        account_type: "temp",
        account_state: "active",
        valid_until: "2026-12-30T00:00:00Z",
        real_name: "李四",
        state: "rejected",
        review_note: "真实姓名与资料不一致",
        created_at: "2026-01-02T00:00:00Z",
      },
    });
    render(<Security />);
    fireEvent.click(await screen.findByRole("button", { name: "认证" }));
    const dialog = await screen.findByRole("dialog", { name: "实名认证" });
    expect(await within(dialog).findByText(/审批意见：真实姓名与资料不一致/)).toBeInTheDocument();
  });

  it("shows an optional approval note on the verified profile", async () => {
    mocks.session.accountType = "long";
    mocks.session.source = "registration";
    mocks.session.verified = true;
    mocks.session.realName = "李四";
    mocks.myVerificationRequest.mockResolvedValue({
      request: {
        id: "v-approved",
        user_id: "u-1",
        username: "zhang.san",
        display_name: "张三",
        source: "registration",
        role: "user",
        account_type: "long",
        account_state: "active",
        real_name: "李四",
        state: "approved",
        review_note: "身份信息核对一致",
        created_at: "2026-01-02T00:00:00Z",
      },
    });
    render(<Security />);
    expect(await screen.findByText(/实名认证审批意见：身份信息核对一致/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "认证" })).not.toBeInTheDocument();
  });
});

describe("Security certificate safety card", () => {
  it("renders the four certificate safety rules", () => {
    render(<Security />);
    expect(screen.getByText("证书安全")).toBeInTheDocument();
    expect(screen.getByText("妥善保管")).toBeInTheDocument();
    expect(screen.getByText("请勿外借")).toBeInTheDocument();
    expect(screen.getByText("一机一用")).toBeInTheDocument();
    expect(screen.getByText("泄漏或遗失")).toBeInTheDocument();
    // 「本人资料」卡片底部本就有一个联系入口，规则行内再嵌入一个。
    expect(screen.getAllByRole("button", { name: "联系管理员" }).length).toBeGreaterThanOrEqual(2);
  });
});
