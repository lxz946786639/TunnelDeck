import { render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import PublicHelpPage from "./PublicHelpPage";
import HelpContent from "../portal/HelpContent";

const mocks = vi.hoisted(() => ({
  clients: [] as unknown[],
}));

vi.mock("../portal/portalApi", () => ({
  clientDownloads: (): Promise<unknown[]> => Promise.resolve(mocks.clients),
  clientPackageDownloadUrl: (id: string) => "/api/v1/client-packages/" + id + "/download",
}));

beforeEach(() => {
  mocks.clients = [];
});

describe("PublicHelpPage", () => {
  it("renders the pre-login help content without the account quota FAQ", async () => {
    render(<PublicHelpPage />);
    expect(screen.getByText("返回登录")).toBeInTheDocument();
    // The client list fetch resolves to an empty published list.
    expect(await screen.findByText("暂无已发布客户端")).toBeInTheDocument();
    expect(screen.getByText("证书快到期了怎么办？")).toBeInTheDocument();
    expect(screen.queryByText("我最多可以登记几台证书？")).not.toBeInTheDocument();
    // 证书安全教育问答对匿名访客同样可见。
    expect(screen.getByText("证书泄漏或遗失了怎么办？")).toBeInTheDocument();
    expect(screen.getByText("一张证书可以在多台设备上使用吗？")).toBeInTheDocument();
    expect(screen.getByText("续期证书后需要重新下载配置吗？")).toBeInTheDocument();
  });
});

describe("HelpContent certLimit", () => {
  it("shows the quota FAQ only when certLimit is provided", async () => {
    const { rerender } = render(<HelpContent />);
    expect(await screen.findByText("暂无已发布客户端")).toBeInTheDocument();
    expect(screen.queryByText("我最多可以登记几台证书？")).not.toBeInTheDocument();

    rerender(<HelpContent certLimit={5} />);
    expect(screen.getByText("我最多可以登记几台证书？")).toBeInTheDocument();
    expect(screen.getByText(/每人最多 5 台有效证书/)).toBeInTheDocument();
  });
});
