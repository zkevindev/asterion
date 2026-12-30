# Asterion Bridge 的职责与架构

[项目首页](README.md) · [Bridge 安装与配置](bridge/README.md)

## 项目定位

**Asterion 只做 Bridge。** 本仓库只维护一个可独立安装和卸载的 Alma 插件，负责把 T3 Code、Orca 等客户端的请求转给 Mac 上的 Alma，并把 Alma 的回复送回客户端。

- **Alma 管理原始会话。** 模型选择、账号、上下文、记忆、技能、工具执行与审批均由 Alma 负责。续聊必须沿用原对话 ID，切勿把历史文本拼进新提示词。
- **Bridge 负责连接和转换。** 插件负责局域网配对、协议转换、会话 ID 映射和可选的聊天同步。只保存连接所需配置与同步状态。客户端保留的文字副本不作为原始会话。
- **客户端负责交互。** T3 Code、Orca 以及独立 ACP 客户端展示会话和消息。新增客户端应复用同一套 Alma 接口与会话逻辑。兼容 Alma 原生协议的客户端可独立连接宿主。

## 开发约束

1. 保持独立插件架构。禁止把 Alma 源码、桌面应用或模型运行时并入这个仓库。无需修改 Alma、T3 Code 或 Orca 源码。
2. 使用 Alma 的本机接口和客户端提供的命令操作对话。客户端数据库仅用于只读核对会话映射。已有配对数据与设置要跨版本保留。
3. 自动复制由用户主动开启。所有会话读取、恢复、追加都要检查可见范围。不得把对话正文、设备凭据、配对码或本机配置提交到仓库、日志或发布包。
4. 在隔离环境验证会话续聊、重复同步、断开重连和协议升级。更换宿主或运行组件时，按[测试与发布说明](docs/releasing.md)核对兼容性。

## 整体架构

```mermaid
flowchart TB
    native["兼容的 Alma 官方 App"]
    t3["T3 Code · iPhone"]
    orca["Orca · iPhone"]
    subgraph mac["Mac"]
        direction TB
        editor["支持自定义 ACP 的编辑器"]
        host["支持自定义 ACP 的工作台"]
        bridge["Bridge · 仅协议适配和会话映射"]
        plugin["Alma 插件 · 输入框工具栏与侧栏"]
        plugin <-->|启停命令与状态| supervisor["Bridge · 手机服务管理"]
        supervisor -->|私有管道| qr["Mac 本机配对窗口"]
        supervisor --> t3host["T3 无界面服务 · 24241"]
        supervisor --> orcahost["Orca 无界面服务 · 24242"]
        t3host <-->|ACP v1| bridge
        orcahost <-->|原生 Chat · ACP| bridge
        supervisor -->|可选自动同步| mirror["同步任务 · 每个服务一个"]
        mirror -->|创建聊天或追加文本| t3host
        mirror -->|创建聊天或追加文本| orcahost
        mirror -->|检查已完成的对话| history
        bridge <-->|列表、选择与回放| history["Alma 会话目录"]
        history <-->|本机 HTTP| core
        supervisor -->|配对与连接摘要| status["侧栏与只读工具 mobile_status"]
        core["Alma · 原始会话和模型服务"]
        data["工作区、会话与记忆"]
        tools["模型、技能、工具与审批"]
        editor <-->|ACP v1 · stdio| bridge
        host <-->|ACP v1 · stdio| bridge
        bridge <-->|本机 HTTP / WebSocket| core
        core --- data
        core --- tools
    end
    native <-->|原生协议 · 局域网直连| core
    t3 <-->|局域网 · 限定会话权限| t3host
    orca <-->|局域网 · mobile| orcahost
```

每个 ACP 客户端可独立启动 Bridge。手机模式由 Alma 插件通过标准输入输出管理两个独立进程。插件按宿主提供的 `ALMA_PORT` 访问本机服务，按 Mac 登录用户的主目录查找 `~/.asterion/mobile/`，沿用原有配对。侧栏接收服务状态、同步状态、地址、连接摘要和错误信息。配对凭据通过私有管道直接送入本机窗口。

插件单独安装和升级，无需改动 Alma 源码、可执行文件或签名。完整包内置 Bridge。市场版由打包脚本生成，首次使用时经用户确认，从 GitHub Releases 下载固定版本，校验包与运行文件后缓存到插件全局存储。停用插件或退出宿主会关闭监听，重新启用后在运行组件可用时恢复此前开启的服务。同步上游后应复查命令注册、侧栏消息、本机模型接口、双服务启停和旧手机重连。

| 组件 | 职责 |
| --- | --- |
| [插件入口](bridge/plugin/main.mjs) | 注册命令、输入框按钮和侧栏，记录启动偏好，管理子进程 |
| [配对窗口](bridge/mac/Pairing.swift) | 在本机绘制二维码并定时关闭窗口 |
| [组件安装](bridge/components_darwin.go) | 按服务从官方站点下载，检查长度和 SHA-256，在临时目录验证后切换版本。缓存位于 `~/.asterion/components/` |
| [移动协议适配](bridge/adapters.go) | 配置专用工作区和提供方，校验配对地址、类型及权限 |
| [自动同步](bridge/mirror_darwin.go) | 自动同步由用户开启。客户端的本地 SQLite 投影只读，按原生会话 ID 找到 ACP 绑定。使用各自的 CLI 建立或更新聊天，不直接写数据库 |
| [增量回放](bridge/mirror.go) | 根据当前可见列表解析引用，检查绑定，读取最近消息游标后的文字。同步指令不经过模型 |
| [统一会话](bridge/history.go) | 读取可见的普通 Alma 对话，翻页回放，续聊使用原 ID，其他端更新按需读取 |
| [Orca Chat](bridge/orca_chat_darwin.go) | 通过专用运行实例的本地设置接口指定 ACP 命令及默认聊天界面 |
| [配对摘要](bridge/presence_darwin.go) | 汇总授权、最近活动和 TCP 连接。侧栏与只读工具不接收密钥或手机标识 |
| [进程管理](bridge/mobile.go) | 选择私有 IPv4 地址、隔离配置、管理子进程和监听生命周期 |
| 原生客户端 | 通过 Alma 的配对码连接 Mac，独立于 ACP 路径 |
| ACP 客户端 | 启动本地进程，提供工作目录，展示回复。若有配套手机 App，负责设备配对和连接授权 |
| [Bridge 的 ACP 接口](bridge/main.go) | 通过标准输入输出交换逐行 JSON-RPC 消息，管理会话映射、历史回放和取消请求 |
| [Bridge 的后端接口](bridge/backend.go) | 通过回环地址访问 Alma，创建工作区和对话，筛选当前会话的文本事件 |
| [Alma Mac 端](https://github.com/zkevindev/alma/tree/dev) | 选择并调用模型，保存对话，执行工具并处理审批 |

## 一次对话的消息流程

```mermaid
sequenceDiagram
    participant C as ACP 客户端
    participant B as Asterion Bridge
    participant A as Alma 本机服务
    C->>B: initialize
    B-->>C: 协议版本与支持的能力
    C->>B: session/new（工作目录）
    B-->>C: ACP 会话 ID
    Note over C,B: 此时尚未创建 Alma 对话
    C->>B: session/prompt（文本）
    alt 选择历史
        B->>A: GET /api/threads?fields=list
        B-->>C: 可见对话标题与编号
        C->>B: 打开编号
        B->>A: 校验可见性，读取原对话
        B-->>C: 回放用户和助手文本
        C->>B: 发送续聊消息
    else 首次发送普通消息
        B->>A: 查找或创建工作区，创建对话
        A-->>B: 对话 ID
        B->>B: 保存会话 ID、对话 ID 和工作目录
    end
    B->>A: generate_response
    loop 接收当前对话的文本
        A-->>B: WebSocket 消息事件
        B-->>C: session/update
    end
    alt 正常完成
        A-->>B: 生成结束
        B->>A: 读取最终消息，核对文本
        B-->>C: end_turn
    else 生成中取消
        C->>B: session/cancel
        B->>A: stop_generation
        B-->>C: cancelled
    end
```

- **恢复会话**。在同一工作目录使用已映射的会话 ID。`session/load` 回放文本，`session/resume` 恢复关联并跳过回放。手机还可以通过 `session/list` 按目录导入可见的 Alma 对话。选取编号时使用上次展示的 ID 快照，读取和写入前再检查权限。
- **本机边界**。模型接口只访问 `127.0.0.1`，独立 ACP 命令默认端口为 `23461`，连接官方 Alma 时应显式传入实际端口，例如 `--port 23001`。手机仅连接各自的协议端口。独立配置目录不构成 macOS 安全沙箱。云端模型的请求仍由 Alma 发往模型服务商。
- **能力边界**。当前支持文本输入、流式文本输出和取消。工具审批留在 Mac，附件和客户端 MCP 配置暂不转发。

## 同步行为与故障处理

自动同步按服务独立运行。任务约每两秒读取一次普通会话目录，跳过生成中的对话。T3 使用提供方线程的 ACP ID，Orca 使用主工作区 ID 和原生聊天绑定。两个工作区可能共用同一路径，禁止只按路径选择 Orca 工作区。

新对话通过客户端命令创建。已绑定的聊天只追加游标之后的文本。客户端会显示本地同步标记，插件拦截标记并核对当前可见列表。修改、撤回和删除不向另一端传播。首次展示最近 6000 个字符，较早内容可手动回放。

同步连续失败时，先检查服务状态、运行组件版本及只读映射查询。禁止通过清空配对目录或直接修改客户端数据库来恢复同步。

## 增加客户端时的原则

1. 先验证客户端允许启动本地命令，能通过 stdio 使用 ACP v1 并提供绝对工作目录。支持标准协议时，优先增加配置示例。
2. 独立手机协议需要增加配对校验、进程启动和消息映射。通用会话逻辑不依赖某个产品的名称、配置目录或手机协议。
3. 在可信的空目录中测试新建、流式回复、取消和恢复。桌面与手机分开验证，并在文档中注明已测试的范围。
