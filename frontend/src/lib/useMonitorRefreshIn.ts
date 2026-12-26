import { useEffect, useRef, useState } from "react";

/** 监控数据自动刷新周期（秒）；页面隐藏时倒计时暂停，回到前台立即刷新。 */
export const MONITOR_REFRESH_SECONDS = 30;

/**
 * 监控自动刷新倒计时：每秒递减，归零且页面可见时重置并调用 onRefresh；
 * 页面隐藏时倒计时停在 0，回到前台立即刷新一次。onRefresh 存入 ref，
 * 调用方可以内联传函数而不会触发 effect 重建。返回当前倒计时秒数（展示用）。
 *
 * 管理端「客户端接入」页与门户可用性卡片共用，保证两端刷新行为一致。
 */
export function useMonitorRefreshIn(
  onRefresh: () => void,
  seconds: number = MONITOR_REFRESH_SECONDS,
): number {
  const [refreshIn, setRefreshIn] = useState(seconds);
  const refreshInRef = useRef(seconds);
  const onRefreshRef = useRef(onRefresh);
  useEffect(() => {
    onRefreshRef.current = onRefresh;
  });

  // 倒计时每秒递减。
  useEffect(() => {
    const timer = window.setInterval(() => {
      setRefreshIn((prev) => {
        const next = Math.max(0, prev - 1);
        refreshInRef.current = next;
        return next;
      });
    }, 1000);
    return () => window.clearInterval(timer);
  }, []);

  // 归零且页面可见：重置倒计时并刷新。
  useEffect(() => {
    if (refreshIn > 0) return;
    if (document.hidden) return;
    setRefreshIn(seconds);
    refreshInRef.current = seconds;
    onRefreshRef.current();
  }, [refreshIn, seconds]);

  // 回到前台时若倒计时已归零，立即刷新。
  useEffect(() => {
    const onVisibilityChange = () => {
      if (!document.hidden && refreshInRef.current <= 0) {
        setRefreshIn(seconds);
        refreshInRef.current = seconds;
        onRefreshRef.current();
      }
    };
    document.addEventListener("visibilitychange", onVisibilityChange);
    return () => document.removeEventListener("visibilitychange", onVisibilityChange);
  }, [seconds]);

  return refreshIn;
}
