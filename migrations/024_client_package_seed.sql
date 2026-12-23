-- 024: 内置客户端安装包播种。
-- 系统内置包（client-installers/ 首启播种）没有人类创建者，created_by 允许为
-- NULL；与 server_config_revisions.created_by 的可空模式一致。
-- 运营上传/外链仍由管理端写入真实创建者，不受影响。
ALTER TABLE client_packages ALTER COLUMN created_by DROP NOT NULL;
