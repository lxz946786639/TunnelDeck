import { render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { RouterProvider } from "../lib/router";
import LoginPage from "./LoginPage";
import { ThemeProvider } from "../state/theme";

const mocks = vi.hoisted(() => ({
  login: vi.fn(),
}));

vi.mock("../state/session", () => ({
  useSession: () => ({ session: null, login: mocks.login }),
}));

vi.mock("./CaptchaField", () => ({
  CaptchaField: () => null,
  useCaptcha: () => ({
    captcha: { captcha_id: "cap-1" },
    loading: false,
    error: "",
    refresh: vi.fn(),
  }),
}));

describe("LoginPage registration notice", () => {
  beforeEach(() => {
    window.location.hash = "#/login";
  });

  it("shows a success banner and pre-fills the account after registration", () => {
    window.location.hash = "#/login?registered=1&u=tester";
    render(
      <ThemeProvider>
        <RouterProvider>
          <LoginPage />
        </RouterProvider>
      </ThemeProvider>,
    );
    expect(screen.getByText("注册成功！请使用账号「tester」登录。")).toBeInTheDocument();
    expect((screen.getByPlaceholderText("请输入用户名") as HTMLInputElement).value).toBe("tester");
    expect(document.activeElement?.id).toBe("pwd");
  });

  it("does not show the banner on a plain login visit", () => {
    window.location.hash = "#/login";
    render(
      <ThemeProvider>
        <RouterProvider>
          <LoginPage />
        </RouterProvider>
      </ThemeProvider>,
    );
    expect(screen.queryByText(/注册成功/)).not.toBeInTheDocument();
  });
});
