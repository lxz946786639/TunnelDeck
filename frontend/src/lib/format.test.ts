import { describe, expect, it } from "vitest";
import { remainingValidity } from "./format";

describe("remainingValidity", () => {
  const now = Date.parse("2026-12-25T00:00:00Z");

  it("shows remaining hours when less than one day remains", () => {
    expect(remainingValidity("2026-12-25T05:30:00Z", now)).toEqual({
      expired: false,
      underOneDay: true,
      text: "剩余 5 小时",
    });
    expect(remainingValidity("2026-12-25T00:30:00Z", now)).toEqual({
      expired: false,
      underOneDay: true,
      text: "剩余 1 小时",
    });
  });

  it("shows remaining days when at least one day remains", () => {
    expect(remainingValidity("2026-12-26T00:00:00Z", now)).toEqual({
      expired: false,
      underOneDay: false,
      text: "剩余 1 天",
    });
    expect(remainingValidity("2026-12-27T05:30:00Z", now)).toEqual({
      expired: false,
      underOneDay: false,
      text: "剩余 2 天",
    });
  });

  it("reports expired and invalid values", () => {
    expect(remainingValidity("2026-12-24T23:59:59Z", now)).toEqual({
      expired: true,
      underOneDay: true,
      text: "已过期",
    });
    expect(remainingValidity(null, now)).toBeNull();
    expect(remainingValidity("not-a-date", now)).toBeNull();
  });
});
