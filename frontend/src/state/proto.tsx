import { createContext, useContext, useState, type ReactNode } from 'react'
import { FlaskConical } from 'lucide-react'
import { Popover } from '../ds/overlay'
import { cx } from '../ds/cx'

/** 原型状态切换：用于演示加载、空数据、请求失败、采集过期等状态。 */
export type ProtoState = 'normal' | 'loading' | 'empty' | 'error' | 'stale'
export const protoStateLabels: Record<ProtoState, string> = {
  normal: '正常数据',
  loading: '加载中',
  empty: '无数据',
  error: '请求失败',
  stale: '采集过期 / 未知',
}

const Ctx = createContext<{ state: ProtoState; setState: (s: ProtoState) => void }>({ state: 'normal', setState: () => {} })

export function ProtoStateProvider({ children }: { children: ReactNode }) {
  const [state, setState] = useState<ProtoState>('normal')
  return <Ctx.Provider value={{ state, setState }}>{children}</Ctx.Provider>
}
export const useProtoState = () => useContext(Ctx)

export function ProtoStateSwitcher({ dark }: { dark?: boolean }) {
  const { state, setState } = useProtoState()
  const [open, setOpen] = useState(false)
  return (
    <div className="relative">
      <button
        onClick={() => setOpen((o) => !o)}
        className={cx(
          'inline-flex h-8 items-center gap-1.5 rounded-md border border-dashed px-2.5 text-xs',
          dark ? 'border-white/25 text-white/80 hover:bg-white/10' : 'border-line-strong text-ink-2 hover:bg-subtle',
          state !== 'normal' && 'border-warn text-warn',
        )}
        title="原型状态演示，非产品功能"
      >
        <FlaskConical className="size-3.5" />
        原型状态：{protoStateLabels[state]}
      </button>
      <Popover open={open} onClose={() => setOpen(false)} className="right-0 w-56">
        <p className="px-2.5 pb-1 pt-1.5 text-[11px] text-ink-3">仅用于原型评审，切换当前页面的数据状态</p>
        {(Object.keys(protoStateLabels) as ProtoState[]).map((k) => (
          <button
            key={k}
            onClick={() => {
              setState(k)
              setOpen(false)
            }}
            className={cx(
              'flex w-full items-center justify-between rounded-md px-2.5 py-1.5 text-left text-sm hover:bg-subtle',
              k === state && 'font-medium text-brand',
            )}
          >
            {protoStateLabels[k]}
            {k === state && <span className="text-xs">当前</span>}
          </button>
        ))}
      </Popover>
    </div>
  )
}
