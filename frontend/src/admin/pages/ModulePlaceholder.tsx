import { CircleDashed, Construction } from 'lucide-react'
import { Card, CardHeader, PageHeader } from '../../ds/primitives'
import { Tag } from '../../ds/status'
import type { NavItem } from '../nav'

export default function ModulePlaceholder({ item }: { item: NavItem }) {
  return (
    <>
      <PageHeader title={item.label} desc={item.desc} />
      <Card>
        <CardHeader
          title="模块规划"
          desc="应用外壳与共享组件已就绪，本模块页面将在后续步骤逐步搭建。"
          extra={
            <Tag tone="neutral" icon={<Construction className="size-3.5" />}>
              待搭建
            </Tag>
          }
        />
        <ul className="divide-y divide-line">
          {item.scope.map((s) => (
            <li key={s} className="flex items-center gap-2.5 px-4 py-2.5 text-sm text-ink-2">
              <CircleDashed className="size-4 text-ink-3" />
              {s}
            </li>
          ))}
        </ul>
      </Card>
    </>
  )
}
