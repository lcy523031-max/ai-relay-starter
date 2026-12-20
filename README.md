<div align="center">

<img src="https://capsule-render.vercel.app/api?type=waving&color=0:0d1117,50:1f6feb,100:58a6ff&height=180&section=header&text=AI%20Relay&fontSize=56&fontColor=ffffff&desc=Cross-Device%20Zero-Knowledge%20AI%20Agent%20Handoff%20Platform&descAlignY=74" width="100%" />

[![Go](https://img.shields.io/badge/CLI-Go%201.24%20(Zero--Dep)-00ADD8?style=flat-square&logo=go&logoColor=white)](./client)
[![FastAPI](https://img.shields.io/badge/Hub-FastAPI%20%2B%20SQLite-009688?style=flat-square&logo=fastapi&logoColor=white)](./server/app)
[![Docker](https://img.shields.io/badge/Deploy-Docker%20%2B%20Caddy%20HTTPS-2496ED?style=flat-square&logo=docker&logoColor=white)](./server/docker-compose.yml)
[![Encryption](https://img.shields.io/badge/E2EE-AES--256--GCM%20%2B%20PBKDF2-3fb950?style=flat-square&logo=letsencrypt&logoColor=white)](./docs/BUILD_GUIDE.md)
[![License](https://img.shields.io/badge/License-MIT-blue?style=flat-square)](./LICENSE)

**在任意设备（Windows / macOS / Linux / Android Termux）与任意 AI Agent（Antigravity / Claude Code / Codex / DeepSeek / Muse）之间，无缝接力做到一半的项目。**

[📖 完整从零制作过程与工程方法论 (BUILD_GUIDE.md)](./docs/BUILD_GUIDE.md) · [⚡ 5 分钟快速部署](#-5-分钟快速部署) · [🧠 通用 Skill 规范](./skill/SKILL.md)

</div>

---

## 💡 解决什么痛点？

换一台电脑或手机继续让 AI 干活时，Git 只能同步代码，**AI 的“脑子”（目标、已完成什么、踩了哪些坑、下一步具体怎么做）却被锁死在原设备的本地聊天记录里**。

不同 AI 工具的会话格式互不兼容、路径各异、体积庞大。**AI Relay** 的解法非常克制且可靠：

- **代码与成果文件** → 自动推送至你的 **GitHub 私有仓库**（`private`）
- **结构化交接日志、状态快照与任务锁** → 推送至 **自建 Relay 服务器**（设备端 AES-256-GCM 端到端加密，**服务器只存密文**）
- **新设备上线** → 装上通用 `SKILL.md`、输入一次主密码，**自动获得 Git、GitHub 私有仓库凭证、加密日志密钥、独立 SSH 密钥（`sudo`）**

---

## 🏗 整体架构

```mermaid
flowchart LR
  subgraph Devices["多设备 / 多 AI Agent"]
    A["本地 Agent<br/>Antigravity / Codex / Claude Code<br/>Win · Mac · Linux · Android Termux"]
    M["云端 / 浏览器 Agent<br/>Muse from Meta"]
    D["网页对话<br/>DeepSeek"]
  end
  G["GitHub 私有仓库<br/>(代码 + 成果 + 加密备份)"]
  S["自建 Relay Hub<br/>(FastAPI + SQLite + Caddy HTTPS)<br/>仅存密文日志 / 任务锁 / 加密保险箱"]
  A -->|"git push"| G
  A -->|"relay CLI (E2EE)"| S
  M -->|"WebCrypto 面板 (仅日志权限)"| S
  D -->|"一键复制/贴回上下文"| S
```

### 零知识加密与密钥保险箱

```mermaid
flowchart TD
  P["主密码（永不落地、不进 Skill）"] -->|"PBKDF2-SHA256 (310,000 轮)"| K["主派生密钥"]
  K --> AK["auth_key：向服务器证明身份"]
  K --> EK["vault_enc_key：本地解密保险箱"]
  EK --> V["加密保险箱 Vault（服务器只存密文）<br/>· GitHub Fine-grained Token<br/>· 日志密钥 LogKey<br/>· 服务器 SSH 配置"]
  V --> LK["LogKey (AES-256-GCM)"] --> L["所有 STATE 与 JOURNAL 正文"]
```

- **服务器永远看不到明文**：保险箱与日志正文均在客户端 / 浏览器 WebCrypto 本地加解密。
- **权限分级**：本地设备（`full`）拥有完整 GitHub / SSH / 日志权限；云端与浏览器 AI（`log_only` / `readonly`）**碰不到 GitHub Token 和 SSH 密钥**。
- **可随时单设备吊销**：每台设备独立 Token + 独立 Ed25519 SSH 公钥，丢失设备一条命令 `relay revoke <device_id>` 立即失效。

---

## 🤖 多 AI 与多平台支持

| 类型 | 支持工具 / 系统 | 接入方式 | 权限边界 |
|---|---|---|---|
| **本地 CLI / IDE Agent** | Antigravity、Claude Code、Codex | 通用 `SKILL.md` + `AGENTS.md` + `relay` CLI | 完整（GitHub + SSH `sudo` + 加密日志） |
| **多操作系统** | Windows、macOS（Intel/Apple Silicon）、Linux（amd64/arm64）、Android（Termux） | 单文件零依赖 Go 二进制 + 一键安装脚本 | 敏感文件自动 `chmod 600` / `icacls` |
| **浏览器 / 云端 Agent** | Muse from Meta | WebCrypto 网页面板 + `log_only` 专用令牌 | **仅日志读写**（无 GitHub、无 SSH） |
| **网页对话** | DeepSeek | 一键复制「接管上下文」并贴回总结 | **仅日志读写** |

---

## ⚡ 5 分钟快速部署

> **详细从零搭建步骤、加密原理解析与踩坑实录请直接阅读：[docs/BUILD_GUIDE.md](./docs/BUILD_GUIDE.md)**。

### 1. 准备一台 Ubuntu 24.04 服务器并初始化
- 推荐配置：2C2G / 4C4G、40GB SSD、免备案地区（香港 / 日本 / 新加坡）
- 将 `relay.example.com` 的 DNS A 记录指向你的服务器 IP（Cloudflare 建议 **DNS only**）
```bash
bash server/setup-server.sh          # 加 2G Swap、UFW、fail2ban、SSH 加固、装 Docker
bash server/install-ssh-sync.sh      # 安装 systemd.path 自动同步已验证设备 SSH 公钥
```

### 2. 部署 Relay Hub + 自动 HTTPS + 全平台 CLI
```bash
# 修改 server/Caddyfile 中的 relay.example.com 为你的域名
bash server/build-clients.sh ./client ./downloads https://relay.example.com
docker compose -f server/docker-compose.yml up -d --build
```

### 3. 第一台设备初始化保险箱
```bash
relay init --server https://relay.example.com --ssh-host YOUR_SERVER_IP
```
> 仅在本地终端隐藏输入 **主密码** 与 **GitHub Fine-grained Token**（权限：`Contents: RW`、`Administration: RW`、`Metadata: R`）。

### 4. 新设备两步上线
```powershell
# Windows (PowerShell)
irm https://relay.example.com/dl/install.ps1 | iex
relay join
```
```bash
# macOS / Linux / Android Termux
curl -fsSL https://relay.example.com/dl/install.sh | bash
relay join
```

---

## 📂 目录结构

```text
ai-relay-starter/
├── docs/
│   └── BUILD_GUIDE.md           # 完整从零制作过程、架构决策、加密设计与踩坑实录
├── server/
│   ├── app/
│   │   ├── main.py              # FastAPI 后端（Vault、设备吊销、项目锁、密文日志）
│   │   ├── static/index.html    # WebCrypto 端到端加密网页面板（Muse / DeepSeek）
│   │   ├── requirements.txt
│   │   └── Dockerfile
│   ├── docker-compose.yml       # relay-hub + Caddy（自动 HTTPS）
│   ├── Caddyfile
│   ├── setup-server.sh          # Ubuntu 24.04 一键加固与 Docker 安装
│   ├── install-ssh-sync.sh      # 宿主机 systemd.path 自动同步设备 SSH 公钥
│   ├── build-clients.sh         # Docker 交叉编译 5 平台零依赖 Go 客户端
│   └── switch-domain.sh         # 一键切换正式域名与重编客户端
├── client/
│   ├── go.mod                   # 纯 Go 1.24 标准库，零外部依赖
│   ├── crypto.go                # PBKDF2-HMAC-SHA256 + AES-256-GCM
│   ├── sys.go                   # 权限加固、SSH 密钥、Git 凭证覆盖、Termux DNS 回退
│   ├── github.go                # GitHub API（自动建私有仓库 + 加密备份）
│   └── main.go                  # relay CLI 完整命令集
└── skill/
    ├── SKILL.md                 # 自包含通用 Skill（Antigravity/Claude Code/Codex）
    ├── AGENTS.md                # 通用 Agent 规范
    ├── install.ps1              # Windows 一键安装脚本
    └── install.sh               # macOS / Linux / Termux 一键安装脚本
```

---

## 📄 开源说明

本仓库为 **脱敏后的开源模板与构建方法论**（不含任何真实 IP、域名、Token 或私钥）。使用 [MIT License](./LICENSE) 开源。
