import { useCallback, useEffect, useState } from "react";
import { Card } from "../ds/primitives";
import { EndpointMonitorPanel } from "../components/EndpointMonitorPanel";
import { useMonitorRefreshIn } from "../lib/useMonitorRefreshIn";
import { myEndpointMonitor, type ApiMyEndpointMonitor } from "../api/portal";

/**
 * 门户首页可用性卡片：仅当管理端开启可用性监控时显示，否则整体不渲染。
 * 数据来自只读的 /me/endpoint-monitor，刷新行为（30s 倒计时、页面隐藏
 * 暂停、回前台立即刷新）与管理端「客户端接入」页完全一致。拉取失败时
 * 静默隐藏，避免监控卡片本身的问题打扰首页（错误在管理端可见）。
 */
export default function AvailabilityCard() {
  const [data, setData] = useState<ApiMyEndpointMonitor | null>(null);

  const load = useCallback(async () => {
    try {
      setData(await myEndpointMonitor());
    } catch {
      setData(null);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const refreshIn = useMonitorRefreshIn(load);

  if (!data?.enabled) return null;
  return (
    <Card className="mb-4">
      <EndpointMonitorPanel
        stats={data.stats}
        windowDays={data.window_days}
        refreshIn={refreshIn}
      />
    </Card>
  );
}
