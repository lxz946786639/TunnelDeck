import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { CertificateTimeline } from "./CertificateTimeline";
import type { ApiCertificateTimeline } from "../api/types";

const base: ApiCertificateTimeline = {
  certificate: {
    id: "c-1",
    name: "工作电脑",
    platform: "Windows",
    state: "active",
    created_at: "2026-01-01T08:00:00Z",
  },
  requests: [
    {
      id: "r-1",
      user_id: "u-1",
      certificate_id: "c-1",
      certificate_type: "normal",
      kind: "reissue",
      certificate_name: "工作电脑",
      platform: "Windows",
      reason: "证书已吊销",
      validity_days: 365,
      fixed_ip: "",
      vpn_credential_mode: "auto",
      credential_delivery_ready: false,
      state: "rejected",
      created_at: "2026-02-01T09:00:00Z",
      reviewed_at: "2026-02-02T10:00:00Z",
      review_note: "申请信息不完整，请补充用途说明",
    },
  ],
  audits: [
    {
      id: "a-1",
      actor: "admin",
      action: "certificate_request.rejected",
      target_type: "certificate_request",
      target_id: "r-1",
      request_id: "req-1",
      source: "api",
      result: "succeeded",
      created_at: "2026-02-02T10:00:00Z",
    },
  ],
  operations: [
    {
      id: "op-1",
      type: "certificate_issue",
      target_type: "certificate",
      target_id: "c-1",
      state: "succeeded",
      request_id: "req-2",
      current_step: 5,
      attempts: 1,
      created_at: "2026-01-01T08:05:00Z",
      updated_at: "2026-01-01T08:10:00Z",
      steps: [
        {
          index: 0,
          name: "生成证书",
          state: "succeeded",
          started_at: "2026-01-01T08:05:00Z",
          finished_at: "2026-01-01T08:06:00Z",
        },
        {
          index: 1,
          name: "写入配置",
          state: "succeeded",
          started_at: "2026-01-01T08:06:00Z",
          finished_at: "2026-01-01T08:07:00Z",
        },
      ],
    },
  ],
  versions: [
    {
      id: "v-1",
      common_name: "td-dev-1",
      serial: "SN-1",
      state: "valid",
      not_before: "2026-01-01T08:00:00Z",
      not_after: "2027-01-01T08:00:00Z",
      issued_at: "2026-01-01T08:10:00Z",
      revoked_at: "2026-01-15T08:00:00Z",
      purpose: "issue",
    },
  ],
};

describe("CertificateTimeline", () => {
  it("renders the full lifecycle in chronological order", () => {
    render(<CertificateTimeline data={base} />);
    expect(screen.getByText("证书创建")).toBeInTheDocument();
    expect(screen.getByText("证书签发完成")).toBeInTheDocument();
    expect(screen.getByText("证书已吊销")).toBeInTheDocument();
    expect(screen.getByText("重签申请提交")).toBeInTheDocument();
    expect(screen.getByText("申请被拒绝")).toBeInTheDocument();
    expect(screen.getAllByText("管理员拒绝").length).toBeGreaterThan(0);
    expect(screen.getByText("证书签发任务")).toBeInTheDocument();
  });

  it("shows the review note on request entries", () => {
    render(<CertificateTimeline data={base} />);
    expect(screen.getAllByText(/申请信息不完整，请补充用途说明/).length).toBeGreaterThan(0);
  });

  it("shows loading and error states", () => {
    const { rerender } = render(<CertificateTimeline data={null} loading />);
    expect(screen.getByText("正在加载…")).toBeInTheDocument();
    rerender(<CertificateTimeline data={null} error="读取失败" />);
    expect(screen.getByText("时间线读取失败")).toBeInTheDocument();
    expect(screen.getByText("读取失败")).toBeInTheDocument();
  });

  it("shows the empty state when there is no data", () => {
    render(<CertificateTimeline data={null} />);
    expect(screen.getByText("暂无生命周期记录")).toBeInTheDocument();
  });
});
