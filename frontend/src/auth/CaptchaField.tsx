import { useCallback, useEffect, useState } from "react";
import { RefreshCw } from "lucide-react";
import { fetchCaptcha } from "../api/auth";
import type { ApiCaptcha } from "../api/types";
import { Field, Input } from "../ds/primitives";

export function useCaptcha() {
  const [captcha, setCaptcha] = useState<ApiCaptcha | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");

  const refresh = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      setCaptcha(await fetchCaptcha());
    } catch {
      setCaptcha(null);
      setError("验证码加载失败，点击图片重试");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  return { captcha, loading, error, refresh };
}

export function CaptchaField({
  id,
  captcha,
  loading,
  error,
  text,
  onTextChange,
  onRefresh,
  disabled,
}: {
  id: string;
  captcha: ApiCaptcha | null;
  loading: boolean;
  error?: string;
  text: string;
  onTextChange: (value: string) => void;
  onRefresh: () => void;
  disabled?: boolean;
}) {
  return (
    <Field label="验证码" htmlFor={id} error={error}>
      <div className="grid grid-cols-[1fr_132px] gap-2.5">
        <Input
          id={id}
          inputMode="numeric"
          autoComplete="off"
          maxLength={5}
          placeholder="请输入图中数字"
          value={text}
          disabled={disabled}
          invalid={!!error}
          onChange={(event) => onTextChange(event.target.value)}
        />
        <button
          type="button"
          aria-label="刷新验证码"
          title="看不清？点击刷新"
          disabled={disabled || loading}
          onClick={onRefresh}
          className="relative flex h-10 items-center justify-center overflow-hidden rounded-md border border-line-strong bg-[#eef3fb] text-xs text-ink-3 transition hover:border-brand disabled:cursor-not-allowed"
        >
          {captcha ? (
            <img src={captcha.image} alt="验证码图片" className="h-full w-full object-cover" />
          ) : (
            <span className="flex items-center gap-1">
              <RefreshCw size={13} className={loading ? "animate-spin" : ""} />
              {loading ? "加载中" : "点击重试"}
            </span>
          )}
        </button>
      </div>
    </Field>
  );
}
