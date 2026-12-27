import { Monitor, Moon, Sun } from "lucide-react";
import { useTheme, type ThemePref } from "../state/theme";
import { IconButton } from "../ds/primitives";

const icon: Record<ThemePref, typeof Monitor> = {
  system: Monitor,
  light: Sun,
  dark: Moon,
};

const label: Record<ThemePref, string> = {
  system: "主题：跟随系统（点击切换）",
  light: "主题：浅色（点击切换）",
  dark: "主题：深色（点击切换）",
};

export default function ThemeToggle() {
  const { theme, cycle } = useTheme();
  const Icon = icon[theme];
  return (
    <IconButton label={label[theme]} onClick={cycle}>
      <Icon className="size-4" />
    </IconButton>
  );
}
