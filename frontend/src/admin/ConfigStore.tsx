import { createContext, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import {
  listAlerts,
  ackAlert,
  resolveAlert,
  getNetworkDefaults,
  listServerRoutes,
} from "../api/admin";
import { useRefreshOnOpsComplete } from "../state/ops";
import type { ApiAlert, ApiNetworkDefaults, ApiServerRoute } from "../api/types";
import { isAbortError, LatestRequest, startVisiblePolling } from "../lib/requests";

import { requestFailureMessage } from "../lib/format";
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
  defaultsError: string;
  refreshDefaults: () => Promise<void>;
  serverRoutes: ApiServerRoute[];
  serverRoutesLoading: boolean;
  serverRoutesError: string;
  refreshServerRoutes: () => Promise<void>;
};

function useStore(): StoreValue {
  const [alerts, setAlerts] = useState<ApiAlert[]>([]);
  const [alertsLoading, setAlertsLoading] = useState(true);
  const [alertsError, setAlertsError] = useState("");
  const [defaults, setDefaults] = useState<ApiNetworkDefaults | null>(null);
  const [defaultsLoading, setDefaultsLoading] = useState(true);
  const [defaultsError, setDefaultsError] = useState("");
  const [serverRoutes, setServerRoutes] = useState<ApiServerRoute[]>([]);
  const [serverRoutesLoading, setServerRoutesLoading] = useState(true);
  const [serverRoutesError, setServerRoutesError] = useState("");

  const alertRequest = useRef(new LatestRequest());
  const defaultsRequest = useRef(new LatestRequest());
  const serverRoutesRequest = useRef(new LatestRequest());
  const alertsLoaded = useRef(false);
  const defaultsLoaded = useRef(false);
  const serverRoutesLoaded = useRef(false);

  const refreshAlerts = async () => {
    const request = alertRequest.current.start();
    if (!alertsLoaded.current) setAlertsLoading(true);
    try {
      const result = await listAlerts("", request.signal);
      if (!request.isLatest()) return;
      setAlerts(result.items);
      setAlertsError("");
      alertsLoaded.current = true;
    } catch (cause) {
      if (!request.isLatest() || isAbortError(cause)) return;
      setAlertsError(requestFailureMessage(cause, "告警读取失败"));
    } finally {
      if (request.isLatest()) setAlertsLoading(false);
    }
  };

  const refreshDefaults = async () => {
    const request = defaultsRequest.current.start();
    if (!defaultsLoaded.current) setDefaultsLoading(true);
    try {
      const result = await getNetworkDefaults(request.signal);
      if (!request.isLatest()) return;
      setDefaults(result.defaults);
      setDefaultsError("");
      defaultsLoaded.current = true;
    } catch (cause) {
      if (!request.isLatest() || isAbortError(cause)) return;
      setDefaults(null);
      setDefaultsError(requestFailureMessage(cause, "网络默认值读取失败"));
    } finally {
      if (request.isLatest()) setDefaultsLoading(false);
    }
  };

  const refreshServerRoutes = async () => {
    const request = serverRoutesRequest.current.start();
    if (!serverRoutesLoaded.current) setServerRoutesLoading(true);
    try {
      const result = await listServerRoutes(request.signal);
      if (!request.isLatest()) return;
      setServerRoutes(result.routes ?? []);
      setServerRoutesError("");
      serverRoutesLoaded.current = true;
    } catch (cause) {
      if (!request.isLatest() || isAbortError(cause)) return;
      setServerRoutes([]);
      setServerRoutesError(requestFailureMessage(cause, "路由表读取失败"));
    } finally {
      if (request.isLatest()) setServerRoutesLoading(false);
    }
  };

  useRefreshOnOpsComplete(() => {
    void refreshAlerts();
    void refreshDefaults();
    void refreshServerRoutes();
  });

  useEffect(() => {
    void refreshAlerts();
    void refreshDefaults();
    void refreshServerRoutes();
    const stopPolling = startVisiblePolling(refreshAlerts, 60000);
    return () => {
      alertRequest.current.cancel();
      defaultsRequest.current.cancel();
      serverRoutesRequest.current.cancel();
      stopPolling();
    };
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
    defaultsError,
    refreshDefaults,
    serverRoutes,
    serverRoutesLoading,
    serverRoutesError,
    refreshServerRoutes,
  };
}

const Ctx = createContext<StoreValue | null>(null);
export default function ConfigStore({ children }: { children: ReactNode }) {
  return <Ctx.Provider value={useStore()}>{children}</Ctx.Provider>;
}
export const useConfig = () => useContext(Ctx)!;
