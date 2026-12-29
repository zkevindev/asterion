# Asterion Bridge 测试与发布

构建目标是 Apple Silicon 和 macOS 15+。插件版本以 [manifest.json](../bridge/plugin/manifest.json) 为准。完整流程见 [GitHub Actions](../.github/workflows/release.yml)。

## 测试构建

有写入权限的维护者在 Actions → Asterion Bridge → Run workflow 选择 main。手动运行只上传保留 14 天的构建产物，跳过签名、公证和 Release。下载并解压 Actions 外层压缩包，得到插件 ZIP 和 SHA-256 文件。测试包没有 Developer ID 签名或 Apple 公证，可能被 Gatekeeper 拦截。遇到提示请使用本机源码构建，保留系统安全设置。

本地运行 `bridge/mac/package.sh`。要额外验证官方组件，可在 bridge 目录运行以下命令。首次测试约下载 571 MB。使用单独的临时配置和本机回环端口，不需要用户配对或模型调用。

```sh
plugin=$(mac/build.sh | tail -1)
BRIDGE_TEST_DOWNLOAD=1 BRIDGE_TEST_EXE="$plugin/runtime/asterion-bridge" \
  go test -v -count=1 -timeout 20m -run '^TestOfficialArchives$' .
```

已有本地缓存时，可用模拟 Alma 在临时工作区验证 T3 和 Orca 原生聊天。测试包括默认聊天入口、历史回放、自动创建、增量追加和原会话续聊。

```sh
BRIDGE_TEST_EXE="$plugin/runtime/asterion-bridge" BRIDGE_TEST_COMPONENTS="$HOME/.asterion/components" \
  go test -v -count=1 -timeout 3m -run '^TestMobileHistoryIntegration$' .
```

升级组件时，使用发布方公布的摘要核对版本和大小。同步更新下载表、提取路径、面板提示和第三方声明。测试首次下载、取消、校验失败、缓存复用、两个客户端同时使用和旧设备重连。对外发布前，在官方 Alma 上验证安装、启停和 iPhone 收发消息。

## 版本标签

1. 在 GitHub Actions secrets 中配置 Developer ID Application 证书及私钥导出的 P12（`APPLE_CERT_P12_BASE64`）、密码（`APPLE_CERT_PASSWORD`）、App Store Connect 团队 API 密钥（`APPLE_KEY_P8_BASE64`）、`APPLE_KEY_ID` 和 `APPLE_ISSUER_ID`。两份文件均使用单行 Base64。不要将这些材料提交到 Git。
2. 保护发布标签的创建权限。审核源码、第三方声明及版本号后再推送匹配清单的 `vX.Y.Z` 或 `vX.Y.Z-rc.N` 标签。普通分支推送不触发发布。
3. 标签构建在 macOS 上运行测试、签名两个可执行文件、检查 ZIP 清单并提交公证。未配置密钥、版本不符或公证未获接受时会停止。独立发布任务校验 SHA-256 后上传 ZIP 和校验文件，候选标签标记为预发布。工作流不会改变仓库可见性。

## 发布检查

- 先在干净的克隆中运行打包脚本，核对插件清单、版本和 ZIP 内文件。不要提交 `dist/`、组件缓存、聊天、配对数据或签名材料。
- 分别用 T3 Code 和 Orca 扫码。在 Mac 新建普通聊天，手机点开续聊。验证原会话收到消息、另一端追加回复、重启后没有重复创建，隐身会话不会出现。
- 确认测试包和签名发布包的文案与实际情况相符。没有签名材料时只做测试构建，不能把它标成已公证版本。

## 产品页

GitHub Pages 使用 `main` 的 `/docs` 目录。产品介绍位于 [index.html](index.html)，不依赖外部脚本。更新客户端入口、支持版本或同步范围时，一并核对[项目首页](../README.md)、[安装指南](../bridge/README.md)、[架构说明](../AGENT.md)和[第三方声明](../THIRD_PARTY_NOTICES.md)。
