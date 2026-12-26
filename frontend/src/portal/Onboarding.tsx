import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { ArrowLeft, ArrowRight, Compass } from "lucide-react";
import { completeOnboarding, myOnboardingProgress } from "../api/portal";
import { Button } from "../ds/primitives";
import { Modal } from "../ds/overlay";
import { cx } from "../ds/cx";
import { Link } from "../lib/router";
import { useSession } from "../state/session";
import { usePortal } from "./store";

type OnboardingCtx = {
  /** ISO time the guide was completed/dismissed, or null while still pending. */
  completedAt: string | null;
  open: boolean;
  /** null = still loading; false = no successful download recorded. */
  clientPackageDownloaded: boolean | null;
  /** Number of finished steps out of 3, derived from real portal data. */
  stepsDone: number;
  openGuide: () => void;
  finish: () => void;
};

const Ctx = createContext<OnboardingCtx | null>(null);

const STEP_TITLES = ["申请证书", "下载客户端并导入配置", "连接并查看状态"] as const;

/**
 * 门户首次登录操作引导。首次进入自动弹出三步向导（申请证书 → 下载客户端并
 * 导入配置 → 连接并查看状态）；完成、跳过或关闭都会持久化，之后只能通过概览
 * 页的常驻入口重开。
 */
export function PortalOnboardingProvider({ children }: { children: ReactNode }) {
  const { session } = useSession();
  const portal = usePortal();
  const [completedAt, setCompletedAt] = useState<string | null>(
    session?.onboardingCompletedAt ?? null,
  );
  const [open, setOpen] = useState(false);
  const [step, setStep] = useState(0);
  const [clientPackageDownloaded, setClientPackageDownloaded] = useState<boolean | null>(null);
  // Auto-open at most once per page load so closing the guide never re-triggers.
  const autoOpened = useRef(false);

  useEffect(() => {
    if (autoOpened.current) return;
    autoOpened.current = true;
    if (!completedAt) setOpen(true);
    // Intentionally mount-only: completedAt is read once from the session.
  }, []);

  useEffect(() => {
    let alive = true;
    myOnboardingProgress()
      .then((r) => {
        if (alive) setClientPackageDownloaded(!!r.client_package_downloaded);
      })
      .catch(() => undefined);
    return () => {
      alive = false;
    };
  }, []);

  const certDone = portal.certificates.length > 0;
  // A recorded installer download is the direct signal. An existing VPN
  // session proves the client is installed and configured even when the
  // download happened anonymously or outside the portal, so it also counts.
  const downloadDone = clientPackageDownloaded === true || portal.sessions.length > 0;
  const connectDone = portal.sessions.length > 0;
  const stepsDone = [certDone, downloadDone, connectDone].filter(Boolean).length;

  const openGuide = useCallback(() => {
    setStep(0);
    setOpen(true);
  }, []);

  // 完成、跳过、关闭（X 或遮罩）统一走这里：先关弹窗，再持久化；
  // 接口失败时静默保持未完成，下次登录再提示。
  const finish = useCallback(() => {
    setOpen(false);
    void completeOnboarding()
      .then(() => setCompletedAt(new Date().toISOString()))
      .catch(() => undefined);
  }, []);

  const live = portal.sessions.find((c) => !c.endedAt);
  const statusLine = (i: number): string => {
    if (i === 0) {
      if (!portal.certificates.length)
        return portal.requests.length
          ? `已提交 ${portal.requests.length} 项证书申请，等待签发`
          : "当前还没有证书";
      return `已登记 ${portal.certificates.length} 张证书`;
    }
    if (i === 1) {
      if (clientPackageDownloaded === true) return "已检测到客户端下载记录";
      if (portal.sessions.length > 0) return "已有连接记录，客户端已安装并在用";
      if (clientPackageDownloaded === null) return "正在检测客户端下载记录…";
      return "尚未检测到客户端下载记录";
    }
    if (!portal.sessions.length) return "暂无连接记录";
    return `已有 ${portal.sessions.length} 次连接记录 · ${live ? "当前在线" : "当前未连接"}`;
  };

  const stepDone = [certDone, downloadDone, connectDone][step];
  const bodies = [
    "登录密码只用于本门户，VPN 连接使用证书。普通证书需管理员审批后签发，临时证书免审批、自动签发。",
    "先到「客户端与帮助」下载并安装客户端，再回到「我的证书」下载 .ovpn 配置文件并导入客户端。",
    "连接后在概览顶部查看当前状态，在「连接与流量」查看历史记录与流量。状态采集约有延迟，请稍后查看。",
  ];

  return (
    <Ctx.Provider
      value={{ completedAt, open, clientPackageDownloaded, stepsDone, openGuide, finish }}
    >
      {children}
      <Modal
        open={open}
        onClose={finish}
        title="操作引导"
        desc="三步完成从申请证书到查看连接状态"
        width={560}
        footer={
          <>
            <Button className="mr-auto" onClick={finish}>
              跳过引导
            </Button>
            {step > 0 && (
              <Button icon={<ArrowLeft className="size-3.5" />} onClick={() => setStep(step - 1)}>
                上一步
              </Button>
            )}
            {step < STEP_TITLES.length - 1 ? (
              <Button variant="primary" onClick={() => setStep(step + 1)}>
                下一步
                <ArrowRight className="size-3.5" />
              </Button>
            ) : (
              <Button variant="primary" onClick={finish}>
                完成引导
              </Button>
            )}
          </>
        }
      >
        <div className="space-y-4">
          <div className="flex items-center gap-2">
            {STEP_TITLES.map((t, i) => (
              <span
                key={t}
                className={cx(
                  "h-1.5 flex-1 rounded-full",
                  i < step ? "bg-brand" : i === step ? "bg-brand/60" : "bg-unk-soft",
                )}
              />
            ))}
            <span className="ml-2 shrink-0 text-xs text-ink-3">
              第 {step + 1} 步，共 {STEP_TITLES.length} 步
            </span>
          </div>
          <div>
            <h3 className="text-sm font-semibold text-ink">{STEP_TITLES[step]}</h3>
            <p className="mt-1.5 text-sm leading-relaxed text-ink-2">{bodies[step]}</p>
          </div>
          <div className="flex items-center gap-2 rounded-md border border-line bg-subtle px-3 py-2 text-sm">
            <span
              className={cx("size-2 shrink-0 rounded-full", stepDone ? "bg-ok" : "bg-unk")}
              aria-hidden
            />
            <span className={stepDone ? "text-ink" : "text-ink-2"}>{statusLine(step)}</span>
          </div>
          <div className="flex flex-wrap gap-2">
            {step === 0 && (
              <Link to="/portal/certificates">
                <Button variant="primary" size="sm">
                  去申请证书
                </Button>
              </Link>
            )}
            {step === 1 && (
              <>
                <Link to="/portal/help">
                  <Button variant="primary" size="sm">
                    去下载客户端
                  </Button>
                </Link>
                <Link to="/portal/certificates">
                  <Button size="sm">去下载配置</Button>
                </Link>
              </>
            )}
            {step === 2 && (
              <Link to="/portal/history">
                <Button variant="primary" size="sm">
                  查看连接记录
                </Button>
              </Link>
            )}
          </div>
        </div>
      </Modal>
    </Ctx.Provider>
  );
}

export const useOnboarding = () => {
  const value = useContext(Ctx);
  if (!value) throw new Error("Onboarding context is unavailable");
  return value;
};

/** 概览页常驻入口：位于问候行右侧的安静单行卡片，随时可重开引导。 */
export function OnboardingEntry() {
  const { stepsDone, openGuide } = useOnboarding();
  return (
    <div className="flex shrink-0 items-center gap-3 rounded-lg border border-line bg-surface px-4 py-3">
      <span className="flex size-9 shrink-0 items-center justify-center rounded-full bg-brand-soft text-brand">
        <Compass className="size-4.5" />
      </span>
      <div className="min-w-0 flex-1">
        <p className="text-sm font-medium text-ink">操作引导</p>
        <p className="mt-0.5 text-xs text-ink-3">
          {stepsDone >= STEP_TITLES.length
            ? "已完成全部步骤"
            : `已完成 ${stepsDone} / ${STEP_TITLES.length} 步`}
        </p>
      </div>
      <Button size="sm" onClick={openGuide}>
        查看引导
      </Button>
    </div>
  );
}
