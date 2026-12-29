<p align="center">
  <img src="docs/asterion-b2.png" width="112" alt="Asterion Bridge">
</p>

# Asterion Bridge

**Asterion Bridge 是 Alma 的独立插件。** 在 Mac 上安装后，你可以用 iPhone 上的 T3 Code 或 Orca 通过局域网与 Alma 对话。模型、会话和工具审批由 Mac 上的 Alma 管理。插件可单独安装、升级和停用，无需修改或重新编译 Alma。

[安装与配对指南](bridge/README.md) · [架构与消息流程](AGENT.md) · [插件源码](bridge/plugin/)

## 选择客户端

| 客户端 | 如何接入 |
| --- | --- |
| T3 Code · iPhone | 选择 Bridge 主机（24241）的 Asterion 项目，打开以「Alma ·」开头的聊天。新建聊天选 Asterion |
| Orca · iPhone | 选择 Bridge 主机（24242）的 Asterion 工作区，打开以「Alma ·」开头的聊天。新建聊天选 OpenCode 兼容入口 |
| 支持 ACP 的编辑器或工作台 | 将 Bridge 注册为本地 ACP v1 命令，通过标准输入输出连接，无需开启手机服务 |

两个手机服务可以同时运行。插件会按需启动各自的后台进程，无需打开 T3 Code 或 Orca 的桌面应用。手机与 Mac 直连，无需中继服务器。使用云端模型时，Alma 仍需访问模型服务商。

## 在手机上继续 Alma 对话

在 Alma 的「手机连接」侧栏勾选 **自动同步 Alma 对话**。在 T3 Code 或 Orca 的 Asterion 项目中，点击以「Alma ·」开头的对话就能续聊。两款 App 默认使用聊天界面。

插件约每两秒检查一次更新。另一端的回复完成后，插件会将新增文本追加到原聊天，首次导入大量会话可能需要更长时间。自动同步默认关闭。启用后，普通对话的标题和文本会保存到两个已启动服务的专用配置中，并对各自已配对的客户端可见。关闭同步或删除 Alma 原对话不会清除这些副本。详见[同步范围和限制](bridge/README.md#自动同步)。

## 在 Mac 上安装

**支持 Apple Silicon 和 macOS 15 或更高版本。** 使用预编译插件无需安装 Go、Swift、Node.js、T3 Code 或 Orca 桌面版。

**升级用户请先按[升级指南](bridge/README.md#首次启动与旧版迁移)卸载旧插件，保留配对目录。**

1. 从 [GitHub Releases](https://github.com/zkevindev/asterion/releases) 下载以 `-macos-arm64.zip` 结尾的插件包和同名 `.sha256` 文件。尚无正式包时可[从源码构建](bridge/README.md#构建和安装独立-alma-插件)，或从 [Actions 构建](https://github.com/zkevindev/asterion/actions/workflows/release.yml) 获取两者。GitHub 自动生成的源码包不包含可执行程序。
2. 在下载目录运行 `shasum -a 256 -c Asterion-Bridge-*.zip.sha256`，确认输出 OK 后解压插件 ZIP。在 Alma 插件管理页面选择本地安装，选中含 `manifest.json` 的 `asterion-bridge` 目录并启用。确认 Mac 上已配置聊天模型。
3. 打开已有对话，按 **⌘K** 搜索 **Asterion Bridge · 手机连接**，或点输入框工具栏的二维码图标。
4. 让 iPhone 和 Mac 接入同一可信局域网。启动对应服务，点「显示配对码」，在同名 App 内扫码。已配对的手机直接打开原来的主机即可。

首次启动需要联网。T3 Code 下载约 164 MB，Orca 和专用 Node.js 合计约 407 MB。侧栏显示下载进度，可取消并重新启动。已安装的同版本组件可离线复用。插件不会自动下载未启用的客户端。

[插件清单](bridge/plugin/manifest.json) 声明 Alma 版本要求为 `>=0.4.3186`。已在官方 Alma 0.4.3188 的隔离插件宿主中验证安装、启停和侧栏消息，在 Asterion 0.4.3186 上验证旧版迁移。T3 和 Orca 服务已单独通过本机启动测试。官方 Alma 已验证两端的手机收发。自动同步通过隔离环境中的双客户端测试，仍需真机反馈。

## 配对与权限

- **只为可信设备配对。已授权的手机可查看并继续 Alma 各工作区的普通对话。** T3 Code 使用 HTTP 配对地址。Orca 授权允许手机访问工作区和 Mac 终端。
- 配对数据保存在 `~/.asterion/mobile/`，独立于插件安装目录。从旧版迁移时保留这个目录即可沿用原有配对。
- 停用插件或退出 Alma 会关闭手机服务。下次加载插件时会恢复此前开启的服务。要取消自动启动，请在插件侧栏点「停止」。

## 通过 ACP 使用

只在 Mac 上使用编辑器或 Worktree Desk 时，可以[单独构建并注册 ACP 命令](bridge/README.md#独立-acp-模式)。Bridge 支持流式文本、取消生成和恢复已关联的会话。独立 ACP 默认只加载已映射的会话。附件、客户端工具审批和 MCP 配置转发暂未接入。


## 开发与发布

- [从源码构建](bridge/README.md#构建和安装独立-alma-插件) · [测试、签名与发布](docs/releasing.md)
- Bridge 源码采用 [MIT 许可证](LICENSE)。另行下载的组件遵循[各自的许可条款](THIRD_PARTY_NOTICES.md)。
