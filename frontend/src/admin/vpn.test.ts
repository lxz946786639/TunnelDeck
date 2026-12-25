import { describe, expect, it } from "vitest";
import { sessionEndReasonLabel } from "./vpn";

describe("sessionEndReasonLabel", () => {
  it("maps every known backend reason code to Chinese", () => {
    expect(sessionEndReasonLabel("admin_disconnect")).toBe("管理员断开");
    expect(sessionEndReasonLabel("absent_from_status")).toBe("连接中断");
    expect(sessionEndReasonLabel("client_disconnect_hook")).toBe("客户端断开");
    expect(sessionEndReasonLabel("certificate_expired")).toBe("证书到期");
    expect(sessionEndReasonLabel("certificate_lifecycle")).toBe("证书吊销/换发");
    expect(sessionEndReasonLabel("certificate_migration")).toBe("证书迁移");
  });

  it("falls back to the raw code for unknown reasons and keeps empty as empty", () => {
    expect(sessionEndReasonLabel("future_reason")).toBe("future_reason");
    expect(sessionEndReasonLabel("")).toBe("");
  });
});
