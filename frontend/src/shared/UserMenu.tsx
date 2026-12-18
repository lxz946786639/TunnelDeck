import { useState } from 'react'
import { ChevronDown, KeyRound, LogOut, Palette, Repeat } from 'lucide-react'
import { useRouter } from '../lib/router'
import { cx } from '../ds/cx'
import { Popover } from '../ds/overlay'
import { Tag } from '../ds/status'
import { useSession } from '../state/session'
import ChangePasswordModal from './ChangePasswordModal'

export default function UserMenu({ compact }: { compact?: boolean }) {
  const { session, logout } = useSession()
  const { navigate } = useRouter()
  const [open, setOpen] = useState(false)
  const [pwdOpen, setPwdOpen] = useState(false)
  if (!session) return null
  const item = 'flex w-full items-center gap-2 rounded-md px-2.5 py-1.5 text-left text-sm text-ink hover:bg-subtle'
  return (
    <div className="relative">
      <button onClick={() => setOpen((o) => !o)} className="flex items-center gap-2 rounded-md py-1 pl-1 pr-2 hover:bg-unk-soft" aria-label="个人菜单" aria-expanded={open}>
        <span className="flex size-7 items-center justify-center rounded-full bg-brand-soft text-xs font-semibold text-brand">
          {session.displayName.slice(0, 1)}
        </span>
        <span className={cx('text-left leading-tight', compact && 'hidden sm:block')}>
          <span className="block text-sm text-ink">{session.displayName}</span>
          <span className="block text-[11px] text-ink-3">{session.role === 'admin' ? '管理员' : '普通用户'}</span>
        </span>
        <ChevronDown className={cx('size-3.5 text-ink-3', compact && 'hidden sm:block')} />
      </button>
      <Popover open={open} onClose={() => setOpen(false)} className="right-0 w-64">
        <div className="border-b border-line px-2.5 pb-2.5 pt-2">
          <p className="text-sm font-medium">{session.displayName}</p>
          <p className="mt-0.5 flex items-center gap-2 text-xs text-ink-3">
            <span className="font-mono">{session.login}</span>
            <Tag tone={session.role === 'admin' ? 'brand' : 'neutral'} noIcon>
              {session.role}
            </Tag>
          </p>
        </div>
        <div className="py-1">
          <button className={item} onClick={() => { setOpen(false); setPwdOpen(true) }}>
            <KeyRound className="size-4 text-ink-3" />
            修改登录密码
          </button>
          {session.role === 'admin' && (
            <button className={item} onClick={() => { setOpen(false); navigate('/admin/design') }}>
              <Palette className="size-4 text-ink-3" />
              组件规范（原型）
            </button>
          )}
          <button
            className={item}
            onClick={() => {
              setOpen(false)
              logout()
              navigate('/login?switch=1')
            }}
          >
            <Repeat className="size-4 text-ink-3" />
            原型评审 · 切换演示身份
          </button>
        </div>
        <div className="border-t border-line pt-1">
          <button
            className={cx(item, 'text-bad')}
            onClick={() => {
              logout()
              navigate('/login')
            }}
          >
            <LogOut className="size-4" />
            退出登录
          </button>
        </div>
      </Popover>
      <ChangePasswordModal open={pwdOpen} onClose={() => setPwdOpen(false)} />
    </div>
  )
}
