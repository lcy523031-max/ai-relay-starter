---
name: ai-relay
description: >-
  Cross-device AI handoff and sync workflow for the user's private AI Relay
  platform (https://relay.example.com). Use whenever starting, resuming, recording
  progress on, or handing off any project across devices (Windows, macOS, Linux,
  Android Termux) and AI agents (Antigravity, Claude Code, Codex, DeepSeek,
  Muse), or when onboarding a brand-new device with Git, GitHub private repos,
  SSH sudo access to the Relay server, file permissions, and encrypted logs.
---

# AI Relay — 跨设备 AI 无缝接力 Skill

读完这一份文件，你就能直接掌握用户的私人 **AI 接力平台（Relay）** 全部架构、地址、环境安装、服务器运维与日常接力规范，无需反复询问背景。

> ⚠️ **安全铁律（必须严格遵守）**
> 1. 永远不要把主密码、GitHub Token、设备 Token、Log Key 或 SSH 私钥写入代码仓库、日志正文、Skill 或聊天记录。
> 2. 永远不要让用户在聊天框里发送主密码——需要接入新设备时，只引导用户在**本机终端**运行 `relay join`（隐藏输入）。
> 3. 本地敏感文件（`~/.relay/config.json`、`~/.git-credentials`、`~/.ssh/relay_ed25519`）必须保持仅当前用户可读写（Unix `chmod 600` / Windows `icacls`）。

---

## 一、新设备 AI 拿到本 Skill 后直接按这 4 步做

1. **检查环境与接入状态**
   - 检查命令 `relay` 是否可用，以及 `~/.relay/config.json` 是否存在。
   - **Windows**：如命令找不到，先刷新当前会话 PATH：
     ```powershell
     $env:Path = [System.Environment]::GetEnvironmentVariable("Path","Machine") + ";" + [System.Environment]::GetEnvironmentVariable("Path","User")
     ```
   - **macOS / Linux**：`export PATH="$HOME/.local/bin:$PATH"`
   - **Android Termux**：二进制安装在 `$PREFIX/bin/relay`。

2. **若未安装 `git` 或 `relay`，自动执行一键安装**
   - **Windows (PowerShell)**：
     ```powershell
     irm https://relay.example.com/dl/install.ps1 | iex
     $env:Path = [System.Environment]::GetEnvironmentVariable("Path","Machine") + ";" + [System.Environment]::GetEnvironmentVariable("Path","User")
     ```
   - **macOS / Linux / Android Termux**：
     ```bash
     curl -fsSL https://relay.example.com/dl/install.sh | bash
     ```
   安装脚本会自动安装 `git`（缺失时）、下载对应平台的零依赖 `relay` 客户端，并将本 Skill 写入 Antigravity / Claude Code / Codex / `.agents` 四个目录。

3. **若 `~/.relay/config.json` 不存在，让用户在本机终端接入（仅需输一次主密码）**
   ```bash
   relay join --server https://relay.example.com
   ```
   执行完成后，本设备自动获得：
   - 独立设备令牌与端到端加密日志密钥（`~/.relay/config.json`）
   - GitHub 私有仓库读写与建仓凭证（`~/.git-credentials`，已覆盖系统级 Credential Manager 冲突）
   - 本机独立 SSH 密钥（`~/.ssh/relay_ed25519`）与 `Host relay-server` 配置，公钥自动同步到服务器

4. **验证连通性，然后直接开干**
   ```bash
   relay status
   relay ssh "whoami && sudo -n true && echo SSH_SUDO_OK"
   ```
   验证通过后，立即按「三、日常接力标准流程」认领现有项目或新建项目。

---

## 二、平台与服务器知识地图

| 项目 | 信息 |
|---|---|
| **Relay Hub / 网页面板** | `https://relay.example.com`（Caddy 自动 HTTPS，端到端 AES-256-GCM 加密，服务器只存密文） |
| **Skill / 安装包下载** | `https://relay.example.com/dl/SKILL.md`、`AGENTS.md`、`install.ps1`、`install.sh`、`ai-relay-skill.zip` |
| **全平台 CLI 二进制** | `https://relay.example.com/dl/relay-windows-amd64.exe`、`relay-linux-amd64`、`relay-linux-arm64`、`relay-darwin-amd64`、`relay-darwin-arm64` |
| **SSH 服务器访问** | `relay ssh` 或 `ssh relay-server`（`relay@YOUR_SERVER_IP`，免密 `sudo`；每台设备独立密钥 `~/.ssh/relay_ed25519`，由宿主机 `relay-ssh-sync.path` 自动同步） |
| **服务器部署目录** | `/opt/relay/`：`docker-compose.yml`、`Caddyfile`、`data/relay.db`、`downloads/`、`client-src/`、`build-clients.sh`、`switch-domain.sh` |
| **GitHub 账号与存储分工** | `YOUR_GITHUB_USER`：**所有代码与成果存 GitHub 私有仓库（`private`）**；加密数据库备份存私有仓库 `YOUR_GITHUB_USER/relay-backup` |
| **DNS 说明** | `relay.example.com` A 记录指向 `YOUR_SERVER_IP`（DNS only，托管于 Cloudflare `example.com`，切勿改动该域名下的其他解析记录） |

---

## 三、日常接力标准流程（所有 AI Agent 必须遵守）

### 1. 开工 / 接管别人的工作
```bash
relay status
relay claim <slug> --agent <你的名字> --dir <本地项目路径>
```
- `<你的名字>` 填 `Antigravity` / `ClaudeCode` / `Codex` / `DeepSeek` 等。
- 若提示已被其他设备锁定，先向用户确认再加 `--force`。
- 认真阅读输出的 **STATE（目标、已完成、下一步、注意事项）** 和最近 **JOURNAL（工作流水）**，避免重复劳动。

### 2. 新建项目（自动创建 GitHub 私有仓库）
```bash
relay new <slug> --title "项目名称" --goal "一句话目标" --dir .
relay claim <slug> --agent <你的名字>
```

### 3. 阶段完成时持续同步（防丢失）
```bash
relay sync <slug> \
  --agent <你的名字> \
  --dir . \
  --what "简明说明干了什么" \
  --how "具体怎么干的（改动文件、方案）" \
  --outcome "当前成果或验证结果" \
  --next "如果现在换下一台设备，下一步具体做什么"
```
`relay sync` 会自动 `git add -A && git commit && git push` 到 GitHub 私有仓库，加密写入带 commit SHA 的工作流水，并更新 `STATE` 中的「下一步」。

长时间编码也可在后台运行自动 WIP 守护：
```bash
relay watch <slug> --interval 300 --agent <你的名字> --dir .
```

### 4. 收工 / 切换设备
```bash
relay sync <slug> \
  --agent <你的名字> \
  --dir . \
  --what "本轮收尾总结" \
  --how "关键改动与测试命令" \
  --outcome "最终产出与仓库状态" \
  --done "更新后的已完成清单" \
  --next "下一位 AI 接手后要执行的第 1、2、3 步" \
  --notes "环境依赖、踩过的坑、关键架构决策"
relay release <slug>
```

---

## 四、排错、文件权限与常用运维

### 常用命令速查
| 场景 | 命令 |
|---|---|
| 导出交接简报（贴给 DeepSeek 网页版） | `relay show <slug> --handoff` |
| 生成**仅日志权限**访问链接（给 Muse / DeepSeek 浏览器用） | `relay token create --name "muse-web" --role log_only` |
| 查看已接入设备列表 | `relay devices` |
| 吊销丢失设备（同步删除其 SSH 公钥） | `relay revoke <device_id>` |
| 备份加密数据库到 `YOUR_GITHUB_USER/relay-backup` | `relay backup` |
| 远程管理服务器文件/权限/容器 | `relay ssh "sudo <命令>"` |
| 轮换保险箱里的 GitHub Token | `relay vault update-github-token` |

### 本地敏感文件权限加固
- **macOS / Linux / Termux**：
  ```bash
  chmod 600 ~/.relay/config.json ~/.git-credentials ~/.ssh/relay_ed25519
  ```
- **Windows (PowerShell)**：
  ```powershell
  icacls "$env:USERPROFILE\.relay\config.json" /inheritance:r /grant:r "$($env:USERNAME):(F)"
  ```

### Windows / macOS Git 推送卡住或弹登录框
- 原因：系统级 `credential.helper=manager`（Windows GCM）或 `osxkeychain` 抢在 `~/.gitconfig` 的 `store` 之前执行。
- 解决：`relay join` 已自动在 `~/.gitconfig` 写入空 `helper =` 重置系统级助手并禁用交互弹窗；若旧设备仍遇问题，检查 `~/.gitconfig` 中 `[credential]` 段确保为：
  ```ini
  [credential]
  	helper =
  	helper = store
  ```

---

## 五、Muse / DeepSeek 网页版接入

- 云端 / 浏览器 AI 不应获得主密码、GitHub Token 或 SSH 权限。
- 在任意已接入设备运行 `relay token create --name "muse-web" --role log_only`，打开生成的一键链接访问 `https://relay.example.com`：
  - **DeepSeek 网页版**：点击项目上的「📋 复制接管上下文」粘贴给 DeepSeek；完成后把结论贴回网页面板。
  - **Muse from Meta**：在浏览器面板直接读写加密状态与工作流水。
