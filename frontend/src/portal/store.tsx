import {
  createContext,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import {
  changeMyCertificateAssetVpnPassword,
  myCertificateRequests,
  myCertificateAssets,
  mySessions,
  myTraffic,
  renameMyCertificateAsset,
  quickCertificateRequest,
  revealRequestPassword,
  submitCertificateRequest,
  type SubmitCertificateRequestInput,
} from "../api/portal";
import type {
  ApiCertificateAsset,
  ApiCertificateAssetCertificate,
  ApiCertificateRequest,
  ApiSession,
  ApiTrafficSummary,
} from "../api/types";
import type { Session } from "../state/session";
import { isAbortError, LatestRequest, startVisiblePolling } from "../lib/requests";

import { requestFailureMessage } from "../lib/format";
export type PortalConnection = {
  id: string;
  userId: string;
  certificateId: string;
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
  certificateId?: string;
  certificateType: "normal" | "temp";
  kind: string;
  certificateName: string;
  platform: string;
  reason: string;
  status: string;
  /** Server-derived display state: pending/approved/issuing/completed/issue_failed/rejected. */
  displayState: string;
  createdAt: string;
  reviewedAt?: string;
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
  /** True after the user confirmed saving the credential in the dialog. */
  saved: boolean;
};

export type PortalCertificateAsset = ApiCertificateAsset & {
  /**
   * CertificateVersion history (newest first) fetched on demand from
   * /me/certificates/{id}/certificates for the detail view. The list endpoint only
   * carries the latest certificate projection, so this is empty until the
   * detail fetch lands.
   */
  certificates: ApiCertificateAssetCertificate[];
  certCN: string;
  certSerial: string;
  /**
   * CertificateVersion status derived from the server's portal_status (authoritative
   * latest-certificate + live-operation derivation). One of valid, expiring,
   * expired, revoked, issuing, unissued, failed, disabled, pending, rejected.
   */
  certStatus:
    | "valid"
    | "expiring"
    | "expired"
    | "revoked"
    | "issuing"
    | "unissued"
    | "failed"
    | "disabled"
    | "pending"
    | "rejected";
  fixedIp: string | null;
  notBefore: string;
  notAfter: string;
  /** True while a certificate issuance task is live for this certificate. */
  issuing: boolean;
  /** True when the certificate has never had a certificate. */
  unissued: boolean;
  /** True when the latest certificate row is not in a usable state. */
  failed: boolean;
};

const KNOWN_CERT_STATUSES = [
  "valid",
  "expiring",
  "expired",
  "revoked",
  "issuing",
  "unissued",
  "failed",
  "disabled",
  "pending",
  "rejected",
] as const;

/**
 * Normalize the server portal_status into the portal certificate shape. The server
 * is authoritative: a certificate that already has a certificate is never "issuing"
 * and a revoked certificate always wins over certificate flags.
 */
export function normalizePortalCertificateAsset(
  certificate: ApiCertificateAsset,
): PortalCertificateAsset {
  // The list endpoint carries only the latest certificate projection (id,
  // serial, state, not_after, config_ready). Full history is loaded on demand
  // for the detail view; list rows stay authoritative via portal_status.
  const cert = certificate.certificate;
  const server = certificate.portal_status;
  let certStatus: PortalCertificateAsset["certStatus"];
  let issuing = false;
  if (
    server &&
    KNOWN_CERT_STATUSES.includes(server.cert_status as PortalCertificateAsset["certStatus"])
  ) {
    certStatus = server.cert_status as PortalCertificateAsset["certStatus"];
    issuing = !!server.issuing;
  } else if (cert) {
    switch (cert.state) {
      case "valid":
      case "expiring":
        certStatus = cert.state;
        break;
      case "expired":
        certStatus = "expired";
        break;
      case "revoked":
        certStatus = "revoked";
        break;
      default:
        certStatus = "failed";
    }
  } else {
    certStatus =
      certificate.state === "pending"
        ? "pending"
        : certificate.state === "disabled"
          ? "disabled"
          : certificate.state === "failed"
            ? "failed"
            : certificate.state === "rejected"
              ? "rejected"
              : "unissued";
  }
  // A "valid" projection that is already past its not_after is expired; the
  // server recomputes this on its next sweep, the portal must not show a
  // stale "valid" badge in the meantime.
  if (
    certStatus === "valid" &&
    cert &&
    cert.not_after &&
    Date.parse(cert.not_after) <= Date.now()
  ) {
    certStatus = "expired";
  }
  const notAfter = cert?.not_after || "";
  return {
    ...certificate,
    certificates: [],
    certCN: certificate.current_cn || "",
    certSerial: cert?.serial || "",
    certStatus,
    fixedIp: null,
    notBefore: "",
    notAfter,
    issuing,
    unissued: !cert,
    failed: certStatus === "failed",
  };
}

type PersonalData = {
  sample: string;
  certificates: PortalCertificateAsset[];
  sessions: PortalConnection[];
  requests: PortalRequest[];
  oneTimeCredentials: PortalOneTimeCredential[];
  traffic: ApiTrafficSummary | null;
  stale: boolean;
  error: string;
  refresh: () => Promise<void>;
  renameCertificateAsset: (id: string, name: string, deviceDescription: string) => Promise<void>;
  addRequest: (
    input: Omit<
      SubmitCertificateRequestInput,
      "kind" | "certificate_id" | "certificate_name" | "platform" | "reason"
    > & {
      kind: string;
      certificateId?: string;
      certificateName: string;
      platform: string;
      reason: string;
    },
  ) => Promise<void>;
  quickRequest: () => Promise<{
    request_id: string;
    certificate_id: string;
    operation_id: string;
    request: PortalRequest;
  }>;
  revealRequestPassword: (id: string) => Promise<void>;
  markCredentialSaved: (requestId: string) => void;
  changeCertificateAssetVpnPassword: (
    id: string,
    currentPassword: string,
    newPassword: string,
    confirmPassword: string,
  ) => Promise<void>;
};

function mapPortalRequest(
  item: ApiCertificateRequest,
  userId: string = item.user_id,
): PortalRequest {
  return {
    id: item.id,
    userId,
    certificateId: item.certificate_id || undefined,
    certificateType: item.certificate_type || "normal",
    kind: item.kind,
    certificateName: item.certificate_name,
    platform: item.platform,
    reason: item.reason,
    status: item.state,
    displayState: item.display_state ?? item.state,
    createdAt: item.created_at,
    reviewedAt: item.reviewed_at,
    vpnUsername: item.vpn_username,
    passwordRevealedAt: item.password_revealed_at,
    validityDays: item.validity_days,
    fixedIp: item.fixed_ip,
    requestedIp: item.requested_fixed_ip,
    requestedRoutes: item.requested_route_cidrs ?? [],
    coverageExceptionNote: item.coverage_exception_note,
    vpnCredentialMode: item.vpn_credential_mode,
    credentialDeliveryReady: item.credential_delivery_ready,
  };
}

function usePersonalData(session: Session): PersonalData {
  const [certificates, setCertificateAssets] = useState<PortalCertificateAsset[]>([]);
  const [sessions, setSessions] = useState<PortalConnection[]>([]);
  const [requests, setRequests] = useState<PortalRequest[]>([]);
  const [oneTimeCredentials, setOneTimeCredentials] = useState<PortalOneTimeCredential[]>([]);
  const [traffic, setTraffic] = useState<ApiTrafficSummary | null>(null);
  const [sample, setSample] = useState(() => new Date().toISOString());
  const [stale, setStale] = useState(true);
  const [error, setError] = useState("");
  const requestsRef = useRef(new LatestRequest());

  const refresh = async () => {
    const request = requestsRef.current.start();
    let results;
    try {
      results = await Promise.all([
        myCertificateAssets(request.signal),
        mySessions(request.signal),
        myCertificateRequests(request.signal),
        myTraffic("day", request.signal),
      ]);
    } catch (cause) {
      if (!request.isLatest() || isAbortError(cause)) return;
      setStale(true);
      setError(requestFailureMessage(cause, "数据读取失败"));
      throw cause;
    }
    if (!request.isLatest()) return;
    const [certificateResult, sessionResult, requestResult, trafficResult] = results;
    setCertificateAssets(
      certificateResult.items.map((certificate) => normalizePortalCertificateAsset(certificate)),
    );
    setSessions(
      sessionResult.items.map((item: ApiSession) => ({
        id: item.id,
        userId: session.userId,
        certificateId: item.certificate_id || "",
        startedAt: item.started_at || item.last_sampled_at || "",
        endedAt: item.ended_at ?? null,
        sourceAddr: item.source_ip || "",
        vpn: item.vpn_ip || "",
        bytesIn: item.bytes_in,
        bytesOut: item.bytes_out,
        inferred: item.confidence === "inferred",
      })),
    );
    setRequests(requestResult.items.map((item) => mapPortalRequest(item, session.userId)));
    setTraffic(trafficResult.summary);
    setSample(new Date().toISOString());
    setStale(false);
    setError("");
  };

  useEffect(() => {
    const poll = () => refresh().catch(() => undefined);
    void poll();
    const stopPolling = startVisiblePolling(poll, 30000);
    return () => {
      requestsRef.current.cancel();
      stopPolling();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [session.userId]);

  const renameCertificateAsset = async (id: string, name: string, deviceDescription: string) => {
    await renameMyCertificateAsset(id, name, deviceDescription);
    await refresh();
  };

  const addRequest: PersonalData["addRequest"] = async (input) => {
    await submitCertificateRequest({
      kind: input.kind,
      certificate_id: input.certificateId,
      certificate_name: input.certificateName,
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

  const quickRequest: PersonalData["quickRequest"] = async () => {
    const res = await quickCertificateRequest();
    await refresh();
    const created = (await myCertificateRequests()).items.find(
      (item) => item.id === res.request_id,
    );
    if (!created) throw new Error("临时证书申请记录读取失败，请刷新后重试");
    return {
      ...res,
      request: {
        ...mapPortalRequest(created),
        credentialDeliveryReady: created.credential_delivery_ready,
      },
    };
  };

  const revealOneTimePassword = async (id: string) => {
    const credential = await revealRequestPassword(id);
    setOneTimeCredentials((prev) => {
      const known = new Set(prev.map((c) => c.requestId));
      if (known.has(credential.request_id)) return prev;
      return [
        ...prev,
        {
          requestId: credential.request_id,
          vpnUsername: credential.vpn_username,
          vpnPassword: credential.password,
          saved: false,
        },
      ];
    });
    await refresh();
  };

  const markCredentialSaved = (requestId: string) => {
    setOneTimeCredentials((prev) =>
      prev.map((c) => (c.requestId === requestId ? { ...c, saved: true } : c)),
    );
  };

  const changeCertificateAssetVpnPassword = async (
    id: string,
    currentPassword: string,
    newPassword: string,
    confirmPassword: string,
  ) => {
    await changeMyCertificateAssetVpnPassword(id, {
      current_password: currentPassword,
      new_password: newPassword,
      confirm_password: confirmPassword,
    });
    await refresh();
  };

  return useMemo(
    () => ({
      sample,
      certificates,
      sessions,
      requests,
      oneTimeCredentials,
      traffic,
      stale,
      error,
      refresh,
      renameCertificateAsset,
      addRequest,
      quickRequest,
      revealRequestPassword: revealOneTimePassword,
      markCredentialSaved,
      changeCertificateAssetVpnPassword,
    }),
    [
      sample,
      certificates,
      sessions,
      requests,
      oneTimeCredentials,
      traffic,
      stale,
      error,
      markCredentialSaved,
    ],
  );
}

const PortalCtx = createContext<PersonalData | null>(null);
export function PortalStoreProvider({
  session,
  children,
}: {
  session: Session;
  children: ReactNode;
}) {
  const value = usePersonalData(session);
  return <PortalCtx.Provider value={value}>{children}</PortalCtx.Provider>;
}
export const usePortal = () => {
  const value = useContext(PortalCtx);
  if (!value) throw new Error("Portal context is unavailable");
  return value;
};
