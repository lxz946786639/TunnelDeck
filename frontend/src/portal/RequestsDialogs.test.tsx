import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { MyRequestsDialog } from "./RequestsDialogs";
import { RouterProvider } from "../lib/router";

const mocks = vi.hoisted(() => ({
  requests: [] as Array<Record<string, unknown>>,
  stale: false,
  error: "",
  refresh: vi.fn(),
  myCertificateRequestDetail: vi.fn(),
}));

vi.mock("./store", () => ({
  usePortal: () => ({
    certificates: [],
    requests: mocks.requests,
    oneTimeCredentials: [],
    sessions: [],
    stale: mocks.stale,
    error: mocks.error,
    refresh: mocks.refresh,
  }),
}));

vi.mock("../state/systemSettings", () => ({
  useSystemSettings: () => ({
    temp_cert_validity_hours: 12,
  }),
}));

vi.mock("../api/portal", () => ({
  myCertificateRequestDetail: mocks.myCertificateRequestDetail,
}));

const request = {
  id: "r-1",
  userId: "u-1",
  certificateId: "c-1",
  certificateType: "normal",
  kind: "new_certificate",
  certificateName: "T-VPN1",
  platform: "Windows",
  reason: "日常办公",
  status: "approved",
  displayState: "completed",
  createdAt: "2026-12-25T08:45:00Z",
  reviewedAt: "2026-12-25T08:50:00Z",
  validityDays: 365,
  fixedIp: "",
  vpnCredentialMode: "auto",
  credentialDeliveryReady: true,
};

beforeEach(() => {
  window.history.replaceState(null, "", window.location.pathname);
  mocks.requests = [request];
  mocks.stale = false;
  mocks.error = "";
  mocks.refresh.mockClear();
  mocks.myCertificateRequestDetail.mockReset();
  mocks.myCertificateRequestDetail.mockResolvedValue({
    audits: [
      {
        id: "a-1",
        action: "certificate_request.submit",
        actor: "test1",
        created_at: "2026-12-25T08:45:00Z",
        result: "succeeded",
      },
    ],
    operations: [],
  });
});

const renderDialog = (props: Partial<Parameters<typeof MyRequestsDialog>[0]> = {}) =>
  render(
    <RouterProvider>
      <MyRequestsDialog open onClose={() => undefined} {...props} />
    </RouterProvider>,
  );

describe("MyRequestsDialog", () => {
  it("lists requests and switches to the records view in the same dialog", async () => {
    renderDialog();
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    expect(screen.getByText("我的申请")).toBeInTheDocument();
    expect(screen.getByText("新增证书 · T-VPN1")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "查看处理记录" }));
    await waitFor(() => expect(mocks.myCertificateRequestDetail).toHaveBeenCalledWith("r-1"));
    const dialog = screen.getByRole("dialog");
    expect(within(dialog).getByText("申请信息")).toBeInTheDocument();
    expect(within(dialog).getByText("处理记录")).toBeInTheDocument();
    await waitFor(() => expect(within(dialog).getByText("提交申请")).toBeInTheDocument());

    fireEvent.click(within(dialog).getByRole("button", { name: "返回列表" }));
    expect(within(dialog).getByText("新增证书 · T-VPN1")).toBeInTheDocument();
  });

  it("opens directly on the records view when a certificate has exactly one request", async () => {
    renderDialog({ certificateId: "c-1" });
    await waitFor(() => expect(mocks.myCertificateRequestDetail).toHaveBeenCalledWith("r-1"));
    const dialog = screen.getByRole("dialog");
    expect(within(dialog).getByText("申请处理记录")).toBeInTheDocument();
    expect(within(dialog).getByText("申请信息")).toBeInTheDocument();
    expect(within(dialog).queryByText("返回列表")).not.toBeInTheDocument();
  });

  it("shows an empty state when the certificate has no requests", () => {
    mocks.requests = [];
    renderDialog({ certificateId: "c-none" });
    expect(screen.getByText("暂无申请")).toBeInTheDocument();
    expect(mocks.myCertificateRequestDetail).not.toHaveBeenCalled();
  });
});
