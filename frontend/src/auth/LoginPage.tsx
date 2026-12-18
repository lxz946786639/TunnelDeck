import { useState, type FormEvent } from "react"
import { CircleHelp, LockKeyhole, UserRound } from "lucide-react"
import { Button, Field, Input, PasswordInput } from "../ds/primitives"
import { Banner } from "../ds/feedback"
import { useSession } from "../state/session"
import AuthFrame from "./AuthFrame"

export default function LoginPage() {
  const { login } = useSession()
  const [name, setName] = useState("")
  const [pwd, setPwd] = useState("")
  const [errors, setErrors] = useState<{ name?: string; pwd?: string; form?: string }>({})
  const [busy, setBusy] = useState(false)

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    if (busy) return
    if (!name.trim() || !pwd.trim()) {
      setErrors({
        name: name.trim() ? undefined : "请输入用户名",
        pwd: pwd.trim() ? undefined : "请输入密码",
      })
      return
    }
    setBusy(true)
    setErrors({})
    const result = await login(name, pwd)
    setBusy(false)
    setPwd("")
    if (!result.ok) setErrors({ form: result.error })
  }

  return (
    <AuthFrame tools={<span />} title="账号登录" description="使用 TunnelDeck 本地账号登录">
      {errors.form && <Banner tone="bad" className="mb-4">{errors.form}</Banner>}
      <form onSubmit={submit} autoComplete="off" noValidate>
        <Field label="用户名" htmlFor="login" error={errors.name}>
          <div className="relative">
            <UserRound className="pointer-events-none absolute top-3.5 left-3.5 text-slate-400" size={18} />
            <Input
              id="login"
              className="!pl-10"
              placeholder="请输入用户名"
              value={name}
              disabled={busy}
              invalid={!!errors.name}
              onChange={(event) => {
                setName(event.target.value)
                setErrors({})
              }}
            />
          </div>
        </Field>
        <div className="mt-5">
          <Field label="密码" htmlFor="pwd" error={errors.pwd}>
            <div className="relative">
              <PasswordInput
                id="pwd"
                className="!pl-10"
                autoComplete="off"
                placeholder="请输入密码"
                disabled={busy}
                value={pwd}
                invalid={!!errors.pwd}
                onChange={(event) => {
                  setPwd(event.target.value)
                  setErrors({})
                }}
              />
              <LockKeyhole className="pointer-events-none absolute top-3.5 left-3.5 text-slate-400" size={18} />
            </div>
          </Field>
        </div>
        <Button type="submit" variant="primary" className="mt-7 w-full shadow-sm" loading={busy}>
          {busy ? "登录中…" : "登录"}
        </Button>
      </form>
      <p className="mt-6 flex items-center justify-center gap-1.5 border-t border-line pt-5 text-sm text-slate-500">
        <CircleHelp size={15} />
        无法登录？请联系系统管理员
      </p>
    </AuthFrame>
  )
}
