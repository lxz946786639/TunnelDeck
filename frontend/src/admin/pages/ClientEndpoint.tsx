import { useEffect, useState } from "react";
import { Save, Server } from "lucide-react";
import { Banner } from "../../ds/feedback";
import { useToast } from "../../ds/overlay";
import { Button, Card, CardHeader, Field, FormActionBar, Input, PageHeader } from "../../ds/primitives";
import { fmtDateTime, requestFailureMessage } from "../../lib/format";
import { getClientEndpoint, saveClientEndpoint, type ApiClientEndpoint } from "../../api/admin";

/**
 * 客户端接入：维护 .ovpn 中 remote 行的服务器地址与端口。
 *
 * 值存于数据库单例行，保存后立即生效——之后每次下载的配置都会使用新值；
 * 已下载到本地的 .ovpn 文件保持不变。
 */
export default function ClientEndpointPage() {
  const toast = useToast();
  const [endpoint, setEndpoint] = useState<ApiClientEndpoint | null>(null);
  const [host, setHost] = useState("");
  const [port, setPort] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [configured, setConfigured] = useState(false);

  const load = async () => {
    setLoading(true);
    setError("");
    try {
      const result = await getClientEndpoint();
      setConfigured(result.configured && result.endpoint !== null);
      setEndpoint(result.endpoint);
      if (result.endpoint) {
        setHost(result.endpoint.remote_host);
        setPort(String(result.endpoint.remote_port));
      }
    } catch (cause) {
      setError(requestFailureMessage(cause, "客户端接入地址读取失败"));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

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
      await load();
    } catch (cause) {
      setError(requestFailureMessage(cause, "客户端接入地址保存失败"));
    } finally {
      setSaving(false);
    }
  };

  const changed =
    host.trim().length > 0 &&
    port.trim().length > 0 &&
    (endpoint === null ||
      host.trim() !== endpoint.remote_host ||
      Number(port) !== endpoint.remote_port);

  const reset = () => {
    if (endpoint) {
      setHost(endpoint.remote_host);
      setPort(String(endpoint.remote_port));
    }
    setError("");
  };

  return (
    <div className="space-y-4">
      <PageHeader title="客户端接入" desc="下载配置（.ovpn）中 remote 行的服务器地址与端口" />
      {error && <Banner tone="bad">{error}</Banner>}
      {!loading && !configured && !error && (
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
              placeholder="1194"
            />
          </Field>
        </div>
        {loading ? (
          <div className="border-t border-line px-4 py-3 text-sm text-ink-3">正在读取当前配置…</div>
        ) : endpoint ? (
          <div className="border-t border-line px-4 py-3 text-sm text-ink-2">
            当前生效：
            {endpoint.remote_host.includes(":")
              ? `[${endpoint.remote_host}]`
              : endpoint.remote_host}
            :{endpoint.remote_port}
            {endpoint.updated_at ? `（更新于 ${fmtDateTime(endpoint.updated_at)}）` : ""}
          </div>
        ) : null}
      </Card>
      {!loading && (
        <FormActionBar
          changed={changed}
          saving={saving}
          saveIcon={<Save size={14} />}
          onSave={() => void save()}
          onReset={reset}
          savedHint="当前为已保存的接入地址。"
          dirtyHint="有未保存的更改，保存后新的 .ovpn 配置将使用新地址。"
        />
      )}
      <Banner tone="neutral">
        该地址仅影响新生成的 .ovpn 配置内容；证书、路由策略与已签发设备不受影响。已下载到本地的
        .ovpn 文件仍保留下载时的地址，如需更新请重新下载。
      </Banner>
    </div>
  );
}
