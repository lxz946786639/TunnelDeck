import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import { listAlerts, ackAlert, resolveAlert, getNetworkDefaults } from "../api/admin";
import { useRefreshOnOpsComplete } from "../state/ops";
import type { ApiAlert, ApiNetworkDefaults } from "../api/types";

export type AlertState = "open" | "acknowledged" | "processing" | "resolved" | "reopened";

type StoreValue = {
  alerts: ApiAlert[];
  alertsLoading: boolean;
  alertsError: string;
  refreshAlerts: () => Promise<void>;
  acknowledgeAlert: (id: string) => Promise<void>;
  resolveAlert_: (id: string, note: string) => Promise<void>;
  defaults: ApiNetworkDefaults | null;
  defaultsLoading: boolean;
  refreshDefaults: () => Promise<void>;
};

function useStore(): StoreValue {
  const [alerts, setAlerts] = useState<ApiAlert[]>([]);
  const [alertsLoading, setAlertsLoading] = useState(true);
  const [alertsError, setAlertsError] = useState("");
  const [defaults, setDefaults] = useState<ApiNetworkDefaults | null>(null);
  const [defaultsLoading, setDefaultsLoading] = useState(true);

  const refreshAlerts = async () => {
    setAlertsLoading(true);
    try {
      const result = await listAlerts();
      setAlerts(result.items);
      setAlertsError("");
    } catch (cause) {
      setAlertsError(cause instanceof Error ? cause.message : "告警读取失败");
    } finally {
      setAlertsLoading(false);
    }
  };

  const refreshDefaults = async () => {
    setDefaultsLoading(true);
    try {
      const result = await getNetworkDefaults();
      setDefaults(result.defaults);
    } catch {
      setDefaults(null);
    } finally {
      setDefaultsLoading(false);
    }
  };

  useRefreshOnOpsComplete(() => { void refreshAlerts(); void refreshDefaults(); });

  useEffect(() => {
    void refreshAlerts();
    void refreshDefaults();
    const timer = window.setInterval(() => void refreshAlerts(), 60000);
    return () => window.clearInterval(timer);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const acknowledgeAlert = async (id: string) => {
    await ackAlert(id);
    await refreshAlerts();
  };

  const resolveAlert_ = async (id: string, note: string) => {
    await resolveAlert(id, note);
    await refreshAlerts();
  };

  return {
    alerts,
    alertsLoading,
    alertsError,
    refreshAlerts,
    acknowledgeAlert,
    resolveAlert_,
    defaults,
    defaultsLoading,
    refreshDefaults,
  };
}

const Ctx = createContext<StoreValue | null>(null);
export default function ConfigStore({ children }: { children: ReactNode }) {
  return <Ctx.Provider value={useStore()}>{children}</Ctx.Provider>;
}
export const useConfig = () => useContext(Ctx)!;
