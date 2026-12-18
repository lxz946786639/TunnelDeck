import { ArrowUpRight } from "lucide-react";
import { Card, CardHeader, PageHeader } from "../../ds/primitives";
import { EmptyState, ErrorState, LoadingBlock } from "../../ds/feedback";
import { Unverified } from "../../ds/status";
import { Link } from "../../lib/router";
import { useProtoState } from "../../state/proto";
import { adminNav } from "../nav";

export default function WorkspaceSummary() {
  const { state, setState } = useProtoState();
  return (
    <>
      <PageHeader title="工作台" desc="当前为原型占位摘要，未接入生产环境。" />
      {state === "loading" ? (
        <Card>
          <LoadingBlock />
        </Card>
      ) : state === "error" ? (
        <Card>
          <ErrorState onRetry={() => setState("normal")} />
        </Card>
      ) : state === "empty" ? (
        <Card>
          <EmptyState />
        </Card>
      ) : (
        <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
          {adminNav.slice(1, 5).map(({ path, label, icon: Icon }, i) => (
            <Card key={path}>
              <Link to={path} className="block rounded-lg p-5 hover:bg-subtle">
                <div className="flex items-center gap-2 font-medium">
                  <Icon size={18} className="text-brand" />
                  {label}
                  <ArrowUpRight size={16} className="ml-auto text-ink-3" />
                </div>
                <div className="mt-6 flex items-center justify-between text-sm text-ink-2">
                  {["本地账号", "有效证书", "在线连接", "地址池"][i]}
                  <Unverified kind={i === 3 ? "待核实" : "未知"} />
                </div>
              </Link>
            </Card>
          ))}
        </div>
      )}
      <Card className="mt-5">
        <CardHeader title="服务概况" />
        <EmptyState
          title={state === "stale" ? "采集不可用，实际状态未知" : "暂无采集数据"}
          desc="OpenVPN 服务、监听端口与网络配置需现场核实。"
        />
      </Card>
    </>
  );
}
