import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import HelpContent from "./HelpContent";
import type { ApiClientPackage } from "../api/types";

const mocks = vi.hoisted(() => ({
  clients: [] as ApiClientPackage[],
  failure: null as Error | null,
}));

vi.mock("./portalApi", () => ({
  clientDownloads: (): Promise<ApiClientPackage[]> =>
    mocks.failure ? Promise.reject(mocks.failure) : Promise.resolve(mocks.clients),
  clientPackageDownloadUrl: (id: string) => "/api/v1/client-packages/" + id + "/download",
}));

function pkg(overrides: Partial<ApiClientPackage> & { id: string }): ApiClientPackage {
  return {
    platform: "Windows",
    name: "OpenVPN Connect",
    version: "3.9.1.5153",
    kind: "package",
    storage_ref: "packages/openvpn.msi",
    external_url: "",
    sha256: "",
    description: "",
    state: "published",
    created_by: null,
    created_at: "2026-12-28T00:00:00Z",
    published_at: "2026-12-28T00:00:00Z",
    ...overrides,
  };
}

// Mirrors the deployed seed: two Windows installers, two macOS installers and
// store links, plus one unknown platform to exercise the trailing group.
function seedClients(): ApiClientPackage[] {
  return [
    pkg({ id: "win-x64", description: "OpenVPN Connect 3 for Windows x64", sha256: "aa11bb22" }),
    pkg({ id: "win-x86", description: "OpenVPN Connect 3 for Windows x86", storage_ref: "" }),
    pkg({
      id: "mac-arm",
      platform: "macOS",
      description: "OpenVPN Connect 3 for macOS Apple Silicon",
      version: "3.9.2.6318",
      published_at: "2026-12-27T00:00:00Z",
    }),
    pkg({
      id: "mac-intel",
      platform: "macOS",
      description: "OpenVPN Connect 3 for macOS Intel",
      version: "3.9.3.1000",
    }),
    pkg({
      id: "ios-app",
      platform: "iOS",
      kind: "link",
      version: "App Store",
      external_url: "https://apps.apple.com/us/app/openvpn-connect/id590379981",
      description: "iOS 版请通过 App Store 安装 OpenVPN Connect。",
    }),
    pkg({
      id: "android-play",
      platform: "Android",
      kind: "link",
      version: "Google Play",
      external_url: "https://play.google.com/store/apps/details?id=net.openvpn.openvpn",
      description: "Android 版请通过 Google Play 安装 OpenVPN Connect。",
    }),
    pkg({ id: "symbian", platform: "Symbian", version: "1.0", description: "老设备专用包" }),
  ];
}

async function renderDownloadCard() {
  render(<HelpContent />);
  // The client list resolves asynchronously; wait for the loading placeholder
  // to disappear before querying the cards.
  await waitFor(() => {
    expect(screen.queryByText("加载中…")).not.toBeInTheDocument();
  });
  const heading = screen.getByRole("heading", { name: "客户端下载" });
  const card = heading.closest("section");
  if (!card) throw new Error("download card section not found");
  return within(card);
}

beforeEach(() => {
  mocks.clients = [];
  mocks.failure = null;
});

describe("HelpContent client download cards", () => {
  it("groups packages into platform cards with known platforms first", async () => {
    mocks.clients = seedClients();
    const card = await renderDownloadCard();
    // Order: Windows -> macOS -> iOS -> Android -> (Linux absent) -> unknown.
    const labels = ["Windows", "macOS", "iOS", "Android", "Symbian"];
    const elements = labels.map((label) => card.getByText(label));
    for (let i = 1; i < elements.length; i += 1) {
      const pos = elements[i - 1].compareDocumentPosition(elements[i]);
      expect(pos & Node.DOCUMENT_POSITION_FOLLOWING).not.toBe(0);
    }
    // Each package lands in its platform card, not in a flat list.
    expect(card.getByText("OpenVPN Connect 3 for Windows x64")).toBeInTheDocument();
    expect(card.getByText("OpenVPN Connect 3 for macOS Apple Silicon")).toBeInTheDocument();
    expect(card.getByText("老设备专用包")).toBeInTheDocument();
  });

  it("shows the newest published version in each card header", async () => {
    mocks.clients = seedClients();
    const card = await renderDownloadCard();
    // macOS card subtitle follows the newest published_at (mac-intel), while
    // the older row keeps its own version line.
    expect(card.getByText("v3.9.3.1000")).toBeInTheDocument();
    expect(card.getByText(/v3\.9\.2\.6318/)).toBeInTheDocument();
    // Store-link platforms summarize with the store name from the version.
    expect(card.getByText("App Store")).toBeInTheDocument();
    expect(card.getByText("Google Play")).toBeInTheDocument();
  });

  it("downloads packages and exposes store links", async () => {
    mocks.clients = seedClients();
    Object.defineProperty(window, "location", { configurable: true, value: { href: "" } });
    const card = await renderDownloadCard();
    const downloadButtons = card.getAllByRole("button", { name: "下载" });
    // win-x64 comes first in DOM order.
    fireEvent.click(downloadButtons[0]);
    expect(window.location.href).toBe("/api/v1/client-packages/win-x64/download");
    // A package without storage_ref cannot be downloaded.
    expect(downloadButtons[1]).toBeDisabled();
    const links = card.getAllByRole("link", { name: "打开链接" });
    expect(links).toHaveLength(2);
    expect(links[0]).toHaveAttribute(
      "href",
      "https://apps.apple.com/us/app/openvpn-connect/id590379981",
    );
    expect(links[1]).toHaveAttribute(
      "href",
      "https://play.google.com/store/apps/details?id=net.openvpn.openvpn",
    );
    expect(
      card.getByText("https://play.google.com/store/apps/details?id=net.openvpn.openvpn"),
    ).toBeInTheDocument();
  });

  it("keeps the SHA-256 behind a collapsed disclosure", async () => {
    mocks.clients = [pkg({ id: "win-x64", sha256: "abc123def456" })];
    const { container } = render(<HelpContent />);
    expect(await screen.findByText("校验 SHA-256")).toBeInTheDocument();
    const details = container.querySelector("details");
    expect(details).not.toBeNull();
    expect((details as HTMLDetailsElement).open).toBe(false);
    expect(details!.textContent).toContain("abc123def456");
  });

  it("shows the empty state when nothing is published", async () => {
    render(<HelpContent />);
    expect(await screen.findByText("暂无已发布客户端")).toBeInTheDocument();
  });

  it("surfaces the fetch failure message", async () => {
    mocks.failure = new Error("客户端列表读取失败");
    render(<HelpContent />);
    expect(await screen.findByText("客户端列表读取失败")).toBeInTheDocument();
  });
});
