# 进度日志

## 会话 2026-02-24
### 完成
- [x] 创建目录 `/Users/wzy/projects/17-CLIProxyAPI-iflow`
- [x] 拉取 `CLIProxyAPI` 源码并确认基线 `v6.8.26`
- [x] 定位并应用未合并 PR `#1650`（iflow 406 修复）
- [x] 执行关键测试并编译产物 `cli-proxy-api`
- [x] 配置服务监听 `0.0.0.0:10017`，支持局域网访问
- [x] 配置 `launchd` 自动启动（登录后自启 + 异常自动拉起）
- [x] 编写中文使用文档 `使用方法-最新版合并iflow406修复.md`
- [x] 定位 `minimax-m2.5` 在 OpenCode 场景下 `Model not support` 根因（多 `system` message）
- [x] 提交修复 `d76419a`、`1e1c19d` 并验证 OpenCode 典型请求恢复 `200`
- [x] 生成升级复用补丁：`patches/iflow-minimax-m2.5-opencode-fix-20260224.patch`
- [x] 生成升级复用 bundle：`patches/iflow-minimax-m2.5-opencode-fix-20260224.bundle`
- [x] 更新 README、README_CN、SDK 文档与使用文档，固化修复说明

### 问题
- **问题**：关闭终端窗口后服务退出。
- **解决**：改为 `launchd` 托管，使用 `RunAtLoad` 与 `KeepAlive`。

- **问题**：默认端口 `38000` 已被现有服务占用。
- **解决**：修复版实例改用 `10017`。

- **问题**：`minimax-m2.5` 在 OpenCode 常见请求下返回 `Model not support`。
- **解决**：仅对 `minimax-m2.5` 合并多 `system` message 后转发，保持其他模型行为不变。

### 当前状态
- 修复版服务可用，MiniMax M2.5/OpenCode 兼容修复已验证并完成文档沉淀，可在后续升级中直接复用补丁包。
