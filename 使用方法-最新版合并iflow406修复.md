# CLIProxyAPI 使用方法（含 iFlow 406 + MiniMax M2.5/OpenCode 修复）

## 当前状态
- 路径：`/Users/wzy/projects/17-CLIProxyAPI-iflow`
- 基线版本：`v6.8.26`（发布版）
- 已合并本地补丁：PR `#1650`（iFlow 406、流式稳定性、auth 可用性相关修复）
- 已合并本地补丁：`d76419a`、`1e1c19d`（MiniMax M2.5 在 OpenCode 多 `system` message 下兼容修复）
- 当前分支：`iflow-pr1650-v6826`
- 服务监听地址：`http://0.0.0.0:10017`
- 局域网访问请使用：`http://你的局域网IP:10017`（例如 `http://192.168.1.20:10017`）

## 本地补丁包（升级可复用）
- Patch：`patches/iflow-minimax-m2.5-opencode-fix-20260224.patch`
- Bundle：`patches/iflow-minimax-m2.5-opencode-fix-20260224.bundle`
- 压缩包：`patches/iflow-minimax-m2.5-opencode-fix-20260224.tar.gz`

说明：后续升级到任意新版本时，只要重新应用这个补丁包，即可恢复 MiniMax M2.5/OpenCode 兼容修复。

## 启动修复版
```bash
cd "/Users/wzy/projects/17-CLIProxyAPI-iflow"
./cli-proxy-api -config "/Users/wzy/projects/17-CLIProxyAPI-iflow/config.pr1650.yaml"
```

## 停止进程（可选）
```bash
pkill -f "cli-proxy-api -config /Users/wzy/projects/17-CLIProxyAPI-iflow/config.pr1650.yaml"
```

## 为什么关了终端窗口服务也停了
- 你之前是前台运行：进程挂在终端会话上。
- 关闭终端窗口会触发会话结束，前台进程会一起退出。
- 解决方式是用 `launchd` 托管，让服务与终端解耦，并在退出后自动拉起。

## 已配置自动启动（launchd）
已安装用户级 LaunchAgent：
- `~/Library/LaunchAgents/com.wzy.cliproxy.iflow.plist`

对应项目内模板文件：
- `/Users/wzy/projects/17-CLIProxyAPI-iflow/com.wzy.cliproxy.iflow.plist`

常用管理命令：
```bash
# 查看状态
launchctl print "gui/$(id -u)/com.wzy.cliproxy.iflow"

# 重启服务
launchctl kickstart -k "gui/$(id -u)/com.wzy.cliproxy.iflow"

# 停止并卸载自启
launchctl bootout "gui/$(id -u)" "$HOME/Library/LaunchAgents/com.wzy.cliproxy.iflow.plist"

# 重新加载自启
launchctl bootstrap "gui/$(id -u)" "$HOME/Library/LaunchAgents/com.wzy.cliproxy.iflow.plist"
launchctl kickstart -k "gui/$(id -u)/com.wzy.cliproxy.iflow"
```

日志文件：
- `/Users/wzy/projects/17-CLIProxyAPI-iflow/logs/launchd.out.log`
- `/Users/wzy/projects/17-CLIProxyAPI-iflow/logs/launchd.err.log`

说明：
- 当前是**登录后自动启动**（LaunchAgent）。
- 如果你要**开机未登录也启动**，需改为 `/Library/LaunchDaemons`（需要 `sudo`）。

## 后续升级到最新版本，同时保留 406 + MiniMax M2.5 修复
每次官方发布新版本后，在该目录执行：

```bash
cd "/Users/wzy/projects/17-CLIProxyAPI-iflow"

# 1) 拉取最新 tag 和 PR 代码
git fetch --all --tags
git fetch origin pull/1650/head:pr-1650

# 2) 取最新发布 tag
LATEST_TAG=$(git tag --sort=-v:refname | head -n1)

# 3) 基于最新 tag 重建修复分支
git checkout -B "iflow-pr1650-${LATEST_TAG}" "${LATEST_TAG}"

# 4) 重新应用 PR #1650（当前为 3 个提交）
git cherry-pick pr-1650~2..pr-1650

# 5) 重新应用 MiniMax M2.5/OpenCode 兼容补丁
git am patches/iflow-minimax-m2.5-opencode-fix-20260224.patch

# 6) 测试 + 编译 + 运行
go test ./internal/runtime/executor ./sdk/cliproxy/auth
go build -o cli-proxy-api ./cmd/server
./cli-proxy-api -config "/Users/wzy/projects/17-CLIProxyAPI-iflow/config.pr1650.yaml"
```

## 说明
- 若后续官方已合并 PR #1650，第 4 步可能出现空提交或冲突，这是正常现象。
- 若后续官方已合并本次 MiniMax 修复，第 5 步可能提示补丁已应用或空补丁，可跳过。
- 如出现冲突，优先保留 iFlow 406/流式容错与 MiniMax M2.5 多 `system` message 合并逻辑，再执行测试与编译。
