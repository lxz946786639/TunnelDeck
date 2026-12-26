import { useCallback, useEffect, useState } from "react";
import { Activity, Save, Server, Settings2 } from "lucide-react";
import { Banner } from "../../ds/feedback";
import { Modal, useToast } from "../../ds/overlay";
import {
  Button,
  Card,
  CardHeader,
  Checkbox,
  Field,
  FormActionBar,
  Input,
  PageHeader,
  Select,
} from "../../ds/primitives";
import { Tag } from "../../ds/status";
import { EndpointMonitorPanel } from "../../components/EndpointMonitorPanel";
import { fmtDateTime, requestFailureMessage } from "../../lib/format";
import { useMonitorRefreshIn } from "../../lib/useMonitorRefreshIn";
import {
  getClientEndpoint,
  getEndpointMonitor,
  saveClientEndpoint,
  saveEndpointMonitor,
  testClientEndpoint,
  type ApiClientEndpoint,
  type ApiClientEndpointEffective,
  type ApiEndpointMonitorSettings,
  type ApiEndpointMonitorStats,
} from "../../api/admin";

const INTERVAL_OPTIONS: { value: number; label: string }[] = [
  { value: 30, label: "30 秒" },
  { value: 60, label: "1 分钟" },
  { value: 300, label: "5 分钟" },
  { value: 600, label: "10 分钟" },
  { value: 1800, label: "30 分钟" },
  { value: 3600, label: "1 小时" },
];

const WINDOW_OPTIONS: { value: number; label: string }[] = [
  { value: 1, label: "1 天" },
  { value: 7, label: "7 天" },
  { value: 30, label: "30 天" },
];

type TestResult = { ok: boolean; latency_ms: number; error: string };

/** 展示用地址加括号包裹 IPv6，避免与端口冒号混淆。 */
function displayHost(host: string): string {
  return host.includes(":") ? `[${host}]` : host;
}

/**
 * 客户端接入：维护 .ovpn 中 remote 行的服务器地址与端口。
 *
 * 已保存地址优先；全新部署未保存时，自动使用运行时探测到的宿主机主 IP
 * 与默认端口（1195）作为生效地址，下载无需先保存。另提供管理员手动
 * 连通性测试（即时结果、不落库）与后台可用性监控（展示用，不告警）。
 */
export default function ClientEndpointPage() {
  const toast = useToast();
  const [endpoint, setEndpoint] = useState<ApiClientEndpoint | null>(null);
  const [effective, setEffective] = useState<ApiClientEndpointEffective | null>(null);
  const [configured, setConfigured] = useState(false);
  const [host, setHost] = useState("");
  const [port, setPort] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");

  const [testing, setTesting] = useState(false);
  const [testResult, setTestResult] = useState<TestResult | null>(null);

  const [monitorSettings, setMonitorSettings] = useState<ApiEndpointMonitorSettings | null>(null);
  const [monitorStats, setMonitorStats] = useState<ApiEndpointMonitorStats | null>(null);
  const [monitorEnabled, setMonitorEnabled] = useState(false);
  const [monitorInterval, setMonitorInterval] = useState(60);
  const [monitorWindow, setMonitorWindow] = useState(7);
  const [monitorSaving, setMonitorSaving] = useState(false);
  const [monitorError, setMonitorError] = useState("");
  const [monitorModalOpen, setMonitorModalOpen] = useState(false);

  const load = async () => {
    setLoading(true);
    setError("");
    try {
      const result = await getClientEndpoint();
      const isConfigured = result.configured && result.endpoint !== null;
      setConfigured(isConfigured);
      setEndpoint(result.endpoint);
      setEffective(result.effective ?? null);
      if (result.endpoint) {
        setHost(result.endpoint.remote_host);
        setPort(String(result.endpoint.remote_port));
      } else if (result.effective) {
        // 未保存但存在自动探测的默认地址：预填表单，下载已可直接使用。
        setHost(result.effective.remote_host);
        setPort(String(result.effective.remote_port));
      }
    } catch (cause) {
      setError(requestFailureMessage(cause, "客户端接入地址读取失败"));
    } finally {
      setLoading(false);
    }
  };

  const loadMonitor = useCallback(async (silent = false) => {
    if (!silent) setMonitorError("");
    try {
      const result = await getEndpointMonitor();
      setMonitorSettings(result.settings);
      setMonitorStats(result.stats);
      setMonitorEnabled(result.settings.enabled);
      setMonitorInterval(result.settings.interval_seconds);
      setMonitorWindow(result.settings.window_days);
      setMonitorError("");
    } catch (cause) {
      if (!silent) {
        setMonitorError(requestFailureMessage(cause, "可用性监控数据读取失败"));
      }
    }
  }, []);

  useEffect(() => {
    void load();
    void loadMonitor();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // 倒计时与自动刷新：每秒递减、归零且页面可见时重置并刷新、隐藏暂停、
  // 回前台立即刷新。与门户可用性卡片共用同一实现。
  const refreshIn = useMonitorRefreshIn(() => {
    void loadMonitor(true);
  });

  const save = async () => {
    setSaving(true);
    setError("");
    try {
      const portNumber = Number(port);
      if (!host.trim()) throw new Error("请填写服务器地址");
      if (!Number.isInteger(portNumber) || portNumber < 1 || portNumber > 65535) {
        throw new Error("连接端口必须是 1-65535 之间的整数");
      }
      await saveClientEndpoint(host.trim(), portNumber);
      toast({
        tone: "ok",
        title: "客户端接入地址已保存",
        desc: "之后下载的 .ovpn 配置将使用新地址；已下载的文件保持不变。",
      });
      setTestResult(null);
      await load();
    } catch (cause) {
      setError(requestFailureMessage(cause, "客户端接入地址保存失败"));
    } finally {
      setSaving(false);
    }
  };

  const runTest = async () => {
    setTesting(true);
    setTestResult(null);
    try {
      const result = await testClientEndpoint();
      setTestResult({ ok: result.ok, latency_ms: result.latency_ms, error: result.error });
    } catch (cause) {
      setTestResult({ ok: false, latency_ms: 0, error: requestFailureMessage(cause, "连通性测试失败") });
    } finally {
      setTesting(false);
    }
  };

  const saveMonitor = async () => {
    setMonitorSaving(true);
    setMonitorError("");
    try {
      await saveEndpointMonitor(monitorEnabled, monitorInterval, monitorWindow);
      toast({
        tone: "ok",
        title: "可用性监控设置已保存",
        desc: monitorEnabled ? "监控将在下一个探测周期开始记录。" : "监控已停止，历史记录保留在统计窗口内。",
      });
      await loadMonitor();
      setMonitorModalOpen(false);
    } catch (cause) {
      setMonitorError(requestFailureMessage(cause, "可用性监控设置保存失败"));
    } finally {
      setMonitorSaving(false);
    }
  };

  const autoDefault = !configured && effective?.source === "auto" ? effective : null;
  const hasEffective = configured || effective !== null;
  const monitorChanged =
    monitorSettings !== null &&
    (monitorEnabled !== monitorSettings.enabled ||
      monitorInterval !== monitorSettings.interval_seconds ||
      monitorWindow !== monitorSettings.window_days);

  const monitorSavedHint = monitorSettings
    ? `当前：${monitorSettings.enabled ? "已启用" : "未启用"}，每 ${monitorSettings.interval_seconds} 秒探测，统计最近 ${monitorSettings.window_days} 天。`
    : "监控设置读取中…";

  // 重置为已保存的监控设置（弹窗内「重置」与关闭弹窗共用）。
  const resetMonitorDraft = () => {
    if (monitorSettings) {
      setMonitorEnabled(monitorSettings.enabled);
      setMonitorInterval(monitorSettings.interval_seconds);
      setMonitorWindow(monitorSettings.window_days);
    }
    setMonitorError("");
  };

  // 关闭弹窗即放弃未保存的修改。
  const closeMonitorModal = () => {
    setMonitorModalOpen(false);
    resetMonitorDraft();
  };

  const changed =
    host.trim().length > 0 &&
    port.trim().length > 0 &&
    (endpoint
      ? host.trim() !== endpoint.remote_host || Number(port) !== endpoint.remote_port
      : autoDefault !== null
        ? host.trim() !== autoDefault.remote_host || Number(port) !== autoDefault.remote_port
        : true);

  const reset = () => {
    if (endpoint) {
      setHost(endpoint.remote_host);
      setPort(String(endpoint.remote_port));
    } else if (autoDefault) {
      setHost(autoDefault.remote_host);
      setPort(String(autoDefault.remote_port));
    }
    setTestResult(null);
    setError("");
  };

  return (
    <div className="space-y-4">
      <PageHeader title="客户端接入" desc="下载配置（.ovpn）中 remote 行的服务器地址与端口" />
      {error && <Banner tone="bad">{error}</Banner>}
      {!loading && !configured && autoDefault && !error && (
        <Banner tone="info" title="正在使用默认接入地址">
          已探测到宿主机主 IP {autoDefault.remote_host}，端口 {autoDefault.remote_port}
          。下载 .ovpn 配置将直接使用该默认地址；保存后写入数据库并优先生效。
        </Banner>
      )}
      {!loading && !configured && !autoDefault && !error && (
        <Banner tone="warn" title="尚未配置客户端接入地址">
          新环境不会自动写入任何测试地址。请填写客户端实际可访问的 IPv4、IPv6
          或域名并保存，之后才能下载 .ovpn 配置。
        </Banner>
      )}
      <Card>
        <CardHeader
          title={
            <span className="flex items-center gap-2">
              <Server size={18} className="text-brand" />
              连接地址
            </span>
          }
          desc="修改后立即生效：之后下载的配置使用新值，已下载文件不受影响"
          extra={
            <Button
              size="sm"
              variant="secondary"
              icon={<Activity size={14} />}
              loading={testing}
              disabled={!hasEffective || loading}
              onClick={() => void runTest()}
            >
              测试连通性
            </Button>
          }
        />
        <div className="grid gap-4 px-4 py-4 sm:grid-cols-2">
          <Field label="服务器地址" hint="IP 或域名，写入 .ovpn 的 remote 行">
            <Input
              value={host}
              onChange={(e) => setHost(e.target.value)}
              placeholder="vpn.example.com 或 203.0.113.10"
            />
          </Field>
          <Field label="端口" hint="OpenVPN 对外监听端口">
            <Input
              value={port}
              onChange={(e) => setPort(e.target.value)}
              inputMode="numeric"
              placeholder="1195"
            />
          </Field>
        </div>
        {loading ? (
          <div className="border-t border-line px-4 py-3 text-sm text-ink-3">正在读取当前配置…</div>
        ) : endpoint ? (
          <div className="border-t border-line px-4 py-3 text-sm text-ink-2">
            当前生效：
            {displayHost(endpoint.remote_host)}
            :{endpoint.remote_port}
            {endpoint.updated_at ? `（更新于 ${fmtDateTime(endpoint.updated_at)}）` : ""}
          </div>
        ) : autoDefault ? (
          <div className="flex flex-wrap items-center gap-2 border-t border-line px-4 py-3 text-sm text-ink-2">
            当前生效：
            {displayHost(autoDefault.remote_host)}
            :{autoDefault.remote_port}
            <Tag tone="warn" noIcon>
              默认值，未保存
            </Tag>
          </div>
        ) : null}
        {testResult && (
          <div className="border-t border-line px-4 py-3 text-sm">
            {testResult.ok ? (
              <span className="font-medium text-ok">连接正常 · 延迟 {testResult.latency_ms}ms</span>
            ) : (
              <span className="font-medium text-bad">{testResult.error || "连接失败"}</span>
            )}
          </div>
        )}
        <div className="border-t border-line px-4 py-2.5 text-xs text-ink-3">
          测试从服务器侧（API 容器）发起，经公网 NAT/端口映射的可达性可能与客户端实际路径不同。
        </div>
      </Card>
      {!loading && (
        <FormActionBar
          changed={changed}
          saving={saving}
          saveIcon={<Save size={14} />}
          onSave={() => void save()}
          onReset={reset}
          savedHint={
            autoDefault
              ? "当前为默认接入地址（自动探测，未保存）；保存后写入数据库。"
              : "当前为已保存的接入地址。"
          }
          dirtyHint="有未保存的更改，保存后新的 .ovpn 配置将使用新地址。"
        />
      )}
      <Card>
        <CardHeader
          title="可用性监控"
          desc="定期从服务器侧探测接入地址，统计可用性；仅展示，不发送告警"
          extra={
            <Button
              size="sm"
              variant="secondary"
              icon={<Settings2 size={14} />}
              onClick={() => setMonitorModalOpen(true)}
            >
              监控设置
            </Button>
          }
        />
        {monitorError && !monitorModalOpen && (
          <div className="border-b border-line px-4 py-3 text-sm text-bad">{monitorError}</div>
        )}
        {!monitorSettings?.enabled ? (
          <div className="border-t border-line px-4 py-4 text-sm text-ink-3">
            可用性监控未启用，开启后这里将显示可用性百分比与探测记录。
          </div>
        ) : (
          <EndpointMonitorPanel
            stats={monitorStats}
            windowDays={monitorSettings?.window_days ?? 7}
            refreshIn={refreshIn}
          />
        )}
      </Card>
      <Modal
        open={monitorModalOpen}
        onClose={closeMonitorModal}
        title="可用性监控设置"
        desc="定期从服务器侧探测接入地址，统计可用性；仅展示，不发送告警"
        footer={
          <>
            <span className="mr-auto self-center text-xs text-ink-2">
              {monitorChanged
                ? "有未保存的更改，保存后在下一个探测周期生效。"
                : monitorSavedHint}
            </span>
            <Button disabled={!monitorChanged || monitorSaving} onClick={resetMonitorDraft}>
              重置
            </Button>
            <Button
              variant="primary"
              icon={<Save size={14} />}
              loading={monitorSaving}
              disabled={!monitorChanged}
              onClick={() => void saveMonitor()}
            >
              保存监控设置
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          {monitorError && <Banner tone="bad">{monitorError}</Banner>}
          <Field label="监控开关" hint="开启后按下方间隔持续探测">
            <Checkbox
              checked={monitorEnabled}
              onChange={(v) => setMonitorEnabled(v)}
              label={monitorEnabled ? "已启用" : "未启用"}
            />
          </Field>
          <Field label="探测间隔" hint="可选 30 秒至 1 小时">
            <Select
              value={String(monitorInterval)}
              onChange={(e) => setMonitorInterval(Number(e.target.value))}
            >
              {INTERVAL_OPTIONS.map((option) => (
                <option key={option.value} value={option.value}>
                  {option.label}
                </option>
              ))}
            </Select>
          </Field>
          <Field label="统计窗口" hint="可用性百分比与记录条的统计范围">
            <Select
              value={String(monitorWindow)}
              onChange={(e) => setMonitorWindow(Number(e.target.value))}
            >
              {WINDOW_OPTIONS.map((option) => (
                <option key={option.value} value={option.value}>
                  {option.label}
                </option>
              ))}
            </Select>
          </Field>
        </div>
      </Modal>
      <Banner tone="neutral">
        该地址仅影响新生成的 .ovpn 配置内容；证书、路由策略与已签发证书不受影响。已下载到本地的
        .ovpn 文件仍保留下载时的地址，如需更新请重新下载。
      </Banner>
    </div>
  );
}
