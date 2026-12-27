import { useEffect, useRef, useState } from "react";
import type { ApiEndpointCheck, ApiEndpointMonitorStats } from "../api/types";
import { fmtDateTime } from "../lib/format";

/** 成功探测的延迟达到该毫秒值即视为「延迟偏高」：记录条显示为琥珀色短条。 */
const DEGRADED_LATENCY_MS = 1000;

// 记录条固定节距：条宽与间距为固定像素值，管理端与门户两端物理尺寸完全一致，
// 不随容器宽度伸缩（避免窄容器条细、宽容器条粗的差异）；条数由容器宽度决定。
const STRIP_BAR_WIDTH_PX = 6;
const STRIP_GAP_PX = 6;

/** 容器宽度不可测量时（未布局/测试环境）的回退槽位数。 */
const STRIP_SLOTS_FALLBACK = 60;

/** 槽位数上限：防止极端超宽容器渲染过多条形。 */
const STRIP_SLOTS_MAX = 240;

/** 无记录槽位：红色矮短条（半透明红，区别于真实失败的实心红）。 */
const PLACEHOLDER_BAR_HEIGHT = "24%";

type CheckBarState = "ok" | "slow" | "fail";

function checkBarState(check: ApiEndpointCheck): CheckBarState {
  if (!check.ok) return "fail";
  if (check.latency_ms !== null && check.latency_ms >= DEGRADED_LATENCY_MS) return "slow";
  return "ok";
}

const checkBarClass: Record<CheckBarState, string> = {
  ok: "bg-ok",
  slow: "bg-warn",
  fail: "bg-bad",
};

// 条高=健康度（参考图样式）：正常条按延迟在 55%–100% 间线性映射（越快越高），
// 延迟偏高固定 42%，失败为 16% 小方块；全部底部对齐，形成基线之上的轮廓。
function checkBarHeight(check: ApiEndpointCheck, state: CheckBarState): string {
  if (state === "fail") return "16%";
  if (state === "slow") return "42%";
  const latency = check.latency_ms ?? 0;
  return `${Math.round(Math.min(100, Math.max(55, 100 - latency / 20)))}%`;
}

function percentTone(percent: number): "text-ok" | "text-warn" | "text-bad" {
  if (percent >= 99) return "text-ok";
  if (percent >= 90) return "text-warn";
  return "text-bad";
}

/**
 * 近 N 次探测记录条：条形为固定节距（条宽与间距不随容器变化），槽位数按容器
 * 实际宽度自适应增减——容器越宽可容纳的条形越多，越窄越少；记录不足槽位数时
 * 在 PAST 端以红色矮条补齐，记录多于槽位数时仅显示最近的若干条。
 * checks 为旧→新顺序。
 */
function EndpointCheckStrip({
  checks,
  refreshIn,
}: {
  checks: ApiEndpointCheck[];
  refreshIn: number;
}) {
  const barsRef = useRef<HTMLDivElement>(null);
  const [slots, setSlots] = useState(STRIP_SLOTS_FALLBACK);

  useEffect(() => {
    const el = barsRef.current;
    if (!el) return;
    const update = () => {
      const width = el.clientWidth;
      // 宽度不可用（未布局/测试环境）时保持回退槽位数。
      if (width <= 0) return;
      const pitch = STRIP_BAR_WIDTH_PX + STRIP_GAP_PX;
      const fit = Math.floor((width + STRIP_GAP_PX) / pitch);
      setSlots(Math.min(STRIP_SLOTS_MAX, Math.max(1, fit)));
    };
    update();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(update);
    observer.observe(el);
    return () => observer.disconnect();
  }, []);

  const visible = checks.length > slots ? checks.slice(-slots) : checks;
  const placeholderCount = Math.max(0, slots - visible.length);

  return (
    <div className="w-full">
      <div className="mb-2 flex items-center justify-between text-[11px] text-ink-3">
        <span>近 {visible.length} 次记录</span>
        <span className="tabular-nums">{refreshIn} 秒后刷新</span>
      </div>
      <div
        ref={barsRef}
        className="flex h-10 items-end overflow-hidden border-b border-line"
        style={{ gap: STRIP_GAP_PX }}
        role="img"
        aria-label="最近探测记录条"
      >
        {Array.from({ length: placeholderCount }, (_, i) => (
          <span
            key={`empty-${i}`}
            data-placeholder="true"
            className="shrink-0 rounded-t-sm bg-bad/50"
            style={{ width: STRIP_BAR_WIDTH_PX, height: PLACEHOLDER_BAR_HEIGHT }}
            title="暂无探测记录"
          />
        ))}
        {visible.map((check, index) => {
          const state = checkBarState(check);
          return (
            <span
              key={`${check.checked_at}-${index}`}
              className={`shrink-0 rounded-t-sm ${checkBarClass[state]}`}
              style={{ width: STRIP_BAR_WIDTH_PX, height: checkBarHeight(check, state) }}
              title={`${fmtDateTime(check.checked_at, true)} · ${
                state === "fail"
                  ? check.error || "失败"
                  : state === "slow"
                    ? `成功（延迟偏高）· 延迟 ${check.latency_ms}ms`
                    : check.latency_ms !== null
                      ? `成功 · 延迟 ${check.latency_ms}ms`
                      : "成功"
              }`}
            />
          );
        })}
      </div>
      <div className="mt-1 flex items-center justify-between text-[11px] text-ink-3">
        <span>PAST</span>
        <span>NOW</span>
      </div>
    </div>
  );
}

/**
 * 可用性监控统计面板：可用性百分比、探测计数、最近探测与探测记录条。
 * 管理端「客户端接入」页与门户首页可用性卡片共用；不带卡片边框与内边距以外的
 * 容器装饰（调用方自行包裹 Card）。stats 为空或无记录时显示等待文案。
 */
export function EndpointMonitorPanel({
  stats,
  windowDays,
  refreshIn,
}: {
  stats: ApiEndpointMonitorStats | null;
  windowDays: number;
  refreshIn: number;
}) {
  if (!stats || stats.total_checks === 0) {
    return <div className="px-4 py-4 text-sm text-ink-3">监控已启用，等待首次探测结果…</div>;
  }

  // 接口返回新→旧；展示需要旧→左、新→右。
  const stripChecks = [...stats.recent].reverse();

  return (
    <div className="space-y-4 px-4 py-4">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <div className="text-xs text-ink-3">可用性 · 近 {windowDays} 天</div>
          <div
            className={`text-3xl font-semibold leading-tight ${
              stats.availability_percent !== null
                ? percentTone(stats.availability_percent)
                : "text-ink-2"
            }`}
          >
            {stats.availability_percent !== null
              ? `${stats.availability_percent.toFixed(2)}%`
              : "—"}
          </div>
          <div className="text-xs text-ink-3">
            共 {stats.total_checks} 次探测，成功 {stats.ok_checks} 次
          </div>
        </div>
        <div className="text-right text-xs text-ink-3">
          {stats.last_check ? (
            <>
              <div>
                最近探测：
                {stats.last_check.ok
                  ? `成功${stats.last_check.latency_ms !== null ? ` · 延迟 ${stats.last_check.latency_ms}ms` : ""}`
                  : "失败"}
              </div>
              <div>{fmtDateTime(stats.last_check.checked_at, true)}</div>
            </>
          ) : (
            <div>暂无探测记录</div>
          )}
        </div>
      </div>
      {stripChecks.length > 0 && <EndpointCheckStrip checks={stripChecks} refreshIn={refreshIn} />}
    </div>
  );
}
