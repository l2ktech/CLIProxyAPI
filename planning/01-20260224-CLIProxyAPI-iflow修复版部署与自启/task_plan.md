# CLIProxyAPI iflow修复版部署与自启

## 目标
在最新发布版 `v6.8.26` 上应用未合并的 PR `#1650`（iflow 406 修复）与 MiniMax M2.5/OpenCode 兼容修复，并实现局域网可访问、登录后自动启动与升级可复用补丁沉淀。

## 查重记录
- 检索时间：2026-02-24
- 检索范围：`planning/`、`planning/done/` 下的 `task_plan.md`、`findings.md`、`progress.md`
- Top3 候选：
  1. 无
  2. 无
  3. 无
- 最高相似度：0%
- 决策：无可复用任务，创建新 planning 目录。

## 阶段清单

### [x] 阶段1：版本与修复确认
- [x] 确认最新发布版本为 `v6.8.26`
- [x] 定位未合并 PR `#1650`
- [x] 基于 `v6.8.26` 创建修复分支并应用 PR 提交

### [x] 阶段2：编译运行与访问配置
- [x] 运行关键测试并编译成功
- [x] 配置监听地址为 `0.0.0.0:10017`
- [x] 启动并验证服务端口监听

### [x] 阶段3：自动启动与文档沉淀
- [x] 配置 `launchd`（LaunchAgent）
- [x] 验证服务状态与日志输出
- [x] 更新中文使用文档

### [x] 阶段4：MiniMax M2.5 与 OpenCode 兼容修复
- [x] 复现并定位 `Model not support` 触发条件（多 `system` message）
- [x] 实现 `minimax-m2.5` 多 `system` message 合并转发逻辑
- [x] 验证 OpenCode 典型请求（stream + tools）恢复 `200`
- [x] 生成并保留升级补丁包（patch + bundle + tar.gz）
- [x] 更新 README、SDK 文档与本地使用文档

### [ ] 阶段5：后续版本滚动升级
- [ ] 新版本发布后执行：`fetch + latest tag + cherry-pick`
- [ ] 若 PR 已被官方合并，切换为仅跟随官方版本

## 错误日志
- [2026-02-24] 前台运行进程随终端窗口关闭而退出 -> 改为 `launchd` 托管（`RunAtLoad` + `KeepAlive`）
- [2026-02-24] `38000` 端口与现有进程冲突 -> 切换修复版端口到 `10017`
- [2026-02-24] `minimax-m2.5` 在 OpenCode 请求下返回 `Model not support` -> 仅对 `minimax-m2.5` 合并多 `system` message 后转发

## 进度
- 当前：修复已固化，文档与补丁包已可复用
- 下一步：后续升级时复用 `patches/iflow-minimax-m2.5-opencode-fix-20260224.patch`
