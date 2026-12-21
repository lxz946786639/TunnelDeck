import { createContext, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import {
  changeMyDeviceVpnPassword,
  myDeviceCertificates,
  myDeviceRequests,
  myDevices,
  mySessions,
  myTraffic,
  renameMyDevice,
  revealRequestPassword,
  submitDeviceRequest,
  type SubmitDeviceRequestInput,
} from "../api/portal";
import type { ApiDevice, ApiDeviceCertificate, ApiSession, ApiTrafficSummary } from "../api/types";
import type { Session } from "../state/session";

export type PortalConnection = {
  id: string;
  userId: string;
  deviceId: string;
  startedAt: string;
  endedAt: string | null;
  sourceAddr: string;
  vpn: string;
  bytesIn: number;
  bytesOut: number;
  inferred: boolean;
};

export type PortalRequest = {
  id: string;
  userId: string;
  deviceId?: string;
  kind: string;
  deviceName: string;
  platform: string;
  reason: string;
  status: string;
  createdAt: string;
  vpnUsername?: string;
  passwordRevealedAt?: string;
  validityDays: number;
  fixedIp: string;
  requestedIp?: string;
  requestedRoutes?: string[];
  coverageExceptionNote?: string;
  vpnCredentialMode: string;
  credentialDeliveryReady: boolean;
};

// 一次性 VPN 凭据：仅在申请界面揭示一次，服务端随即清空明文。
export type PortalOneTimeCredential = {
  requestId: string;
  vpnUsername: string;
  vpnPassword: string;
};

export type PortalDevice = ApiDevice & {
  certificates: ApiDeviceCertificate[];
  certCN: string;
  certSerial: string;
  certStatus: "valid" | "expiring" | "expired" | "revoked" | "pending";
  fixedIp: string | null;
  notBefore: string;
  notAfter: string;
  unissued: boolean;
  failed: boolean;
};

type PersonalData = {
  sample: string;
  devices: PortalDevice[];
  sessions: PortalConnection[];
  requests: PortalRequest[];
  oneTimeCredentials: PortalOneTimeCredential[];
  traffic: ApiTrafficSummary | null;
  stale: boolean;
  error: string;
  refresh: () => Promise<void>;
  renameDevice: (id: string, name: string) => Promise<void>;
  addRequest: (input: Omit<SubmitDeviceRequestInput, "kind" | "device_id" | "device_name" | "platform" | "reason"> & {
    kind: string;
    deviceId?: string;
    deviceName: string;
    platform: string;
    reason: string;
  }) => Promise<void>;
  revealRequestPassword: (id: string) => Promise<void>;
  changeDeviceVpnPassword: (id: string, currentPassword: string, newPassword: string, confirmPassword: string) => Promise<void>;
};

function usePersonalData(session: Session): PersonalData {
  const [devices, setDevices] = useState<PortalDevice[]>([]);
  const [sessions, setSessions] = useState<PortalConnection[]>([]);
  const [requests, setRequests] = useState<PortalRequest[]>([]);
  const [oneTimeCredentials, setOneTimeCredentials] = useState<PortalOneTimeCredential[]>([]);
  const [traffic, setTraffic] = useState<ApiTrafficSummary | null>(null);
  const [sample, setSample] = useState(() => new Date().toISOString());
  const [stale, setStale] = useState(true);
  const [error, setError] = useState("");

  const refresh = async () => {
    const [deviceResult, sessionResult, requestResult, trafficResult] = await Promise.all([
      myDevices(),
      mySessions(),
      myDeviceRequests(),
      myTraffic("day"),
    ]);
    const certificates = await Promise.all(
      deviceResult.items.map((device) =>
        myDeviceCertificates(device.id)
          .then((result) => result.items)
          .catch(() => [] as ApiDeviceCertificate[]),
      ),
    );
    const certMap = new Map(deviceResult.items.map((device, index) => [device.id, certificates[index] || []]));
    setDevices(
      deviceResult.items.map((device) => {
        const certs = certMap.get(device.id) || [];
        const active =
          certs.find((cert) => cert.state === "valid" || cert.state === "expiring") || certs[0];
        const revoked = certs.find((cert) => cert.state === "revoked" || cert.state === "revoking");
        let certStatus: PortalDevice["certStatus"] = "pending";
        if (revoked) certStatus = "revoked";
        else if (active) certStatus = active.state === "expiring" ? "expiring" : "valid";
        const notAfter = active?.not_after || "";
        if (certStatus === "valid" && notAfter && Date.parse(notAfter) <= Date.now()) certStatus = "expired";
        return {
          ...device,
          certificates: certs,
          certCN: device.current_cn || active?.common_name || "",
          certSerial: active?.serial || "",
          certStatus,
          fixedIp: null,
          notBefore: active?.not_before || device.created_at,
          notAfter,
          unissued: !device.current_cn && !active,
          failed: device.state === "failed",
        };
      }),
    );
    setSessions(
      sessionResult.items.map((item: ApiSession) => ({
        id: item.id,
        userId: session.userId,
        deviceId: item.device_id || "",
        startedAt: item.started_at || item.last_sampled_at || "",
        endedAt: item.ended_at ?? null,
        sourceAddr: item.source_ip || "",
        vpn: item.vpn_ip || "",
        bytesIn: item.bytes_in,
        bytesOut: item.bytes_out,
        inferred: item.confidence === "inferred",
      })),
    );
    setRequests(
      requestResult.items.map((item) => ({
        id: item.id,
        userId: item.user_id,
        deviceId: item.device_id,
        kind: item.kind,
        deviceName: item.device_name,
        platform: item.platform,
        reason: item.reason,
        status: item.state,
        createdAt: item.created_at,
        vpnUsername: item.vpn_username,
        passwordRevealedAt: item.password_revealed_at,
        validityDays: item.validity_days,
        fixedIp: item.fixed_ip,
        requestedIp: item.requested_fixed_ip,
        requestedRoutes: item.requested_route_cidrs ?? [],
        coverageExceptionNote: item.coverage_exception_note,
        vpnCredentialMode: item.vpn_credential_mode,
        credentialDeliveryReady: item.credential_delivery_ready,
      })),
    );
    setTraffic(trafficResult.summary);
    setSample(new Date().toISOString());
    setStale(false);
    setError("");
  };

  useEffect(() => {
    let active = true;
    const load = () =>
      refresh().catch((cause) => {
        if (!active) return;
        setStale(true);
        setError(cause instanceof Error ? cause.message : "数据读取失败");
      });
    void load();
    const timer = window.setInterval(load, 30000);
    const onVisible = () => { if (document.visibilityState === "visible") load(); };
    window.addEventListener("focus", onVisible);
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      active = false;
      window.clearInterval(timer);
      window.removeEventListener("focus", onVisible);
      document.removeEventListener("visibilitychange", onVisible);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [session.userId]);

  const renameDevice = async (id: string, name: string) => {
    await renameMyDevice(id, name);
    await refresh();
  };

  const addRequest: PersonalData["addRequest"] = async (input) => {
    await submitDeviceRequest({
      kind: input.kind,
      device_id: input.deviceId,
      device_name: input.deviceName,
      platform: input.platform,
      reason: input.reason,
      validity_days: input.validity_days,
      vpn_credential_mode: input.vpn_credential_mode,
      vpn_password: input.vpn_password,
      fixed_ip: input.fixed_ip,
      requested_fixed_ip: input.requested_fixed_ip,
      requested_route_cidrs: input.requested_route_cidrs,
    });
    await refresh();
  };

  const revealOneTimePassword = async (id: string) => {
    const credential = await revealRequestPassword(id);
    setOneTimeCredentials((prev) => {
      const known = new Set(prev.map((c) => c.requestId));
      if (known.has(credential.request_id)) return prev;
      return [...prev, {
        requestId: credential.request_id,
        vpnUsername: credential.vpn_username,
        vpnPassword: credential.password,
      }];
    });
    await refresh();
  };

  const changeDeviceVpnPassword = async (
    id: string,
    currentPassword: string,
    newPassword: string,
    confirmPassword: string,
  ) => {
    await changeMyDeviceVpnPassword(id, {
      current_password: currentPassword,
      new_password: newPassword,
      confirm_password: confirmPassword,
    });
    await refresh();
  };

  return useMemo(
    () => ({
      sample, devices, sessions, requests, oneTimeCredentials, traffic, stale, error,
      refresh, renameDevice, addRequest,
      revealRequestPassword: revealOneTimePassword,
      changeDeviceVpnPassword,
    }),
    [sample, devices, sessions, requests, oneTimeCredentials, traffic, stale, error],
  );
}

const PortalCtx = createContext<PersonalData | null>(null);
export function PortalStoreProvider({ session, children }: { session: Session; children: ReactNode }) {
  const value = usePersonalData(session);
  return <PortalCtx.Provider value={value}>{children}</PortalCtx.Provider>;
}
export const usePortal = () => {
  const value = useContext(PortalCtx);
  if (!value) throw new Error("Portal context is unavailable");
  return value;
};
