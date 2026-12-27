import { render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { invalidateSystemSettings, useSystemSettings } from "./systemSettings";

const mocks = vi.hoisted(() => ({
  role: null as "admin" | "user" | null,
  getSystemSettings: vi.fn(),
  mySystemSettings: vi.fn(),
}));

vi.mock("./session", () => ({
  useSession: () => ({ session: mocks.role ? { role: mocks.role } : null }),
}));

vi.mock("../api/admin", () => ({
  getSystemSettings: () => mocks.getSystemSettings(),
}));

vi.mock("../api/portal", () => ({
  mySystemSettings: () => mocks.mySystemSettings(),
}));

function Probe() {
  const settings = useSystemSettings();
  return <span data-testid="min">{settings.password_min_length}</span>;
}

beforeEach(() => {
  mocks.role = null;
  mocks.getSystemSettings.mockReset();
  mocks.mySystemSettings.mockReset().mockResolvedValue({ settings: {} });
  invalidateSystemSettings();
});

describe("useSystemSettings", () => {
  it("never calls the admin-only endpoint for regular users", async () => {
    mocks.role = "user";
    mocks.mySystemSettings.mockResolvedValue({ settings: { password_min_length: 8 } });
    render(<Probe />);
    // Portal values still merge over the defaults.
    await waitFor(() => expect(mocks.mySystemSettings).toHaveBeenCalled());
    await waitFor(() => expect(screen.getByTestId("min")).toHaveTextContent("8"));
    expect(mocks.getSystemSettings).not.toHaveBeenCalled();
  });

  it("never calls the admin-only endpoint for anonymous visitors", async () => {
    mocks.role = null;
    render(<Probe />);
    expect(screen.getByTestId("min")).toHaveTextContent("6");
    await waitFor(() => expect(mocks.mySystemSettings).toHaveBeenCalled());
    expect(mocks.getSystemSettings).not.toHaveBeenCalled();
  });

  it("loads the admin settings for administrators", async () => {
    mocks.role = "admin";
    mocks.getSystemSettings.mockResolvedValue({ settings: { password_min_length: 10 } });
    render(<Probe />);
    await waitFor(() => expect(mocks.getSystemSettings).toHaveBeenCalled());
    await waitFor(() => expect(screen.getByTestId("min")).toHaveTextContent("10"));
  });
});
