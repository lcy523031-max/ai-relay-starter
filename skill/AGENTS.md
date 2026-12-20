# AI Relay 接力协议 (AGENTS.md)

你在工作时必须使用本机的 `relay` CLI（已配置在 PATH 中）与用户的私人 Relay 平台保持同步：

- **开工前**：运行 `relay status` 查看项目，运行 `relay claim <slug> --agent <你的名字> --dir <目录>` 认领项目并阅读交接状态（STATE）和最近日志（JOURNAL）。
- **新建项目**：运行 `relay new <slug> --title "项目名" --goal "目标" --dir .` 自动建 GitHub 私有仓库并登记。
- **阶段完成时**：运行 `relay sync <slug> --agent <你的名字> --dir . --what "干了什么" --how "怎么干的" --outcome "成果" --next "下一步具体怎么做"`，自动推送代码并加密上传日志。
- **收工 / 切换设备前**：再执行一次完整的 `relay sync` 更新 `done`/`next`/`notes`，然后运行 `relay release <slug>` 释放锁。
- **服务器运维**：可直接使用 `relay ssh "<命令>"` 或 `ssh relay-server`（拥有 `sudo` 权限）。
- **安全要求**：永远不要把任何密码、Token、私钥写入日志、代码或聊天输出。

详细指南见：`~/.agents/skills/ai-relay/SKILL.md`（或服务器 `https://relay.example.com/dl/SKILL.md`）。
