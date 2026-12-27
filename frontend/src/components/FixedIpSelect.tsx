import { useCallback, useEffect, useState } from "react";
import { Button, Select } from "../ds/primitives";
import type { ApiPoolAvailable } from "../api/types";

/**
 * 固定 IP 选择器：选项来自后端实时计算的「当前可分配地址」列表
 * （已排除服务器地址、网络/广播地址、已分配与在线占用），用户只能
 * 选择合法值，不能自由输入。currentIp（证书当前分配或申请值）不在
 * 可选列表时仍保留为可选项，避免重签/审批场景丢失原值。
 */
export default function FixedIpSelect({
  value,
  onChange,
  loadAvailable,
  currentIp = "",
  currentIpLabel = "当前使用",
}: {
  value: string;
  onChange: (next: string) => void;
  loadAvailable: () => Promise<ApiPoolAvailable>;
  currentIp?: string;
  currentIpLabel?: string;
}) {
  const [data, setData] = useState<ApiPoolAvailable | null>(null);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);

  const load = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      setData(await loadAvailable());
    } catch {
      setData(null);
      setError("地址池可选 IP 读取失败");
    } finally {
      setLoading(false);
    }
  }, [loadAvailable]);

  useEffect(() => {
    void load();
  }, [load]);

  if (loading) {
    return (
      <Select value="" onChange={() => undefined} disabled>
        <option value="">正在读取可选 IP…</option>
      </Select>
    );
  }
  if (error || !data) {
    return (
      <div className="flex items-center gap-2">
        <span className="text-sm text-bad">{error || "地址池信息不可用"}</span>
        <Button variant="secondary" onClick={() => void load()}>
          重试
        </Button>
      </div>
    );
  }
  const options = data.available ?? [];
  const extras: { ip: string; label: string }[] = [];
  if (currentIp && !options.includes(currentIp)) {
    extras.push({ ip: currentIp, label: currentIpLabel });
  }
  if (value && !options.includes(value) && !extras.some((extra) => extra.ip === value)) {
    extras.push({ ip: value, label: "当前选择" });
  }
  return (
    <Select value={value} onChange={(e) => onChange(e.target.value)}>
      <option value="">动态分配（自动分配可用 IP）</option>
      {options.map((ip) => (
        <option key={ip} value={ip}>
          {ip}
        </option>
      ))}
      {extras.map((extra) => (
        <option key={extra.ip} value={extra.ip}>
          {extra.ip}（{extra.label}）
        </option>
      ))}
    </Select>
  );
}
