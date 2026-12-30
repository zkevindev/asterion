<p align="center"><img src="docs/asterion-b2.png" width="112" alt="Asterion Bridge"></p>

# Asterion Bridge

在 iPhone 上用 **T3 Code 或 Orca** 继续 Mac 上的 Alma 对话。Asterion 是独立的 Alma 插件，只负责连接、协议转换和会话同步。模型、记忆、工具和审批都由 Alma 管理。

[产品演示](https://zkevindev.github.io/asterion/) · [介绍短片](https://zkevindev.github.io/asterion/#film) · [图文安装教程](https://zkevindev.github.io/asterion/guide.html) · [安装与排障](bridge/README.md) · [架构与开发约束](AGENT.md) · [测试与发布](docs/releasing.md)

## 在 Mac 上安装

需要 Apple Silicon、macOS 15 或更高版本，以及已配置模型的 Alma 0.4.3186 或更高版本。无需修改 Alma 或安装 T3 Code、Orca 的桌面应用。

**插件市场（待收录）**。上架后，在 Alma 的「设置 → 插件 → 插件市场」搜索 **Asterion Bridge**，安装并启用。打开「手机连接」，在 T3 Code 或 Orca 下点「下载并启动」。插件会从 GitHub Releases 下载并校验匹配版本的 Bridge，无需安装编译工具。两个服务共用同一份 Bridge。

**v1.2.0 未使用 Apple Developer ID 签名，也未经过 Apple 公证。** macOS Gatekeeper 可能阻止运行。如遇拦截，请保留系统安全设置，改用下方的源码构建方式。

**本地构建**。可[下载源码](https://github.com/zkevindev/asterion/archive/refs/heads/main.zip)并解压。准备 Go 1.23+、Swift 编译器和 Node.js 24+ 后，从项目根目录运行以下命令。

```sh
bridge/mac/build.sh
```

在 Alma 的插件管理中选择本地安装，选中命令最后一行输出的 `asterion-bridge` 目录并启用。已有旧版本时，先看[升级与配对保留](bridge/README.md#首次启动与旧版迁移)。

如果 [Releases](https://github.com/zkevindev/asterion/releases) 已提供预编译包，可下载 `-macos-arm64.zip` 和同名 `.sha256` 文件。将两份文件放入同一个空目录，运行 `shasum -a 256 -c Asterion-Bridge-*.zip.sha256`，确认显示 OK 后解压安装。GitHub 自动生成的源码压缩包不含可执行文件。

## 连接手机

1. 将 Mac 和 iPhone 连入同一可信局域网。打开 Alma 对话，按 **⌘K** 搜索 **Asterion Bridge · 手机连接**，或点输入框工具栏的二维码图标。
2. 启动所需服务，点「显示配对码」，用对应 App 扫码。已配对的手机直接打开原主机。两个服务可以同时运行。
3. 若想直接点击历史对话续聊，在插件侧栏勾选 **自动同步 Alma 对话**。回到手机的 Asterion 项目，打开以「Alma ·」开头的聊天。

| 手机客户端 | 主机端口 | 新建聊天时选择 | 首次下载 |
| --- | --- | --- | --- |
| T3 Code | 24241 | Asterion 项目 → Asterion 提供方 | 约 164 MB |
| Orca | 24242 | Asterion 主工作区 → OpenCode → Chat | 约 407 MB |

Orca 的 OpenCode 入口仅在插件专用配置中指向 Bridge。其他主机、Worktree Desk 和桌面 Orca 使用各自的配置。

## 同步与隐私

- **只配对可信设备。** 已授权手机可以查看不同工作区的普通 Alma 对话。T3 使用 HTTP 配对，Orca 手机权限还包括工作区和 Mac 终端。局域网直连无需中继，使用云端模型时 Alma 仍会访问模型服务。
- 自动同步默认关闭。开启后，标题和聊天文本会复制到已启动的服务。发送端可看流式回复，另一端约每两秒检查一次，在回复完成后追加文本。首次同步大量会话需要时间。
- 已归档、隐身和子对话不参与自动同步。关闭同步、删除或隐藏原对话不会清理已有副本。也可使用[手动查看](bridge/README.md#手动查看与续聊)。
- 停用插件或退出 Alma 会关闭监听。插件会记住开启的服务。配对信息保存在 `~/.asterion/mobile/`，请勿上传该目录。

## 其他接入方式

编辑器或工作台支持自定义 ACP v1 命令时，可使用[独立 ACP 模式](bridge/README.md#独立-acp-模式)，无需启动手机服务。默认只恢复已关联的会话。附件、客户端工具审批和 MCP 配置转发暂未接入。

Bridge 源码采用 [MIT 许可证](LICENSE)。各运行组件按需从发布方下载，适用[各自的许可条款](THIRD_PARTY_NOTICES.md)。本项目独立维护。
