# client-packages 客户端安装包目录

本目录是客户端安装包的**单一存放目录**：内置官方安装包（部署人员提供）与用户在
「系统管理 → 客户端安装包」界面上传的包（UUID 文件名）共存于同一目录。容器将该目录
读写绑定挂载到 `/var/lib/tunneldeck/client-packages`。

API 首次启动（`client_packages` 表为空）时读取本目录的 `seed.json` 播种为「已发布」
状态；**播种只写数据库，不检查、不拷贝、不哈希安装包文件**。用户在门户「客户端与帮助」
即可下载。

## 目录内容

- `seed.json`：播种描述文件。每条记录映射一个安装包文件或外链到 `client_packages`
  元数据；`source_url` 仅作溯源，不入库。
- `*.msi` / `*.pkg` 等安装包二进制：**不入库**（已在 `.gitignore` 忽略，部署打包与
  Docker 构建上下文均不携带）。部署时由部署人员另行提供下载包放入本目录（保持原名，
  与 `seed.json` 的 `file` 字段一致）；本地开发机保留文件即可。

## seed.json 字段

| 字段 | 必填 | 说明 |
|---|---|---|
| `kind` | 是 | `package`（文件）或 `link`（外链） |
| `platform` | 是 | 平台名，与门户/管理端展示一致（Windows / macOS / Android / iOS…） |
| `name` | 是 | 客户端名称 |
| `version` | 是 | 客户端版本号（官方版本号，如 `3.9.1.5153`；外链类可填商店标识，如 `Google Play`） |
| `file` | package 必填 | 相对本目录的文件名，不得包含路径穿越；播种不校验其存在性 |
| `external_url` | link 必填 | 必须为 `https://` |
| `description` | 否 | 说明文字 |
| `source_url` | 否 | 下载来源，仅溯源 |

## 官网来源（本次初始化）

- Windows x64：`https://openvpn.net/downloads/openvpn-connect-v3-windows.msi`
- Windows x86：`https://openvpn.net/downloads/openvpn-connect-v3-windows-x86.msi`
- macOS x86_64：`https://openvpn.net/downloads/openvpn-connect-v3-macos-x86_64.pkg`
- macOS arm64：`https://openvpn.net/downloads/openvpn-connect-v3-macos-arm64.pkg`
- Android：官方仅 Google Play 分发 → `https://play.google.com/store/apps/details?id=net.openvpn.openvpn`
- iOS：官方仅 App Store 分发 → `https://apps.apple.com/us/app/openvpn-connect/id590379981`

## 运营维护

- 日常更新在「系统管理 → 客户端安装包」界面完成：上传安装包（草稿）→ 发布；
  添加外链（HTTPS）；撤回下架。更新已有包 = 撤回旧版 + 上传新版。
- 发布新的内置包（更换官方版本）：替换本目录文件、更新 `seed.json` 的 version/file。
  **注意**：播种仅在 `client_packages` 表为空时发生一次，已有部署不会自动替换旧内置包；
  需要清库或运营手动上传新版。
- 已播种/已上传的包可在「系统管理 → 客户端安装包」详情中编辑名称、版本与说明
  （外链还可修改地址）；版本号会直接影响门户展示与下载文件名（名称-版本+扩展名）。

## 部署与文件分发

- 安装包二进制不入库：`.gitignore` 忽略本目录 `*.msi`/`*.pkg` 等二进制，部署打包脚本
  与 `.dockerignore` 也会跳过它们（只同步/携带 `seed.json`/`README.md`）。
- 部署人员从发布渠道另行获取安装包文件，放入部署目录的 `client-packages/`（保持原名）。
  该目录被容器读写绑定挂载为 `/var/lib/tunneldeck/client-packages`，与用户上传的包同目录。
- 播种不检查文件存在性：文件后补不影响播种结果，只影响下载（文件缺失时下载返回 404）。
- 内置包的 SHA-256 为空（播种不哈希文件），管理端与门户显示 `—`；上传的包仍会计算 SHA-256。
