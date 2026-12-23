import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { apiFetch } from "../api/client";
import { SessionProvider, useSession } from "./session";

const admin = {
  id: "u-1",
  username: "admin",
  display_name: "管理员",
  role: "admin",
  account_type: "long",
  state: "active",
  must_change_password: false,
};

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function Probe() {
  const { status, session, retrySession } = useSession();
  return (
    <div>
      <span data-testid="status">{status}</span>
      <span data-testid="user">{session?.login ?? "none"}</span>
      <button onClick={retrySession}>retry</button>
    </div>
  );
}

describe("SessionProvider", () => {
  it("shows unavailable instead of logging out on a network failure and can retry", async () => {
    const fetchMock = vi
      .fn()
      .mockRejectedValueOnce(new TypeError("network down"))
      .mockResolvedValueOnce(jsonResponse({ user: admin, csrf_token: "csrf" }));
    vi.stubGlobal("fetch", fetchMock);
    render(
      <SessionProvider>
        <Probe />
      </SessionProvider>,
    );
    await waitFor(() => expect(screen.getByTestId("status")).toHaveTextContent("unavailable"));
    expect(screen.getByTestId("user")).toHaveTextContent("none");

    fireEvent.click(screen.getByRole("button", { name: "retry" }));
    await waitFor(() => expect(screen.getByTestId("status")).toHaveTextContent("authenticated"));
    expect(screen.getByTestId("user")).toHaveTextContent("admin");
  });

  it("clears the session and returns to anonymous on a business API 401", async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse({ user: admin, csrf_token: "csrf" }))
      .mockResolvedValueOnce(
        jsonResponse(
          { error: { code: "UNAUTHENTICATED", message: "会话已失效", request_id: "req-401" } },
          401,
        ),
      );
    vi.stubGlobal("fetch", fetchMock);
    render(
      <SessionProvider>
        <Probe />
      </SessionProvider>,
    );
    await waitFor(() => expect(screen.getByTestId("status")).toHaveTextContent("authenticated"));

    await act(async () => {
      await apiFetch("/certificates").catch(() => undefined);
    });
    await waitFor(() => expect(screen.getByTestId("status")).toHaveTextContent("anonymous"));
    expect(screen.getByTestId("user")).toHaveTextContent("none");
  });
});
