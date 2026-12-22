import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { ToastProvider } from "../../ds/overlay";
import ClientEndpointPage from "./ClientEndpoint";

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

describe("ClientEndpointPage", () => {
  it("guides first-time configuration and saves without a deployment default", async () => {
    let saved = false;
    const fetchMock = vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === "PUT") {
        const input = JSON.parse(String(init.body)) as { remote_host: string; remote_port: number };
        saved = true;
        return jsonResponse({
          ok: true,
          configured: true,
          endpoint: { ...input, updated_at: "2026-01-01T00:00:00Z" },
        });
      }
      return jsonResponse(
        saved
          ? {
              configured: true,
              endpoint: {
                remote_host: "vpn.example.com",
                remote_port: 1194,
                updated_at: "2026-01-01T00:00:00Z",
              },
            }
          : { configured: false, endpoint: null },
      );
    });
    vi.stubGlobal("fetch", fetchMock);
    render(
      <ToastProvider>
        <ClientEndpointPage />
      </ToastProvider>,
    );
    expect(await screen.findByText("尚未配置客户端接入地址")).toBeInTheDocument();
    expect(screen.queryByPlaceholderText(/172\.16\.30\.227/)).not.toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("服务器地址"), { target: { value: "vpn.example.com" } });
    fireEvent.change(screen.getByLabelText("端口"), { target: { value: "1194" } });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "保存" }));
    });
    await waitFor(() =>
      expect(screen.getByText(/当前生效：vpn\.example\.com:1194/)).toBeInTheDocument(),
    );
    expect(screen.getByText("客户端接入地址已保存")).toBeInTheDocument();
  });
});
