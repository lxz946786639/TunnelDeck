import { describe, expect, it } from "vitest";
import { fromApiOperation } from "./ops";
import type { ApiOperation } from "../api/types";

const baseOp: ApiOperation = {
  id: "40efcdac-0f57-4b14-9ba1-d229e535cd16",
  type: "certificate_rotate",
  target_type: "certificate",
  target_id: "bb494861-4052-4da4-bff1-14c87da27506",
  state: "succeeded",
  request_id: "req-1",
  current_step: 3,
  attempts: 1,
  created_at: "2026-12-25T15:29:45Z",
  updated_at: "2026-12-25T15:29:46Z",
};

describe("fromApiOperation", () => {
  it("maps the server-provided description, actor and target name", () => {
    const op = fromApiOperation({
      ...baseOp,
      actor: "linxiuzi",
      target_name: "T-VPN1",
      summary: "轮换证书“T-VPN1”：以新通用名称重新签发（test1 → test1-r1）",
    });
    expect(op.title).toBe("证书轮换");
    expect(op.initiator).toBe("linxiuzi");
    expect(op.target).toBe("证书 · T-VPN1");
    expect(op.targetName).toBe("T-VPN1");
    expect(op.summary).toContain("轮换证书");
  });

  it("falls back to the raw target id and empty initiator", () => {
    const op = fromApiOperation({ ...baseOp });
    expect(op.initiator).toBe("");
    expect(op.target).toBe("证书 · bb494861-4052-4da4-bff1-14c87da27506");
    expect(op.summary).toBeUndefined();
  });

  it("renders a bare Chinese target label when no target id exists", () => {
    const op = fromApiOperation({
      ...baseOp,
      type: "server_restart",
      target_type: "system",
      target_id: undefined,
    });
    expect(op.target).toBe("系统");
    expect(op.title).toBe("受控重启");
  });
});
