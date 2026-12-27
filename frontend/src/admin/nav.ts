import {
  Activity,
  Bell,
  Inbox,
  LayoutDashboard,
  MonitorSmartphone,
  Globe,
  Network,
  Settings,
  SlidersHorizontal,
  Users,
  Wrench,
  type LucideIcon,
} from "lucide-react";

export type NavItem = { path: string; label: string; icon: LucideIcon; group: string };

export const adminNav: NavItem[] = [
  {
    path: "/admin/dashboard",
    label: "工作台",
    icon: LayoutDashboard,
    group: "概览",
  },
  {
    path: "/admin/users",
    label: "用户管理",
    icon: Users,
    group: "账号与接入",
  },
  {
    path: "/admin/certificates",
    label: "证书管理",
    icon: MonitorSmartphone,
    group: "账号与接入",
  },
  {
    path: "/admin/connections",
    label: "VPN 连接",
    icon: Activity,
    group: "账号与接入",
  },
  {
    path: "/admin/service",
    label: "服务配置",
    icon: SlidersHorizontal,
    group: "网络与服务",
  },
  {
    path: "/admin/network",
    label: "网络管理",
    icon: Network,
    group: "网络与服务",
  },
  {
    path: "/admin/client-endpoint",
    label: "客户端接入",
    icon: Globe,
    group: "网络与服务",
  },
  {
    path: "/admin/notifications",
    label: "通知中心",
    icon: Inbox,
    group: "运维",
  },
  {
    path: "/admin/alerts",
    label: "告警中心",
    icon: Bell,
    group: "运维",
  },
  {
    path: "/admin/ops",
    label: "运维管理",
    icon: Wrench,
    group: "运维",
  },
  {
    path: "/admin/system",
    label: "系统管理",
    icon: Settings,
    group: "运维",
  },
];
