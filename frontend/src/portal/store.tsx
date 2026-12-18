import { createContext, useContext, useState, useEffect, type ReactNode } from "react";
import type { Session } from "../state/session";
import { useProtoState } from "../state/proto";
import { myDevices, myRequests, rename, submitRequest, lastSample, type Draft } from "./portalApi";
function usePersonalData(s: Session) {
  const [, refresh] = useState(0),
    { state } = useProtoState();
  const update = () => refresh((n) => n + 1);
  useEffect(() => {
    const timer = setInterval(update, 30000);
    return () => clearInterval(timer);
  }, []);
  const sample = lastSample();
  return {
    sample,
    devices: myDevices(s),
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
