import { beforeEach, describe, expect, it, vi } from "vitest";
import { apiBlob, apiFetch, setCsrfToken, setUnauthorizedHandler } from "./client";

describe("api client mutation and download handling", () => {
  beforeEach(() => setCsrfToken("csrf-test"));

  it("sends the CSRF header on multipart upload without forcing JSON content type", async () => {
    const fetchMock = vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      const headers = init?.headers as Headers;
      expect(headers.get("X-CSRF-Token")).toBe("csrf-test");
      expect(headers.get("Content-Type")).toBeNull();
      return new Response(JSON.stringify({ ok: true }), { status: 200 });
    });
    vi.stubGlobal("fetch", fetchMock);
    const form = new FormData();
    form.set("archive", new Blob(["x"]), "package.zip");
    await expect(
      apiFetch<{ ok: boolean }>("/client-packages/upload", { method: "POST", body: form }),
    ).resolves.toEqual({ ok: true });
  });

  it("notifies the session layer when a binary download receives 401", async () => {
    const unauthorized = vi.fn();
    setUnauthorizedHandler(unauthorized);
    vi.stubGlobal(
      "fetch",
      vi.fn(
        async () =>
          new Response(
            JSON.stringify({
              error: { code: "UNAUTHENTICATED", message: "会话失效", request_id: "req-blob" },
            }),
            { status: 401 },
          ),
      ),
    );
    await expect(apiBlob("/me/certificates/d-1/profile")).rejects.toMatchObject({
      status: 401,
      requestId: "req-blob",
    });
    expect(unauthorized).toHaveBeenCalledOnce();
    setUnauthorizedHandler(null);
  });
});
