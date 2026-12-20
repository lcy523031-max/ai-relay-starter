# 从零打造跨设备零知识 AI 接力平台（AI Relay）完整制作过程与方法论

这份文档完整记录了 **AI Relay** 从需求拆解、GitHub 开源方案调研、架构与加密设计，到服务器部署、全平台客户端开发、实战踩坑排错以及通用 `SKILL.md` 编写的全过程。

> 本仓库已彻底脱敏：所有真实 IP、域名、GitHub 账号与密钥均已替换为占位符（`YOUR_SERVER_IP`、`relay.example.com`、`YOUR_GITHUB_USER`）。

---

## 一、痛点分析与 GitHub 开源方案调研

### 1.1 我们真正要解决的问题
日常在 Windows、macOS、Linux、Android（Termux）以及 Antigravity、Claude Code、Codex、DeepSeek、Muse 之间切换时：
- 代码本身可以通过 Git 同步，但 **AI 的工作记忆与推进状态** 留在原设备的本地文件里；
- 做到一半切换设备后，新 AI 往往需要重新翻阅代码、重复踩坑、丢失关键决策；
- 每换一台新设备，都要重新装 Git、配 GitHub 凭证、配 SSH 密钥和文件权限，非常繁琐。

### 1.2 GitHub 类似项目调研对比

| 项目 | 核心能力 | 可借鉴点 | 局限性 |
|---|---|---|---|
| **Beads** (`steveyegge/beads`) | Git 驱动的 AI 任务依赖追踪器 | 任务认领锁（`--claim`）与“长期记忆”理念 | 不管代码自动推送与上下文交接 |
| **continues** (`yigitkonur/cli-continues`) | 本机多工具会话打包交接 | 结构化交接思路 | 仅限本机，不支持跨设备 |
| **claude-sync** (`tawan/claude-sync`) | 加密同步 `~/.claude/` 到 S3/R2 | 端到端加密同步 | 仅限 Claude Code；跨 OS 路径不兼容 |
| **claude-handoff / chf** | 将会话提炼成 `handoff.md` | 去噪保留核心上下文 | 偏手动、单一工具 |
| **Entire** (`entireio/cli`) | 将 AI 会话作为检查点挂在隐藏 Git 分支 | 代码与 AI 推理绑定 | 偏向事后审计追溯 |
| **gitwatch** | 文件变动自动 commit + push | 自动备份机制 | 无任务锁与 AI 交接语义 |
| **OpenMemory / mem0** | 自托管语义记忆 MCP | 多端共享记忆 | 架构较重（Qdrant/Neo4j），模糊检索不适合精确交接 |

### 1.3 关键方法论决策：为什么不同步原始聊天记录？
1. **格式互不兼容**：不同 AI 工具的 JSONL/SQLite 存储格式完全不同；
2. **路径跨平台断裂**：Windows `C:\...` 与 macOS/Linux `/Users/...`、`/home/...` 无法直接互通；
3. **信噪比低**：大量冗余工具输出会白白消耗新会话的上下文窗口。

因此我们选择：**由 AI 在工作过程中维护一份结构化交接状态（STATE）+ 增量工作流水（JOURNAL）**，只记录：目标、已完成、下一步具体怎么做、卡点/决策、时间、设备、AI 名称、怎么干的、成果与对应 commit SHA。

---

## 二、架构选型与职责拆分

**最小负担原则：大文件与代码交给 GitHub，状态与日志交给自建小服务器。**

- **GitHub 私有仓库**：存全部项目代码、交付成果、以及加密数据库的异地备份（`relay-backup`）。
- **自建 Relay 服务器**：
  - `relay-hub`（Python FastAPI + SQLite WAL）：提供 Vault、设备注册/吊销、项目锁（支持心跳与超时自动释放）、密文状态与流水 API。
  - `caddy`（Caddy 2）：自动申请和续期 Let's Encrypt HTTPS 证书，反向代理到 `relay-hub:8000`。
  - **WebCrypto 网页面板**（单文件 `static/index.html`）：纯浏览器端 AES-256-GCM 加解密，零构建依赖，专为 Muse 与 DeepSeek 网页版提供「复制接管上下文」与日志录入。

每个项目在服务器上的数据结构：
- **明文元数据**（用于列表、状态筛选和防并发加锁）：`slug`、`title`、`status`、`repo_url`、`lock_*`、`updated_at`。
- **密文正文**（服务器完全不可读）：
  - `STATE`：`{ goal, done, next_steps, notes }`
  - `JOURNAL`：`{ what, how, outcome }`

---

## 三、零知识加密与分级权限模型

### 3.1 密钥派生流程（`client/crypto.go`）
1. 用户设置**主密码**（仅在本地终端隐藏输入，**永不写入 Skill、配置或聊天记录**）。
2. 客户端使用随机 32 字节盐和 **PBKDF2-HMAC-SHA256（310,000 轮）** 派生主密钥 `masterKey`。
3. 通过 HMAC-SHA256 域分离派生两把独立密钥：
   - `auth_key = HMAC(masterKey, "relay-auth-key")` → 仅用于向服务器证明身份（服务器对其二次 PBKDF2 加盐哈希后存储，并配有 IP 失败次数限流防暴力破解）。
   - `vault_enc_key = HMAC(masterKey, "relay-vault-enc-key")` → **仅留在客户端**，用于 AES-256-GCM 加解密 Vault。
4. **Vault（加密保险箱）** 内含：
   - `github_token`（Fine-grained Token）
   - `github_user`
   - `log_key_b64`（独立的 32 字节日志加密密钥，方便单独分享给 `log_only` 网页面板而不暴露 Vault 与 GitHub！）
   - `ssh_host`、`ssh_user`、`ssh_port`、`backup_repo`

### 3.2 三级权限设计
| 角色 | 适用对象 | 获得什么 | 吊销影响 |
|---|---|---|---|
| `full` | 自己的电脑 / 手机本地 Agent | 独立设备 Token + GitHub Token + `LogKey` + 独立 SSH 密钥（`sudo`） | 删除 Token 并自动从 `authorized_keys` 移除公钥 |
| `log_only` | Muse / DeepSeek / 浏览器面板 | 独立受限 Token + `LogKey`（**无 GitHub、无 SSH**） | 仅失效该浏览器令牌 |
| `readonly` | 临时只读查看 | 独立受限 Token + `LogKey`（不能写日志或改状态） | 仅失效该查看令牌 |

### 3.3 为什么绝不把密钥写进 Skill？
Skill 文件很容易被同步、打包、分享甚至被模型输出到对话上下文中。把密钥加密放进服务器 Vault、让 Skill 只携带服务器域名和引导命令，既做到了**“新设备学完 Skill + 输一次密码就啥都有”**，又守住了安全底线。

---

## 四、服务器选型、安全加固与自动 HTTPS

### 4.1 选型建议
- **地区**：香港 / 日本 / 新加坡（免备案、直连 GitHub API 流畅）。
- **配置**：2 核 2G 起步（推荐 4 核 4G、40GB SSD），Ubuntu 24.04 LTS。
- **小厂 VPS 兜底**：日志设备端加密 + `relay backup` 定期把加密后的 `relay.db` 推送到 GitHub 私有仓库 `relay-backup`。

### 4.2 安全加固（`server/setup-server.sh`）
- 创建 2GB Swap 防止内存峰值 OOM；
- 启用 `ufw`（仅放行 `22/80/443`）、`fail2ban` 和 `unattended-upgrades`；
- 创建专用管理员用户 `relay`（免密 `sudo` + Docker 组）；
- 关闭 SSH 密码登录，仅允许密钥登录；
- **修复 SSH 登录慢 5 秒的常见问题**：在 `/etc/ssh/sshd_config.d/00-aisync.conf` 添加：
  ```text
  UseDNS no
  GSSAPIAuthentication no
  ```

### 4.3 安全的宿主机 SSH 公钥自动同步（`server/install-ssh-sync.sh`）
`relay-hub` 运行在容器内，**不直接挂载宿主机 `/home/relay/.ssh`**，而是采用隔离设计：
1. 容器只将通过严格正则校验的 `full` 角色设备公钥写入共享文件 `/opt/relay/ssh-sync/device_keys.pub`；
2. 宿主机通过 `systemd.path` 监听该文件变动，再次正则校验、去重并合并保留引导公钥，原子安装到 `/home/relay/.ssh/authorized_keys`（`0600`）。

这样既实现新设备 `relay join` 即刻获得 SSH `sudo` 权限，又实现 `relay revoke <device_id>` 秒级踢出设备。

---

## 五、全平台零依赖客户端设计（Go 1.24）

选择 **纯 Go 1.24 标准库（零外部依赖）** 而不是要求用户装 Python/Node 运行时的原因：
- 很多新设备（尤其是干净的 Windows 和安卓 Termux）连 Python 或 Node 都没有；
- 一个 6MB 的静态单文件二进制可以直接通过 Caddy `/dl/` 托管，下载即跑；
- Go 1.24 标准库已原生内置 `crypto/pbkdf2` 和 `crypto/aes` GCM，无需引入第三方密码学库。

### 关键跨平台细节（`client/sys.go`）
1. **Docker 一键交叉编译 5 平台**（`server/build-clients.sh`）：
   - `windows/amd64`、`linux/amd64`、`linux/arm64`、`darwin/amd64`、`darwin/arm64`
2. **Android Termux DNS 回退**：静态编译的 `linux/arm64` 二进制在 Termux 下可能找不到 `/etc/resolv.conf`，因此在检测到文件缺失时自动回退到 Go 内置纯 DNS 解析器（`1.1.1.1:53` / `8.8.8.8:53`）。
3. **敏感文件权限自动收紧**：
   - Unix / macOS / Termux：`os.Chmod(path, 0600)`
   - Windows：调用 `icacls <path> /inheritance:r /grant:r <USER>:(F)` 移除继承权限，仅保留当前用户完全控制。

---

## 六、实战踩坑与排错实录

### 坑 1：Windows 下 `git push` 无声卡住
- **现象**：已配置 `~/.gitconfig` 的 `credential.helper = store` 与 `~/.git-credentials`，但 `relay sync` 执行 `git push` 时一直挂起，后台弹出 `git-credential-manager` 登录窗。
- **原因**：Git for Windows 在系统级 `C:/Program Files/Git/etc/gitconfig` 默认写入了 `credential.helper=manager`，会抢在用户级 `store` 之前执行。
- **修复**：
  1. 在 `configureGitCredentials()` 中先清空再写入空值重置系统级 helper，然后再追加 `store`：
     ```ini
     [credential]
     	helper =
     	helper = store
     ```
  2. 在 `runGit()` 中强制注入环境变量 `GIT_TERMINAL_PROMPT=0` 与 `GCM_INTERACTIVE=never`，彻底杜绝无头/Agent 终端被弹窗阻塞。

### 坑 2：PowerShell 安装完工具后当前窗口找不到命令
- **现象**：`winget install Git.Git` 或 `install.ps1` 更新用户 `PATH` 后，当前 PowerShell 会话依然提示命令不存在。
- **修复**：在 `SKILL.md` 与安装流程中显式刷新当前会话 PATH：
  ```powershell
  $env:Path = [System.Environment]::GetEnvironmentVariable("Path","Machine") + ";" + [System.Environment]::GetEnvironmentVariable("Path","User")
  ```

### 坑 3：Cloudflare 代理模式与 Caddy 自动签发证书
- **建议**：若域名托管在 Cloudflare 且已有其他业务，**切勿修改已有 DNS 记录**；仅新增一条子域名 A 记录指向服务器 IP，设为 **DNS only（灰云）**。
- **好处**：保留香港直连低延迟、Caddy 可直接通过 HTTP-01 自动签发与续期 Let's Encrypt 证书、且不干扰其他子域名服务。

---

## 七、通用 `SKILL.md` 设计方法论

要让一台新设备上的 AI “学完就能直接干”，一份好的 Skill 需要具备 4 个要素：

1. **顶部 4 步自主执行清单**：先查状态 → 缺什么装什么（附 OS 分支与 PATH 刷新）→ 需要密码时只让用户在本地终端执行 `relay join` → 验通 `relay status` 与 `relay ssh` 后直接开始干活。
2. **完整的环境知识地图**：直接列明 Hub 地址、下载路径、SSH 连接方式、服务器 `/opt/relay/` 目录结构、GitHub 私有仓库分工。
3. **强制接力纪律**：明确规定开工 `claim`、阶段 `sync`、收工 `release` 的命令模板和字段要求，避免“干完忘写日志”。
4. **排错与安全红线**：把 Windows `icacls`、Git Credential Manager 冲突、云端 AI 必须用 `log_only` 等踩过的坑提前写进 Skill，让后来的 AI 不再重蹈覆辙。

同时提供精简版 `AGENTS.md`，兼容不直接读取 `SKILL.md` 目录的其他本地 AI 工具。

---

## 八、日常命令速查与域名切换

```bash
# 查看项目与锁状态
relay status

# 新建项目（自动建 GitHub 私有仓库并绑定 origin）
relay new my-app --title "我的应用" --goal "一句话目标" --dir .

# 认领项目并拉取代码 + 解密交接上下文
relay claim my-app --agent Codex --dir ./my-app

# 阶段同步（commit + push + 加密流水 + 更新下一步）
relay sync my-app --dir . --agent Codex \
  --what "完成登录接口" \
  --how "FastAPI + JWT，新增 auth.py" \
  --outcome "单元测试全过" \
  --next "继续实现前端登录页"

# 收工释放锁
relay release my-app

# 为 Muse / DeepSeek 生成仅日志权限的网页面板链接
relay token create --name "muse-web" --role log_only

# 加密备份到私有仓库 relay-backup
relay backup

# 一键切换正式域名（自动更新 Caddy、重编 5 平台 CLI、更新 Skill 与安装脚本）
ssh relay-server "sudo /opt/relay/switch-domain.sh relay.example.com"
```
