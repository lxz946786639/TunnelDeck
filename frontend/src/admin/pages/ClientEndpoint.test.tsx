import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { ToastProvider } from "../../ds/overlay";
import ClientEndpoint from "./ClientEndpoint";

const mocks = vi.hoisted(() => ({
  getClientEndpoint: vi.fn(),
  saveClientEndpoint: vi.fn(),
  testClientEndpoint: vi.fn(),
  getEndpointMonitor: vi.fn(),
  saveEndpointMonitor: vi.fn(),
}));

vi.mock("../../api/admin", () => ({
  getClientEndpoint: mocks.getClientEndpoint,
  saveClientEndpoint: mocks.saveClientEndpoint,
  testClientEndpoint: mocks.testClientEndpoint,
  getEndpointMonitor: mocks.getEndpointMonitor,
  saveEndpointMonitor: mocks.saveEndpointMonitor,
}));

type MonitorCheck = { checked_at: string; ok: boolean; latency_ms: number | null; error?: string };
type MonitorFixture = {
  settings: { enabled: boolean; interval_seconds: number; window_days: number };
  stats: {
    total_checks: number;
    ok_checks: number;
    availability_percent: number | null;
    last_check: MonitorCheck | null;
    recent: MonitorCheck[];
  };
};

const disabledMonitor: MonitorFixture = {
  settings: { enabled: false, interval_seconds: 60, window_days: 7 },
  stats: {
    total_checks: 0,
    ok_checks: 0,
    availability_percent: null,
    last_check: null,
    recent: [],
  },
};

type SetupOverrides = {
  endpointResult?: {
    endpoint: { remote_host: string; remote_port: number; updated_at?: string } | null;
    configured: boolean;
    effective: { remote_host: string; remote_port: number; source: "saved" | "auto" } | null;
  };
  monitor?: typeof disabledMonitor;
  testResult?: { ok: boolean; latency_ms: number; error: string };
};

function setup(overrides: SetupOverrides = {}) {
  mocks.getClientEndpoint.mockResolvedValue(
    overrides.endpointResult ?? { endpoint: null, configured: false, effective: null },
  );
  mocks.getEndpointMonitor.mockResolvedValue(overrides.monitor ?? disabledMonitor);
  mocks.saveClientEndpoint.mockResolvedValue({ ok: true });
  mocks.testClientEndpoint.mockResolvedValue(
    overrides.testResult ?? {
      ok: true,
      latency_ms: 42,
      error: "",
      remote_host: "172.16.30.227",
      remote_port: 1195,
      source: "auto",
      checked_at: "2026-12-26T15:00:00Z",
    },
  );
  mocks.saveEndpointMonitor.mockResolvedValue({ ok: true });
  return render(
    <ToastProvider>
      <ClientEndpoint />
    </ToastProvider>,
  );
}

describe("ClientEndpoint page", () => {
  it("prefills the form from the auto-discovered default and marks it unsaved", async () => {
    setup({
      endpointResult: {
        endpoint: null,
        configured: false,
        effective: { remote_host: "172.16.30.227", remote_port: 1195, source: "auto" },
      },
    });
    expect(await screen.findByDisplayValue("172.16.30.227")).toBeInTheDocument();
    expect(screen.getByDisplayValue("1195")).toBeInTheDocument();
    expect(screen.getByText("默认值，未保存")).toBeInTheDocument();
    expect(screen.getByText("正在使用默认接入地址")).toBeInTheDocument();
    expect(screen.queryByText("尚未配置客户端接入地址")).not.toBeInTheDocument();
  });

  it("warns when neither a saved endpoint nor an auto default exists", async () => {
    setup();
    expect(await screen.findByText("尚未配置客户端接入地址")).toBeInTheDocument();
    expect(screen.queryByText("默认值，未保存")).not.toBeInTheDocument();
    // 无生效地址时测试按钮禁用。
    expect(screen.getByRole("button", { name: "测试连通性" })).toBeDisabled();
  });

  it("shows saved endpoint as the effective address", async () => {
    setup({
      endpointResult: {
        endpoint: {
          remote_host: "203.0.113.7",
          remote_port: 1195,
          updated_at: "2026-12-26T14:00:00Z",
        },
        configured: true,
        effective: { remote_host: "203.0.113.7", remote_port: 1195, source: "saved" },
      },
    });
    // 「当前生效」行由多个文本节点拼接，用正则匹配整行文本。
    expect(await screen.findByText(/203\.0\.113\.7:1195/)).toBeInTheDocument();
    expect(screen.queryByText("默认值，未保存")).not.toBeInTheDocument();
  });

  it("runs a connectivity test and shows the latency on success", async () => {
    setup({
      endpointResult: {
        endpoint: null,
        configured: false,
        effective: { remote_host: "172.16.30.227", remote_port: 1195, source: "auto" },
      },
    });
    const button = await screen.findByRole("button", { name: "测试连通性" });
    await waitFor(() => expect(button).toBeEnabled());
    fireEvent.click(button);
    expect(await screen.findByText("连接正常 · 延迟 42ms")).toBeInTheDocument();
    expect(mocks.testClientEndpoint).toHaveBeenCalledTimes(1);
  });

  it("shows the failure reason when the connectivity test fails", async () => {
    setup({
      endpointResult: {
        endpoint: null,
        configured: false,
        effective: { remote_host: "172.16.30.227", remote_port: 1195, source: "auto" },
      },
      testResult: {
        ok: false,
        latency_ms: 0,
        error: "对端在连接建立后重置或关闭了连接（端口转发/隧道的后端可能不可达）",
      },
    });
    const button = await screen.findByRole("button", { name: "测试连通性" });
    await waitFor(() => expect(button).toBeEnabled());
    fireEvent.click(button);
    expect(
      await screen.findByText("对端在连接建立后重置或关闭了连接（端口转发/隧道的后端可能不可达）"),
    ).toBeInTheDocument();
  });

  it("explains that monitoring is disabled before any data exists", async () => {
    setup();
    expect(
      await screen.findByText("可用性监控未启用，开启后这里将显示可用性百分比与探测记录。"),
    ).toBeInTheDocument();
  });

  it("renders availability stats when monitoring produced checks", async () => {
    const recent = Array.from({ length: 4 }, (_, index) => ({
      checked_at: `2026-12-26T15:0${index}:00Z`,
      ok: index !== 2,
      latency_ms: index === 2 ? null : 30 + index,
      error: index === 2 ? "探测失败" : undefined,
    }));
    setup({
      monitor: {
        settings: { enabled: true, interval_seconds: 60, window_days: 7 },
        stats: {
          total_checks: 4,
          ok_checks: 3,
          availability_percent: 75,
          last_check: recent[3],
          recent: [...recent].reverse(),
        },
      },
    });
    expect(await screen.findByText("75.00%")).toBeInTheDocument();
    expect(screen.getByText("可用性 · 近 7 天")).toBeInTheDocument();
    expect(screen.getByText("共 4 次探测，成功 3 次")).toBeInTheDocument();
    expect(screen.getByRole("img", { name: "最近探测记录条" })).toBeInTheDocument();
  });

  it("saves monitor settings only after a change", async () => {
    setup();
    await screen.findByText("可用性监控未启用，开启后这里将显示可用性百分比与探测记录。");
    fireEvent.click(screen.getByRole("button", { name: "监控设置" }));
    expect(
      await screen.findByText("当前：未启用，每 60 秒探测，统计最近 7 天。"),
    ).toBeInTheDocument();
    const saveButton = screen.getByRole("button", { name: "保存监控设置" });
    expect(saveButton).toBeDisabled();
    fireEvent.click(screen.getByRole("checkbox"));
    await waitFor(() => expect(saveButton).toBeEnabled());
    fireEvent.click(saveButton);
    await waitFor(() => expect(mocks.saveEndpointMonitor).toHaveBeenCalledWith(true, 60, 7));
    // 保存成功后弹窗自动关闭。
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  });

  it("discards monitor setting edits when the modal is closed without saving", async () => {
    setup();
    await screen.findByText("可用性监控未启用，开启后这里将显示可用性百分比与探测记录。");
    fireEvent.click(screen.getByRole("button", { name: "监控设置" }));
    fireEvent.click(screen.getByRole("checkbox"));
    await waitFor(() => expect(screen.getByRole("button", { name: "保存监控设置" })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: "关闭" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    // 重新打开应回到已保存的设置：开关未勾选、保存按钮禁用。
    fireEvent.click(screen.getByRole("button", { name: "监控设置" }));
    expect(screen.getByRole("checkbox")).not.toBeChecked();
    expect(screen.getByRole("button", { name: "保存监控设置" })).toBeDisabled();
  });

  it("auto-refreshes monitor state every 30 seconds while the page is visible", async () => {
    vi.useFakeTimers();
    try {
      setup();
      // 挂载 effect 同步发起首次读取。
      expect(mocks.getEndpointMonitor).toHaveBeenCalledTimes(1);
      await act(async () => {
        await vi.advanceTimersByTimeAsync(30_000);
      });
      expect(mocks.getEndpointMonitor).toHaveBeenCalledTimes(2);
    } finally {
      vi.useRealTimers();
    }
  });

  it("renders strip bars by health: fast ok green, slow amber, fail red", async () => {
    const view = setup({
      monitor: {
        settings: { enabled: true, interval_seconds: 60, window_days: 7 },
        stats: {
          total_checks: 3,
          ok_checks: 2,
          availability_percent: 66.67,
          last_check: { checked_at: "2026-12-26T15:02:00Z", ok: true, latency_ms: 10 },
          // 接口返回新→旧；记录条翻转为 PAST→NOW（左旧右新）。
          recent: [
            { checked_at: "2026-12-26T15:02:00Z", ok: true, latency_ms: 10 },
            { checked_at: "2026-12-26T15:01:00Z", ok: true, latency_ms: 1500 },
            { checked_at: "2026-12-26T15:00:00Z", ok: false, latency_ms: null, error: "探测失败" },
          ],
        },
      },
    });
    const strip = await screen.findByRole("img", { name: "最近探测记录条" });
    const bars = strip.querySelectorAll("span");
    // 固定铺满 60 槽位：3 条记录 + PAST 端 57 个无记录红色矮条。
    expect(bars).toHaveLength(60);
    const placeholders = strip.querySelectorAll("span[data-placeholder]");
    expect(placeholders).toHaveLength(57);
    expect((placeholders[0] as HTMLElement).className).toContain("bg-bad/50");
    const realBars = [...bars].filter((b) => !b.hasAttribute("data-placeholder"));
    expect(realBars).toHaveLength(3);
    // 左（PAST）为最旧记录：失败红、延迟偏高黄、正常绿。
    expect((realBars[0] as HTMLElement).className).toContain("bg-bad");
    expect((realBars[1] as HTMLElement).className).toContain("bg-warn");
    expect((realBars[2] as HTMLElement).className).toContain("bg-ok");
    expect(screen.getByText("PAST")).toBeInTheDocument();
    expect(screen.getByText("NOW")).toBeInTheDocument();
  });
});
