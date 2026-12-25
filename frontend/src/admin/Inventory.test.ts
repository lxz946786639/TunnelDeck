import { describe, expect, it } from "vitest";
import { canDelete } from "./Inventory";

describe("admin certificate delete predicate", () => {
  it("allows deletion of failed issuances while live operations still block", () => {
    expect(canDelete({ certStatus: "failed" } as never)).toBe(true);
    expect(canDelete({ certStatus: "valid" } as never)).toBe(true);
    expect(canDelete({ certStatus: "revoked" } as never)).toBe(true);
    expect(canDelete({ certStatus: "pending" } as never)).toBe(false);
    expect(canDelete({ certStatus: "issuing" } as never)).toBe(false);
    expect(canDelete({ certStatus: "revoking" } as never)).toBe(false);
  });
});
