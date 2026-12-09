# bayfs Launch Kit (EN + ZH) & Directory Copy

Ready-to-publish launch posts for X/Twitter, Show HN, Reddit (`r/selfhosted`, `r/homelab`, `r/ClaudeAI`, `r/macapps`, `r/commandline`), Chinese dev communities (Linux.do, V2EX, Xiaohongshu, Jike), and MCP registries.

Canonical links:

- Website: `https://bayfs.app`
- Repository: `https://github.com/cheese-zj/bayfs`
- Install (macOS & Linux): `curl -fsSL https://bayfs.app/install.sh | sh`
- Built-in 9 TB offline demo (zero OAuth): run `bayfs tui` and press `d`
- Licence: MIT

---

## 1. X / Twitter Launch Thread (EN)

**Posting rule:** Upload `assets/bayfs-launch-15s.mp4` natively to Post 1. Keep Post 1 free of external links so X does not throttle reach; put `https://bayfs.app` and the GitHub link in Post 2.

### Post 1 (Hook + 15s Zero-Intro Video)

> You're already paying for 2–30 TB of Google Drive with Gemini / Google One.
>
> Instead of letting it sit idle (or buying a $500 NAS), I built bayfs (MIT):
>
> • Mount multiple Drives like a local NAS on any Mac or Linux machine
> • Terminal DaisyDisk treemap + 1-click duplicate cleanup & undo
> • 18 MCP tools so Claude Code & Codex can use it safely without download storms

### Post 2 (Links + 1-Line Install + Zero-OAuth 9 TB Demo)

> Install on macOS or Linux (no Go or Node.js required):
>
> curl -fsSL https://bayfs.app/install.sh | sh
>
> Want to try the 9 TB storage treemap & rollback studio right now with zero OAuth?
> Run `bayfs tui` and press `d`.
>
> Site: https://bayfs.app
> GitHub: https://github.com/cheese-zj/bayfs

### Post 3 (Technical Hook — Why Not rclone?)

> Why not just point Claude Code at `rclone mount`?
>
> 1. Agents love recursive `find` and `rg`, which trigger cloud download storms and 429s.
> 2. A live rw mount gives an LLM `rm -rf` with no diff, dry-run, or undo.
>
> bayfs syncs metadata to local SQLite via Google's Changes API, isolates agents in `BayFS/` (`drive.file`), and writes an atomic rollback journal for every cleanup.

---

## 2. Show HN Post

**Title:** `Show HN: Bayfs – Turn 2–30 TB of Google Drive into a local-first NAS for any machine & AI agents` *(95 chars — trim to:)*
**Recommended Title (79 chars):** `Show HN: Bayfs – Turn 2–30 TB of Google Drive into a NAS for machines & agents`

**URL:** `https://github.com/cheese-zj/bayfs`

### Maker Comment

Hi HN,

I built `bayfs` (MIT, Go + standalone native TUI) after realising I was already paying for terabytes of Google Drive bundled with Google AI / Google One plans, yet had no clean way to treat that storage like a shared NAS across my Mac, Linux boxes, and coding agents (Claude Code, Codex, Cursor).

The existing options all hit awkward trade-offs:

- **Dedicated home NAS:** Great on LAN, but $500+ in hardware/disks, VPN setup for remote laptops, and no safe tooling for AI agents.
- **POSIX mounts (`rclone mount`, Drive for desktop):** Coding agents instinctively run recursive `find` and `rg`. Over a live cloud mount, grepping downloads blobs and trips Drive API rate limits. A live read-write mount also exposes `rm -rf` with no diff or rollback.
- **Archived `@modelcontextprotocol/server-gdrive`:** Deprecated, read-only, single account, live API call per request, no OS mounts.

So I built `bayfs` around four core ideas:

1. **Mount pooled Google Drives on any Mac or Linux machine:** On macOS, `bayfs mount --all --native` compiles and ad-hoc signs a local Swift File Provider extension into `~/Applications/BayFS.app` (no Apple Developer licence required) so each account appears directly under Finder Locations. On Linux (and macOS without File Provider), `bayfs mount --all` exposes a cached loopback WebDAV mount (GVfs `gio mount`, `mount.davfs`, or `mount_webdav`) with 4 MB aligned range prefetching and automatic Google Docs export. Mounts are read-only by default.
2. **Local SQLite metadata index via the Drive Changes API:** Pure-Go SQLite caches paths, sizes, MD5 hashes, MIME types, and parent links per account. `tree`, `ls`, `stat`, `audit --all`, and offline search run in milliseconds with zero blob downloads.
3. **Safe by default for AI agents (`bayfs mcp`, 18 stdio tools):** New accounts default to Google's `drive.file` scope inside an isolated `BayFS/` folder so personal files stay invisible unless you opt into `readonly` or `full`. For local Python/DuckDB/FFmpeg work, `bayfs workspace` gives agents a Git-like `pull / status / diff / push` workflow with size caps and MD5 conflict checks.
4. **Declarative cleanups with 1-click atomic rollback + 4-tab terminal UI:** Instead of ad-hoc `mv`/`rm` loops, bulk cleanups compile to a strict `plan.json` (`DisallowUnknownFields`), validate offline, dry-run, move deletes to Trash only, and record a rollback journal. The terminal UI gives you a pooled health overview, a multi-level DaisyDisk storage treemap, a 6-category hygiene/rollback studio, and a guided OAuth wizard.

**One real agent bug that shaped the design:**
Early in testing, an LLM wrote `"dest"` instead of `"to_folder"` inside `plan.json`. Standard Go `json.Unmarshal` silently ignored the unknown field and moved the file to `/`. Switching to strict `DisallowUnknownFields` decoding and returning the exact schema in `plan schema` and MCP `inputSchema` eliminated that entire class of silent mis-moves.

**Honest trade-offs:**
- Connecting real Google accounts takes a one-time ~2-minute Google Cloud Desktop App OAuth client setup (`bayfs tui --setup` guides you through it and watches `~/Downloads` for `client_secret_*.json`). One private client works across all your accounts with no third-party token broker or shared quotas.
- Native File Provider (`--native`) is macOS-only and requires Xcode Command Line Tools once. Linux uses GVfs, `mount.davfs`, or loopback WebDAV.
- Native Google Docs, Sheets, and Slides export read-only as Markdown, CSV, and text.

If you want to poke around the 9 TB 3-account storage treemap, pooled health overview, and 1-click rollback without touching OAuth:

```bash
curl -fsSL https://bayfs.app/install.sh | sh
bayfs tui   # press 'd' for the built-in 9 TB offline showcase
```

Site: https://bayfs.app

Happy to answer questions on the SQLite Changes API sync, local File Provider signing, or the strict-plan rollback model.

---

## 3. Reddit Posts (Tailored per Subreddit)

### 3A. `r/selfhosted` & `r/homelab`

**Title:** `I built bayfs (MIT): turn idle 2–30 TB Google Drive storage into a local-first NAS mountable on any Mac or Linux box (plus a terminal DaisyDisk UI)`

**Body:**

A lot of us end up with 2 TB to 30 TB of Google Drive bundled with Google One / Gemini / Workspace accounts, while still spending money and power on extra NAS boxes just to share datasets, media, and project files across our MacBooks and Linux boxes.

I built **`bayfs`** (open source, MIT, Go) to pool multiple Google Drives into a cached, local-first filesystem you can mount on any Mac or Linux machine:

- **Native macOS Finder & Linux mounts:** `bayfs mount --all --native` registers each account directly under macOS Finder Locations (compiled locally via Xcode Command Line Tools, no Apple Developer licence or kernel extensions). On Linux desktops and remote servers, `bayfs mount --all` serves a cached loopback WebDAV mount (works with GVfs `gio mount` and `mount.davfs`) with a 2 GB RAM/disk cache, 4 MB aligned streaming, and read-only default.
- **Instant local SQLite metadata index:** Syncs incrementally via Google's Changes API, so directory listings, tree views, duplicate audits, and offline filename searches run locally in milliseconds without triggering download storms.
- **Terminal DaisyDisk treemap & hygiene studio (`bayfs tui`):** Visualise multi-terabyte folders and exact intra-account / cross-account MD5 duplicates without downloading a byte, compile a validated cleanup plan, and undo in one click via atomic rollback journals.
- **Bonus for AI workflows:** Includes an 18-tool stdio MCP server (`bayfs mcp`) with an isolated `BayFS/` sandbox (`drive.file`) and Git-like `pull / diff / push` workspaces so Claude Code or Codex can use the same storage safely.

**Trade-offs up front:** Connecting live Google accounts requires a one-time ~2-minute private Google Cloud Desktop OAuth client (`bayfs tui --setup` walks through it and auto-detects the JSON in `~/Downloads`). No third-party relay servers, no shared API limits.

You can test the built-in 9 TB 3-account offline showcase in 10 seconds with zero OAuth:

```bash
curl -fsSL https://bayfs.app/install.sh | sh
bayfs tui   # press 'd' on the Welcome screen
```

Repo: https://github.com/cheese-zj/bayfs
Site: https://bayfs.app

---

### 3B. `r/ClaudeAI`

**Title:** `I built bayfs: turn your 2–30 TB Google Drive into a shared NAS for your machines and Claude Code (18 MCP tools, folder sandbox, 1-click rollback)`

**Body:**

Many of us pay for 2–30 TB of Google Drive with Google One / Gemini plans, yet connecting Claude Code to Drive usually means either the archived read-only Google Drive MCP or a raw `rclone` mount where recursive `find`/`rg` triggers download storms and live writes have no undo.

I built **`bayfs`** (open source, MIT) so your Mac/Linux machines and Claude Code can share the same pooled Google Drive storage safely:

- **Mount on any machine, inspect in Finder or Linux:** Native macOS Finder Locations (`bayfs mount --all --native`) and cached Linux/macOS WebDAV mounts (`bayfs mount --all`), read-only by default.
- **Isolated `BayFS/` sandbox by default (`drive.file`):** Claude only sees an app-created `BayFS/` folder unless you explicitly add an account with `--mode readonly` or `--mode full`.
- **Zero download storms:** A local SQLite Changes API index answers `drive_tree`, `drive_ls`, `drive_stat`, `drive_audit`, and offline search in milliseconds.
- **Git-like workspaces + 1-click undo:** Pull filtered files locally (`--max-size` guard) so Claude can run `python`, `duckdb`, or `ffmpeg`, inspect `drive_workspace_diff`, push with MD5 conflict checks, and undo bulk cleanups via atomic rollback journals. Deletes always move to Trash.

```bash
# Install CLI, mounter, 18-tool MCP server, and terminal UI
curl -fsSL https://bayfs.app/install.sh | sh

# Wire into Claude Code
claude mcp add bayfs -- bayfs mcp
npx skills add cheese-zj/bayfs -a claude-code

# Try the built-in 9 TB offline demo first (zero OAuth)
bayfs tui   # press 'd'
```

Site: https://bayfs.app
GitHub: https://github.com/cheese-zj/bayfs

---

### 3C. `r/macapps`

**Title:** `[Open Source] bayfs – Mount multiple 2–30 TB Google Drives natively in Finder (no Apple Developer licence) with a terminal DaisyDisk treemap`

**Body:**

I built **`bayfs`** (MIT) to pool multiple personal and work Google Drive accounts into a local-first NAS on macOS (and Linux) without kernel extensions, paid cloud mounters, or an Apple Developer licence:

- **Native macOS File Provider (`bayfs mount --all --native`):** Compiles and ad-hoc signs a tiny local Swift File Provider app (`~/Applications/BayFS.app`) using Xcode Command Line Tools so each Google account mounts directly in Finder's **Locations** sidebar under `~/Library/CloudStorage`.
- **Read-only by default, cached locally:** RAM + disk cache (2 GB default), 4 MB range streaming with prefetching, Spotlight/AppleDouble filtering, and automatic Google Docs/Sheets/Slides export (`.md`/`.csv`/`.txt`).
- **4-tab terminal UI (`bayfs tui`):** Pooled multi-account quota & staleness overview, DaisyDisk-style nested storage treemap, intra- and cross-account duplicate cleanup with 1-click undo, and guided setup.
- **AI-ready when you want it:** Includes an 18-tool stdio MCP server (`bayfs mcp`) for Claude Code, Cursor, and Codex.

Try the built-in 9 TB offline showcase with zero OAuth:

```bash
curl -fsSL https://bayfs.app/install.sh | sh
bayfs tui   # press 'd'
```

Site: https://bayfs.app · GitHub: https://github.com/cheese-zj/bayfs

---

## 4. 中文社区发射包（Linux.do / V2EX / 小红书 / 即刻）

### 4A. Linux.do / V2EX（分享创造）

**标题：** `开源了 bayfs：把闲置的 2–30 TB Google Drive 直接变成跨机器个人 NAS，还能让 Claude Code 安全展开拳脚`

**正文：**

大家手里大概率都有 Google One / Gemini Pro / Ultra 或学校团队送的 2 TB–30 TB Google Drive，平时基本在吃灰。真想拿它当跨设备大硬盘（Mac + Linux + 云端 GPU 机器）或者交给 Claude Code / Codex 用，现有方案都有硬伤：

- **自己买群晖 / 硬件 NAS**：硬件 + 硬盘动辄几千块，外网访问还得折腾穿透，而且跟 AI Agent 没法原生配合。
- **直接挂 `rclone mount` / Drive for desktop**：AI Coding Agent 习惯递归 `find` / `rg`，一扫就会触发云端下载风暴和 429 限流；开了读写挂载又怕 Agent 一个 `rm -rf` 直接删穿网盘。
- **官方 Google Drive MCP**：已经归档且只读，单账号、无缓存、不能挂载。

所以我开源了 **`bayfs`**（MIT 协议，Go 编写，附带独立原生终端 UI，安装不需要 Go 或 Node.js）：

1. **多账号 2–30 TB 池化 + 任意机器一键挂载**：
   - macOS：`bayfs mount --all --native` 本地编译并自签名原生 File Provider 扩展（**无需 $99 Apple Developer 账号**，无内核扩展），直接挂进 Finder 侧边栏。
   - Linux / 远程服务器：`bayfs mount --all` 通过本地缓存 WebDAV 挂载（支持 GVfs / `mount.davfs`），自带 2 GB 本地缓存 + 4 MB 分块预读 + 默认只读防误删。
2. **终端版 DaisyDisk + 全盘健康体检（`bayfs tui`）**：
   - 靠 Google Drive Changes API 增量同步到本地 SQLite，**不下载一个字节**就能毫秒级画出多层级存储树状图、揪出单账号与跨账号几百 GB 重复大文件。
   - 清理重复文件先离线校验 `plan.json`、支持 dry-run，删除只进回收站，并且写原子回滚日志，按 `u` 一键撤销全部操作。
3. **让 Claude Code / Cursor / Codex 安全放手干活（18 个 MCP 工具）**：
   - 默认 `drive.file` 隔离沙盒（Agent 只能看到 `BayFS/` 目录，个人文件完全不可见），按需才开 `readonly` 或 `full`。
   - 自带类 Git 的 `workspace pull / status / diff / push`，可以把指定文件夹拉到本地跑 Python / DuckDB / FFmpeg，推送前做 MD5 冲突检查。

**一行安装（macOS & Linux）+ 零 OAuth 10 秒体验内置 9 TB 假数据沙盒：**

```bash
curl -fsSL https://bayfs.app/install.sh | sh
bayfs tui   # 欢迎页直接按 d 体验内置 9 TB 三账号 NAS 树状图与一键撤销
```

**坦诚说明前置门槛：** 连接真实 Google 账号需要自己花 ~2 分钟在 Google Cloud 建一个私有 Desktop App OAuth 客户端（`bayfs tui --setup` 会一步步引导并自动监听 `~/Downloads` 导入），建好一次即可通吃你所有个人/工作 Google 账号，不经过任何第三方中转服务器。

官网：https://bayfs.app
GitHub：https://github.com/cheese-zj/bayfs

欢迎大家试用拍砖，有什么 Linux 挂载或 Agent 协作场景的需求直接提 Issue！

---

### 4B. 小红书图文文案（视觉收藏流）

**配图建议（4 张）：**
1. 首图：`assets/screenshot-treemap.png`（配大字标题：**把闲置的 2TB–30TB Google Drive 变成个人 NAS**）
2. 图 2：`assets/screenshot-overview.png`（多账号 9 TB 池化总览 + 健康分）
3. 图 3：`assets/screenshot-dedupe.png`（370 GB 重复文件清理 + 1 键撤回）
4. 图 4：`assets/screenshot-onboarding.png`（引导式 OAuth 雷达 + `curl -fsSL https://bayfs.app/install.sh | sh`）

**标题：** `别浪费 Gemini 送的 2TB 云盘了！我开源了 bayfs 把它变成个人 NAS`

**正文：**
买了 Google One / Gemini Pro 送了好几 TB 的 Google Drive 却一直在吃灰？
别再花几千块买群晖了，我开源了一个本地优先的命令行工具 **bayfs**（MIT 开源免费，支持 macOS & Linux）：

- 任意机器一键挂载：Mac 免 $99 开发者账号直接挂进 Finder 侧边栏，Linux 笔记本和远程服务器也能直接挂
- 终端版 DaisyDisk：不下载文件，1 秒看穿 9 TB 里是谁占满了空间，揪出跨账号几百 GB 重复大文件
- 一键清理 + 1 键撤回：只移入回收站，带原子回滚日志，不怕手滑
- 直接连 Claude Code / Cursor / Codex：内置 18 个 MCP 工具 + 隔离沙盒，Agent 查文件毫秒响应不卡死

装完不用绑账号，终端运行 `bayfs tui` 按一下 `d`，10 秒就能先体验内置的 9 TB 演示盘！
官网和开源地址见主页 / 评论区：`bayfs.app`

`#开源项目 #NAS #GoogleDrive #ClaudeCode #独立开发 #效率工具 #Mac神器 #终端工具`

---

## 5. MCP Registries & `skills.sh`

### Official MCP Registry (`server.json`)

```json
{
  "$schema": "https://static.modelcontextprotocol.io/schemas/2025-07-09/server.schema.json",
  "name": "io.github.cheese-zj/bayfs",
  "title": "bayfs (Local-First Google Drive NAS & MCP Server)",
  "description": "Turn 2–30 TB of Google Drive into a local-first NAS for macOS/Linux machines and AI agents: SQLite Changes API index, 18 stdio MCP tools, Git-like workspaces, and 1-click rollback.",
  "version": "0.3.0",
  "repository": {
    "url": "https://github.com/cheese-zj/bayfs",
    "source": "github"
  },
  "websiteUrl": "https://bayfs.app/"
}
```

### `awesome-mcp-servers` PR Entry

```markdown
- [cheese-zj/bayfs](https://github.com/cheese-zj/bayfs) - Turn 2–30 TB of Google Drive into a local-first NAS for macOS/Linux and AI agents: 18 stdio MCP tools, incremental SQLite Changes API index, `drive.file` sandbox isolation, native mounts, Git-like workspaces, and atomic rollback plans.
```

### Agent Skills (`skills.sh`)

```bash
npx skills add cheese-zj/bayfs
```

---

## 6. Anti-AI-Slop Scanner Gate

Run before publishing changes to `README.md`, `docs/`, or `site/`:

```bash
rg -n -i \
  '\b(supercharg\w*|revolutioni[sz]\w*|game[- ]chang\w*|unlock\w*|unleash\w*|seamless\w*|effortless\w*|elevat\w*|empower\w*|delv\w*|harness\w*|paradigm\w*|cutting[- ]edge|next[- ]gen(eration)?|blazing[- ]fast|robust\w*|comprehensive\w*|streamlin\w*|future[- ]proof\w*|landscape\w*|tapestry|transform\w*|turbocharg\w*|magic(al)?|powerhouse\w*|reimagin\w*)\b|not just .*(it.?s|but)|whether you.?re|say goodbye to|in today.?s' \
  README.md docs/MCP_COMPARISON.md site/
```

Expected exit code: `1` (zero matches).
