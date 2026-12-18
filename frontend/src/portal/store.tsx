import { createContext, useContext, useState, useEffect, type ReactNode } from "react";
import type { Session } from "../state/session";
import { useProtoState } from "../state/proto";
import { myDevices, myRequests, rename, submitRequest, lastSample, loadMyDevices, type Draft } from "./portalApi";
import type { ApiDevice, ApiSession, ApiDeviceRequest } from "../api/types";
import { mySessions, myDeviceRequests, submitDeviceRequest } from "../api/portal";

type PortalConnection = {
  id: string;
  userId: string;
  deviceId: string;
  startedAt: string;
  endedAt: string | null;
  sourceAddr: string;
  bytesIn: number;
  bytesOut: number;
};

type PortalRequest = {
  id: string;
  userId: string;
  deviceId?: string;
  kind: string;
  deviceName: string;
  platform: string;
  reason: string;
  status: string;
  createdAt: string;
};

function usePersonalData(s: Session) {
  const [, refresh] = useState(0),
    { state } = useProtoState();
  const [remoteDevices, setRemoteDevices] = useState<ApiDevice[] | null>(null);
  const [remoteSessions, setRemoteSessions] = useState<ApiSession[] | null>(null);
  const [remoteRequests, setRemoteRequests] = useState<ApiDeviceRequest[] | null>(null);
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
    void mySessions().then((result) => { if (alive) setRemoteSessions(result.items) }).catch(() => { if (alive) setRemoteSessions([]) });
    void myDeviceRequests().then((result) => { if (alive) setRemoteRequests(result.items) }).catch(() => { if (alive) setRemoteRequests([]) });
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
  const sessions: PortalConnection[] = remoteSessions
    ? remoteSessions.map((c) => ({
        id: c.id,
        userId: s.userId,
        deviceId: c.device_id || "",
        startedAt: c.started_at || c.last_sampled_at || "",
        endedAt: c.ended_at,
        sourceAddr: c.source_ip || "",
        bytesIn: c.bytes_in,
        bytesOut: c.bytes_out,
      }))
    : [];
  const requests: PortalRequest[] = remoteRequests
    ? remoteRequests.map((r) => ({
        id: r.id,
        userId: r.user_id,
        deviceId: r.device_id,
        kind: r.kind,
        deviceName: r.device_name,
        platform: r.platform,
        reason: r.reason,
        status: r.state,
        createdAt: r.created_at,
      }))
    : myRequests(s);
  return {
    sample,
    devices,
    sessions,
    requests,
    stale: state === "stale" || state === "error" || Date.now() - Date.parse(sample) > 300000,
    renameDevice(id: string, name: string) {
      const ok = rename(s, id, name);
      update();
      return ok;
    },
    addRequest(r: Draft) {
      if (apiMode) {
        void submitDeviceRequest({ kind: r.kind, device_id: r.deviceId, device_name: r.deviceName, platform: r.platform, reason: r.reason })
          .then(() => update())
          .catch(() => {});
        update();
        return "";
      }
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
