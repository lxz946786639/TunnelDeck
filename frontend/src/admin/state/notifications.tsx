import { createContext, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import {
  deleteNotification as apiDeleteNotification,
  deleteResolvedNotifications,
  listNotifications,
  markNotificationsRead,
} from "../../api/admin";
import type { ApiNotification } from "../../api/types";
import { useToast } from "../../ds/overlay";
import { requestFailureMessage } from "../../lib/format";
import { isAbortError, LatestRequest, startVisiblePolling } from "../../lib/requests";

type NotificationsValue = {
  items: ApiNotification[];
  unreadCount: number;
  loading: boolean;
  error: string;
  version: number;
  refresh: () => Promise<void>;
  markRead: (id: string) => Promise<void>;
  markAllRead: () => Promise<void>;
  remove: (id: string) => Promise<void>;
  clearResolved: () => Promise<void>;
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
  const [version, setVersion] = useState(0);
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
      const result = await listNotifications({ limit: 20, priority: true }, current.signal);
      if (!mounted.current || !current.isLatest() || streamVersion.current !== versionAtStart)
        return;
      applySnapshot(result.items, result.unread_count);
      businessSnapshot.current = notificationBusinessKey(result.items);
      setError("");
      setVersion((value) => value + 1);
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
        setVersion((value) => value + 1);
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
  const markRead = async (id: string) => {
    if (!id) return;
    const currentItem = items.find((item) => item.id === id);
    if (currentItem?.read_at) return;
    streamVersion.current++;
    setItems((current) =>
      current.map((item) =>
        item.id === id && !item.read_at ? { ...item, read_at: new Date().toISOString() } : item,
      ),
    );
    setUnreadCount((current) => Math.max(0, current - 1));
    try {
      await markNotificationsRead(id);
      setVersion((value) => value + 1);
    } catch (cause) {
      setItems((current) =>
        current.map((item) => (item.id === id ? { ...item, read_at: currentItem?.read_at } : item)),
      );
      setUnreadCount((current) => current + 1);
      toast({ tone: "bad", title: "标记已读失败", desc: requestFailureMessage(cause) });
    }
  };

  const markAllRead = async () => {
    const previous = items;
    const previousUnread = unreadCount;
    streamVersion.current++;
    setItems((current) =>
      current.map((item) => (item.read_at ? item : { ...item, read_at: new Date().toISOString() })),
    );
    setUnreadCount(0);
    try {
      await markNotificationsRead();
      setVersion((value) => value + 1);
    } catch (cause) {
      setItems(previous);
      setUnreadCount(previousUnread);
      toast({ tone: "bad", title: "全部标记已读失败", desc: requestFailureMessage(cause) });
    }
  };
  const remove = async (id: string) => {
    const target = items.find((item) => item.id === id);
    if (!target) return;
    streamVersion.current++;
    setItems((current) => current.filter((item) => item.id !== id));
    if (!target.read_at) setUnreadCount((current) => Math.max(0, current - 1));
    try {
      await apiDeleteNotification(id);
      await refresh();
    } catch (cause) {
      toast({ tone: "bad", title: "删除通知失败", desc: requestFailureMessage(cause) });
      await refresh();
    }
  };

  const clearResolved = async () => {
    streamVersion.current++;
    try {
      const result = await deleteResolvedNotifications();
      toast({
        tone: "ok",
        title: "已清理历史通知",
        desc:
          result.deleted > 0 ? `已删除 ${result.deleted} 条已处理通知` : "没有可清理的已处理通知",
      });
      await refresh();
    } catch (cause) {
      toast({ tone: "bad", title: "清理已处理通知失败", desc: requestFailureMessage(cause) });
      await refresh();
    }
  };

  return (
    <Ctx.Provider
      value={{
        items,
        unreadCount,
        loading,
        error,
        version,
        refresh,
        markRead,
        markAllRead,
        remove,
        clearResolved,
      }}
    >
      {children}
    </Ctx.Provider>
  );
}

export const useNotifications = () => useContext(Ctx)!;
