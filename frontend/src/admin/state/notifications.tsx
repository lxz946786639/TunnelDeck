import { createContext, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { listNotifications, markNotificationsRead } from "../../api/admin";
import type { ApiNotification } from "../../api/types";
import { useToast } from "../../ds/overlay";
import { requestFailureMessage } from "../../lib/format";
import { isAbortError, LatestRequest, startVisiblePolling } from "../../lib/requests";

type NotificationsValue = {
  items: ApiNotification[];
  unreadCount: number;
  loading: boolean;
  error: string;
  refresh: () => Promise<void>;
  markRead: (key: string) => Promise<void>;
  markAllRead: () => Promise<void>;
};

const Ctx = createContext<NotificationsValue | null>(null);

const notificationBusinessKey = (items: ApiNotification[]) =>
  JSON.stringify(items.map(({ read_at: _readAt, ...item }) => item));

export function NotificationsProvider({
  children,
  onChanged,
}: {
  children: ReactNode;
  onChanged?: () => void;
}) {
  const [items, setItems] = useState<ApiNotification[]>([]);
  const [unreadCount, setUnreadCount] = useState(0);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const mounted = useRef(true);
  const changed = useRef(onChanged);
  const request = useRef(new LatestRequest());
  const streamVersion = useRef(0);
  const businessSnapshot = useRef("");
  const toast = useToast();
  changed.current = onChanged;

  const applySnapshot = (next: ApiNotification[], unread: number) => {
    setItems(next);
    setUnreadCount(unread);
  };

  const refresh = async () => {
    const current = request.current.start();
    const versionAtStart = streamVersion.current;
    try {
      const result = await listNotifications(current.signal);
      if (!mounted.current || !current.isLatest() || streamVersion.current !== versionAtStart) return;
      applySnapshot(result.items, result.unread_count);
      businessSnapshot.current = notificationBusinessKey(result.items);
      setError("");
    } catch (cause) {
      if (!mounted.current || !current.isLatest() || isAbortError(cause)) return;
      setError(requestFailureMessage(cause, "通知读取失败"));
    } finally {
      if (mounted.current && current.isLatest()) setLoading(false);
    }
  };

  useEffect(() => {
    mounted.current = true;
    void refresh();
    const stopPolling = startVisiblePolling(refresh, 60000);
    const source = new EventSource("/api/v1/notifications/stream", { withCredentials: true });
    source.addEventListener("notifications", (event) => {
      if (!(event instanceof MessageEvent)) return;
      try {
        const payload = JSON.parse(String(event.data)) as {
          items?: ApiNotification[];
          unread_count?: number;
        };
        if (!Array.isArray(payload.items) || typeof payload.unread_count !== "number") return;
        streamVersion.current++;
        applySnapshot(payload.items, payload.unread_count);
        const business = notificationBusinessKey(payload.items);
        if (business !== businessSnapshot.current) changed.current?.();
        businessSnapshot.current = business;
        setLoading(false);
        setError("");
      } catch {
        // Ignore one malformed frame; the polling fallback will repair state.
      }
    });
    return () => {
      mounted.current = false;
      request.current.cancel();
      stopPolling();
      source.close();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const markRead = async (key: string) => {
    if (!key) return;
    const previousReadAt = items.find((item) => item.key === key)?.read_at;
    if (previousReadAt) return;
    streamVersion.current++;
    setItems((current) =>
      current.map((item) =>
        item.key === key && !item.read_at ? { ...item, read_at: new Date().toISOString() } : item,
      ),
    );
    setUnreadCount((current) => Math.max(0, current - 1));
    try {
      await markNotificationsRead(key);
    } catch (cause) {
      setItems((current) =>
        current.map((item) => (item.key === key ? { ...item, read_at: previousReadAt } : item)),
      );
      setUnreadCount((current) => Math.min(items.length, current + 1));
      toast({ tone: "bad", title: "标记已读失败", desc: requestFailureMessage(cause) });
    }
  };

  const markAllRead = async () => {
    const previous = items;
    streamVersion.current++;
    setItems((current) =>
      current.map((item) => (item.read_at ? item : { ...item, read_at: new Date().toISOString() })),
    );
    setUnreadCount(0);
    try {
      await markNotificationsRead();
    } catch (cause) {
      setItems((current) =>
        current.map((item) => {
          const old = previous.find((candidate) => candidate.key === item.key);
          return old && !old.read_at ? { ...item, read_at: old.read_at } : item;
        }),
      );
      setUnreadCount(previous.filter((item) => !item.read_at).length);
      toast({ tone: "bad", title: "全部标记已读失败", desc: requestFailureMessage(cause) });
    }
  };

  return (
    <Ctx.Provider value={{ items, unreadCount, loading, error, refresh, markRead, markAllRead }}>
      {children}
    </Ctx.Provider>
  );
}

export const useNotifications = () => useContext(Ctx)!;
