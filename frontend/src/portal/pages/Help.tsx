import { PageHeader } from "../../ds/primitives";
import { useSystemSettings } from "../../state/systemSettings";
import HelpContent from "../HelpContent";

export default function Help() {
  const settings = useSystemSettings();
  return (
    <>
      <PageHeader
        title="客户端与帮助"
        desc="管理员发布的客户端安装包与外部链接、使用教程和常见问题。"
      />
      <HelpContent certLimit={settings.certificate_limit_per_user} />
    </>
  );
}
