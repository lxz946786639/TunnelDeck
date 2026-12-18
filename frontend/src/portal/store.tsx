import { createContext, useContext, useState, useEffect, type ReactNode } from "react";
import type { Session } from "../state/session";
import { useProtoState } from "../state/proto";
import { myDevices, myRequests, rename, submitRequest, lastSample, loadMyDevices, type Draft } from "./portalApi";
import type { ApiDevice } from "../api/types";
function usePersonalData(s: Session) {
  const [, refresh] = useState(0),
    { state } = useProtoState();
  const [remoteDevices, setRemoteDevices] = useState<ApiDevice[] | null>(null);
  const apiMode = import.meta.env.VITE_API_MODE === "true" && import.meta.env.VITE_DEMO_MODE !== "true";
  const update = () => refresh((n) => n + 1);
  useEffect(() => {
    const timer = setInterval(update, 30000);
    return () => clearInterval(timer);
  }, []);
  useEffect(() => {
    if (!apiMode) return;
    let alive = true;
    void loadMyDevices().then((items) => { if (alive) setRemoteDevices(items) }).catch(() => { if (alive) setRemoteDevices([]) });
    return () => { alive = false };
  }, [apiMode, s.userId]);
  const sample = lastSample();
  const devices = remoteDevices ? remoteDevices.map((d) => ({
    id: d.id,
    userId: d.user_id || s.userId,
    name: d.name,
    platform: d.platform as "Windows" | "macOS" | "Linux" | "iOS" | "Android",
    certCN: d.current_cn || "",
    certSerial: "",
    certStatus: (d.config_ready ? "valid" : "pending") as "valid" | "pending",
    notBefore: d.created_at,
    notAfter: "",
    fixedIp: null,
    configReady: d.config_ready,
    unissued: d.state === "pending",
    failed: d.state === "failed",
    lastSeenAt: d.last_seen_at,
  })) : myDevices(s);
  return {
    sample,
    devices,
    requests: myRequests(s),
    stale: state === "stale" || state === "error" || Date.now() - Date.parse(sample) > 300000,
    renameDevice(id: string, name: string) {
      const ok = rename(s, id, name);
      update();
      return ok;
    },
    addRequest(r: Draft) {
      const err = submitRequest(s, r);
      update();
      return err;
    },
  };
}
const PortalCtx = createContext<ReturnType<typeof usePersonalData>>(null!);
export function PortalStoreProvider({
  session,
  children,
}: {
  session: Session;
  children: ReactNode;
}) {
  return <PortalCtx.Provider value={usePersonalData(session)}>{children}</PortalCtx.Provider>;
}
export const usePortal = () => useContext(PortalCtx);
