/**
 * Structured SEO & GEO content for bayfs.app Playbooks (/use-cases/) and Comparisons (/compare/).
 * Style rules:
 *   - Australian/UK spelling (organise, reorganise, licence, behaviour, catalogue, analyse)
 *   - Plain, concrete engineering prose (no em/en dashes, no AI hype buzzwords, no internal-lib name-dropping)
 *   - Every CLI command, flag, and MCP tool name verified against the live bayfs Go/TUI codebase
 */

export const SITE_URL = "https://bayfs.app";
export const REPO_URL = "https://github.com/cheese-zj/bayfs";

export const HUBS = {
  "use-cases": {
    path: "/use-cases/",
    title: "Playbooks and use cases | bayfs",
    h1: "Practical playbooks for multi-terabyte Google Drive",
    description:
      "Step-by-step guides for turning 2 to 30 TB Google Drive plans into a local-first NAS, mounting natively in macOS Finder, and wiring Claude Code safely via MCP.",
    intro:
      "Each playbook below uses real bayfs commands, read-only defaults, and verified MCP configurations. Pick the workflow that matches your machine and storage plan.",
  },
  compare: {
    path: "/compare/",
    title: "Comparisons | bayfs vs rclone, Drive for desktop, and home NAS",
    h1: "How bayfs compares with existing storage tools",
    description:
      "Honest architectural comparisons between bayfs, rclone, Google Drive for desktop, and buying a physical Synology NAS, including where each alternative is the better choice.",
    intro:
      "No single tool fits every storage setup. These pages cover real architectural differences, blast radius, and the cases where you should pick another tool instead of bayfs.",
  },
};

export const PAGES = [
  // =========================================================================
  // PLAYBOOK 1: Google AI Ultra 30 TB -> Local-First NAS
  // =========================================================================
  {
    section: "use-cases",
    slug: "google-ai-ultra-30tb-nas",
    path: "/use-cases/google-ai-ultra-30tb-nas/",
    navLabel: "30 TB Google AI Ultra NAS",
    title: "Turn 30 TB Google AI Ultra storage into a local-first NAS | bayfs",
    description:
      "Use your 2 to 30 TB Google AI Ultra or Google One quota as a mountable macOS and Linux NAS with local SQLite indexing, duplicate cleanup, and 18 MCP tools.",
    h1: "Turn 30 TB of Google AI Ultra storage into a local-first NAS",
    lead:
      "Google AI Ultra and Google One tiers bundle 2 TB to 30 TB of Google Drive space, yet most of that quota sits idle behind a browser tab. bayfs mounts your pooled accounts on macOS and Linux with a local SQLite index so large archives stay searchable and usable without buying NAS hardware.",
    updated: "2026-12-10",
    blocks: [
      {
        heading: "Why 30 TB in a browser breaks down quickly",
        paragraphs: [
          "Once an account passes a few hundred gigabytes of raw footage, datasets, backups, and project archives, the Google Drive web interface becomes slow to navigate. You cannot run terminal scripts against it, you cannot inspect folder sizes cleanly across multiple accounts, and syncing everything to a 1 TB laptop SSD is impossible.",
          "Consumer sync clients expect a single account and a mostly local mirror. If you have a 30 TB AI Ultra account alongside a separate work or studio account, you end up switching browser profiles or paying for another external drive enclosure.",
        ],
      },
      {
        heading: "How bayfs treats Google Drive like a local NAS",
        paragraphs: [
          "bayfs syncs only file metadata (paths, sizes, timestamps, MIME types, and MD5 hashes) into a local SQLite database using Google Drive's incremental Changes API. Listing folders, auditing duplicates, and rendering a storage treemap run locally in milliseconds without downloading file bodies.",
          "When you actually open a large video, dataset, or archive through Finder or a Linux mount, bayfs streams aligned 4 MB byte ranges on demand through a local disk cache (2 GB by default) while protecting you from accidental recursive download storms.",
        ],
      },
      {
        heading: "Step 1: install bayfs and test the offline 9 TB demo",
        paragraphs: [
          "Install the prebuilt native binaries on macOS or Linux. You do not need Go or Node.js installed on your machine.",
        ],
        code: {
          lang: "bash",
          content: `curl -fsSL https://bayfs.app/install.sh | sh

# Optional: inspect the built-in 9 TB 3-account offline showcase first
bayfs tui
# Press 'd' on the welcome screen to explore pooled analytics with zero OAuth`,
        },
      },
      {
        heading: "Step 2: connect your 30 TB account and pool extra Drives",
        paragraphs: [
          "You create one private Google Cloud Desktop App OAuth client once (about two minutes, guided by the terminal wizard with automatic ~/Downloads JSON detection). That single private client covers every personal, AI Ultra, and work account you add, with no third-party token broker and no shared API quota.",
          "By default, new accounts run in isolated BayFS/ folder mode (drive.file scope) so existing personal files stay untouched. Pass --mode readonly if you want to inspect an existing work Drive safely.",
        ],
        code: {
          lang: "bash",
          content: `bayfs tui --setup
bayfs auth login ultra-30tb
bayfs auth login work --mode readonly
bayfs auth doctor --verify`,
        },
      },
      {
        heading: "Step 3: mount natively on macOS or Linux",
        paragraphs: [
          "Mounts open read-only by default so Finder, Spotlight, or stray shell commands cannot delete remote files. Pass --read-write explicitly when you want to write files through the mount. Deletes always go to Google Drive Trash rather than permanently erasing data.",
        ],
        code: {
          lang: "bash",
          content: `# macOS: register each pooled account natively under Finder Locations
bayfs mount --all --native

# macOS or Linux: loopback WebDAV mount with local disk cache
bayfs mount --all --mount-point ~/Drives/bayfs`,
        },
      },
      {
        heading: "Step 4: audit pooled storage and clear cross-account duplicates",
        paragraphs: [
          "Run a pooled audit across every connected account to see quota usage, Drive Health grades (A to F), stale large files, and exact MD5 duplicates across accounts.",
        ],
        code: {
          lang: "bash",
          content: `bayfs audit --all
bayfs tui`,
        },
        afterParagraphs: [
          "Inside the terminal UI, tab 1 shows pooled health and staleness, tab 2 opens a multi-level storage treemap, and tab 3 lets you validate cleanup plans with a dry run and reverse any change with a 1-click rollback journal.",
        ],
      },
      {
        heading: "Honest limits to check before migrating",
        list: [
          "Google Drive still requires an internet connection to fetch uncached file contents. bayfs caches metadata and recently accessed byte ranges locally, not the entire 30 TB archive.",
          "Native Google Docs, Sheets, and Slides export read-only as Markdown, CSV, and plain text. In-place editing of Google Docs through a mount is not supported.",
          "If you need multi-gigabit local LAN throughput for 4K ProRes video editing directly off disk, a local NVMe RAID or 10 GbE Synology NAS will beat cloud streaming.",
        ],
      },
    ],
    faqs: [
      {
        q: "Does bayfs download all 30 TB to my laptop SSD?",
        a: "No. SQLite stores only lightweight metadata (paths, sizes, hashes, and timestamps). File bodies stream on demand through a bounded local cache (2 GB by default) so a 512 GB laptop can browse a 30 TB archive comfortably.",
      },
      {
        q: "Can I pool my 30 TB Google AI Ultra account with a separate work Drive?",
        a: "Yes. One private OAuth Desktop client authenticates multiple named accounts. You can mount them together with bayfs mount --all and audit cross-account duplicates with bayfs audit --all.",
      },
      {
        q: "Does bayfs send my OAuth tokens to a third-party server?",
        a: "No. bayfs runs locally on your machine using your own private Google Cloud Desktop OAuth client. There is no intermediary relay server and no shared rate limit.",
      },
    ],
    related: [
      "/compare/synology-nas/",
      "/use-cases/mount-google-drive-macos/",
      "/use-cases/claude-code-google-drive-mcp/",
    ],
  },

  // =========================================================================
  // PLAYBOOK 2: Claude Code + Google Drive MCP Server
  // =========================================================================
  {
    section: "use-cases",
    slug: "claude-code-google-drive-mcp",
    path: "/use-cases/claude-code-google-drive-mcp/",
    navLabel: "Claude Code Google Drive MCP",
    title: "Connect Claude Code to Google Drive via MCP with sandboxing and undo | bayfs",
    description:
      "Add 18 local-first Google Drive MCP tools to Claude Code, Cursor, and Codex. Avoid archived read-only MCP servers and risky live mounts with folder isolation and rollback journals.",
    h1: "Connect Claude Code to Google Drive safely via MCP",
    lead:
      "The original @modelcontextprotocol/server-gdrive package is archived, read-only, and hits the Drive API on every call. Mounting Drive directly into a shell lets an agent run recursive grep storms or rm -rf against personal files. bayfs exposes 18 stdio MCP tools backed by a local SQLite index, folder sandboxing, and atomic rollback.",
    updated: "2026-12-10",
    blocks: [
      {
        heading: "Why raw mounts and archived MCP servers hurt agent workflows",
        paragraphs: [
          "Coding agents like Claude Code, Cursor, and Codex assume local filesystem speed. When you point them at a mounted cloud folder, routine commands like find or rg download hundreds of blobs over the network and trigger Google API rate limits. Worse, a live read-write mount gives an autonomous loop direct delete access with no preview or undo.",
          "Meanwhile, the archived @modelcontextprotocol/server-gdrive package only supports a single read-only account and cannot pull local workspaces, upload build artefacts, or reorganise cluttered folders.",
        ],
      },
      {
        heading: "Step 1: install bayfs and authorise a sandboxed account",
        paragraphs: [
          "Install the native binary and log in. Because default logins use drive.file scope, your agent only sees files inside an app-created BayFS/ folder unless you explicitly grant --mode readonly or --mode full.",
        ],
        code: {
          lang: "bash",
          content: `curl -fsSL https://bayfs.app/install.sh | sh
bayfs auth setup
bayfs auth login personal
bayfs auth doctor --verify`,
        },
      },
      {
        heading: "Step 2: register the 18-tool stdio MCP server",
        paragraphs: [
          "Add bayfs to Claude Code in one command. No background daemon is required because the MCP server runs over stdio and shares the same local SQLite index as the CLI.",
        ],
        code: {
          lang: "bash",
          content: `# Claude Code
claude mcp add bayfs -- bayfs mcp

# Optional: install the companion Agent Skills (index-first search & safe reorganisation)
npx skills add cheese-zj/bayfs`,
        },
        afterParagraphs: [
          "For Cursor (~/.cursor/mcp.json), Claude Desktop (claude_desktop_config.json), or Codex CLI (~/.codex/config.toml), point the server command at bayfs with args [\"mcp\"].",
        ],
      },
      {
        heading: "What the 18 MCP tools let your agent do safely",
        table: {
          headers: ["Group", "MCP tools", "Safety guard"],
          rows: [
            [
              "Account and index",
              "drive_accounts, drive_sync, drive_ls, drive_tree, drive_stat",
              "Reads local SQLite metadata with zero blob downloads",
            ],
            [
              "Search and read",
              "drive_search, drive_read",
              "Server-side full-text or offline SQLite name search; bounded byte caps (64 KB default) plus Docs/Sheets/Slides export",
            ],
            [
              "Direct writes",
              "drive_mkdir, drive_upload, drive_trash",
              "Per-account rw gate; deletes move files to Google Drive Trash only",
            ],
            [
              "Git-like workspaces",
              "drive_workspace_pull, drive_workspace_status, drive_workspace_diff, drive_workspace_push",
              "Size-capped local pulls for Python, DuckDB, or ffmpeg; unified diff and MD5 conflict checks before push",
            ],
            [
              "Audit and reorganise",
              "drive_audit, drive_plan_validate, drive_plan_apply, drive_plan_rollback",
              "Offline plan validation, mandatory dry-run preview, and atomic rollback journal",
            ],
          ],
        },
      },
      {
        heading: "Running local data tools with Git-like workspaces",
        paragraphs: [
          "Remote-only HTTP MCP servers cannot hand a 50 MB CSV or Parquet file to local Python, DuckDB, or ffmpeg. With bayfs workspaces, Claude Code pulls one folder locally under a size guard, runs standard local CLI tools, reviews a unified diff via drive_workspace_diff, and pushes changes back only if remote MD5 hashes match.",
        ],
      },
      {
        heading: "When Google's Preview Remote MCP is a better fit",
        paragraphs: [
          "If your organisation is already enrolled in the Google Workspace Developer Preview Program, uses cloud-only MCP hosts that cannot run local stdio binaries, or needs Workspace ACL and comment-thread APIs, Google's hosted drivemcp.googleapis.com endpoint is a better match. Choose bayfs when you run local agents on macOS or Linux and want multi-account pooling, offline SQLite indexing, local tool execution, and rollback safety.",
        ],
      },
    ],
    faqs: [
      {
        q: "Can Claude Code permanently delete my Google Drive files through bayfs?",
        a: "No. bayfs never calls permanent delete APIs. The drive_trash tool and bulk cleanup plans only move files to Google Drive Trash, and bulk reorganisation writes a rollback journal so you can reverse every move or trash action.",
      },
      {
        q: "Does bayfs work with Cursor, Codex, and Gemini CLI as well as Claude Code?",
        a: "Yes. bayfs mcp speaks standard JSON-RPC 2.0 over stdio, so it works with Claude Code, Cursor, Codex CLI, Claude Desktop, Antigravity, and Gemini CLI.",
      },
      {
        q: "Can I test the MCP server before connecting a real Google account?",
        a: "Yes. Seed a local offline sandbox with bayfs demo seed /tmp/bayfs-demo, export BAYFS_CONFIG_DIR, BAYFS_DATA_DIR, and BAYFS_MOCK_DIR, and exercise all 18 tools against mock data with zero network calls.",
      },
    ],
    related: [
      "/use-cases/google-ai-ultra-30tb-nas/",
      "/compare/rclone/",
      "/compare/google-drive-for-desktop/",
    ],
  },

  // =========================================================================
  // PLAYBOOK 3: Mount Google Drive Natively on macOS
  // =========================================================================
  {
    section: "use-cases",
    slug: "mount-google-drive-macos",
    path: "/use-cases/mount-google-drive-macos/",
    navLabel: "Mount Google Drive on macOS",
    title: "Mount Google Drive natively in macOS Finder without kernel extensions | bayfs",
    description:
      "Mount multiple Google Drive accounts natively in macOS Finder using Apple File Provider or local WebDAV with zero kernel extensions, zero macFUSE, and read-only safety defaults.",
    h1: "Mount Google Drive natively on macOS without kernel extensions",
    lead:
      "Mounting Google Drive on Apple Silicon Macs usually forces a trade-off: install macFUSE with reduced kernel security settings, pay for proprietary mounting apps, or run Google's heavy sync daemon. bayfs gives you native Finder Locations via Apple's File Provider API or a local WebDAV mount with zero kernel extensions.",
    updated: "2026-12-10",
    blocks: [
      {
        heading: "Two kext-free mount modes on macOS",
        paragraphs: [
          "bayfs supports two mounting paths on macOS so you do not have to lower Apple Silicon boot security or install macFUSE:",
        ],
        list: [
          "Native macOS File Provider (bayfs mount --all --native): compiles and ad-hoc signs an embedded Swift File Provider extension locally using Xcode Command Line Tools into ~/Applications/BayFS.app. No paid Apple Developer licence is required. Each connected account appears directly under Finder Locations (~/Library/CloudStorage).",
          "Loopback WebDAV (bayfs mount --all --mount-point ~/Drives/bayfs): serves pooled accounts over 127.0.0.1 and mounts with macOS mount_webdav. Requires zero code signing and works identically on Linux desktops and headless servers.",
        ],
      },
      {
        heading: "Step 1: install and verify readiness",
        paragraphs: [
          "Install bayfs, link one or more Google accounts, and run auth doctor to verify tokens and mount prerequisites.",
        ],
        code: {
          lang: "bash",
          content: `curl -fsSL https://bayfs.app/install.sh | sh
bayfs tui --setup
bayfs auth login personal
bayfs auth doctor --verify`,
        },
      },
      {
        heading: "Step 2: mount in Finder (read-only by default)",
        paragraphs: [
          "Choose native Finder integration for daily browsing, or WebDAV if you want a classic POSIX directory path for scripts and cross-platform consistency.",
        ],
        code: {
          lang: "bash",
          content: `# Native Finder Locations (~/Library/CloudStorage)
bayfs mount --all --native

# Or local WebDAV mount at a custom path
bayfs mount --all --mount-point ~/Drives/bayfs

# Check active mounts from another terminal
bayfs mount status`,
        },
        afterParagraphs: [
          "Both mount modes start read-only by default. Pass --read-write explicitly when you want Finder write access. Even in read-write mode, deletes move files to Google Drive Trash and native Google Docs remain protected from accidental corruption.",
        ],
      },
      {
        heading: "Built-in Spotlight and download-storm protection",
        paragraphs: [
          "A common headache with macOS cloud mounts is Spotlight (mds_stores) and Finder thumbnailers crawling every remote folder and burning gigabytes of bandwidth. bayfs filters Spotlight metadata writes (.metadata_never_index) and AppleDouble resource forks (._*), serves directory listings straight from local SQLite without downloading files, and enforces a download-storm guard (--storm-limit and --block-storms) so runaway scans get throttled instead of locking up your Mac.",
        ],
      },
      {
        heading: "What works on Linux too",
        paragraphs: [
          "Native File Provider is macOS-only. On Linux machines, run bayfs mount --all --mount-point ~/Drives/bayfs. bayfs automatically detects user-space GVfs (gio mount) or mount.davfs and cleans up the mount cleanly when you exit.",
        ],
      },
    ],
    faqs: [
      {
        q: "Do I need macFUSE or reduced System Integrity Protection on Apple Silicon?",
        a: "No. Both bayfs mount --native (Apple File Provider) and bayfs mount --mount-point (loopback WebDAV) run in user space with zero kernel extensions.",
      },
      {
        q: "Do I need a paid Apple Developer account for --native?",
        a: "No. bayfs compiles and ad-hoc signs the embedded Swift extension locally using standard Xcode Command Line Tools.",
      },
      {
        q: "How does bayfs handle Google Docs, Sheets, and Slides in Finder?",
        a: "bayfs exports native Google Docs, Sheets, and Slides read-only as Markdown (.md), CSV (.csv), and plain text (.txt) so you can preview or inspect them cleanly without broken .gdoc stub files.",
      },
    ],
    related: [
      "/compare/google-drive-for-desktop/",
      "/compare/rclone/",
      "/use-cases/google-ai-ultra-30tb-nas/",
    ],
  },

  // =========================================================================
  // COMPARISON 1: bayfs vs rclone
  // =========================================================================
  {
    section: "compare",
    slug: "rclone",
    path: "/compare/rclone/",
    navLabel: "bayfs vs rclone",
    title: "bayfs vs rclone for Google Drive on macOS, Linux, and AI agents",
    description:
      "Honest architectural comparison between bayfs and rclone for mounting Google Drive, indexing 2 to 30 TB archives, and connecting Claude Code or Cursor safely.",
    h1: "bayfs vs rclone for Google Drive",
    lead:
      "rclone is the Swiss Army knife of cloud storage across 70+ backends. bayfs is purpose-built for one job: turning multi-terabyte Google Drive accounts into a fast, local-first NAS for macOS, Linux, and AI coding agents. Here is where each tool wins.",
    updated: "2026-12-10",
    blocks: [
      {
        heading: "Side-by-side comparison",
        table: {
          headers: ["Dimension", "bayfs", "rclone"],
          rows: [
            [
              "Cloud backends",
              "Google Drive only (single or multi-account pools)",
              "70+ backends (S3, B2, OneDrive, SFTP, Dropbox, Drive)",
            ],
            [
              "macOS mounting",
              "Native File Provider (--native) or kext-free loopback WebDAV",
              "Requires macFUSE (kext) or manual rclone serve webdav",
            ],
            [
              "Metadata index and search",
              "Local SQLite Changes API index; instant tree, audit, and dedupe",
              "Live VFS cache; recursive find or rg triggers remote fetches",
            ],
            [
              "AI coding agent interface",
              "18 stdio MCP tools, JSON CLI, and 2 Agent Skills",
              "None (shell commands over raw mount or CLI)",
            ],
            [
              "Blast radius and undo",
              "Isolated BayFS/ sandbox, read-only mount default, trash-only deletes, atomic rollback journal",
              "Live read-write sync or mount; rm and sync mistakes apply directly unless scripted",
            ],
            [
              "Terminal analytics",
              "Built-in 4-tab TUI (pooled health, storage treemap, duplicate review, guided OAuth)",
              "CLI flags and optional web GUI",
            ],
          ],
        },
      },
      {
        heading: "When rclone is the better choice",
        list: [
          "You manage storage across multiple cloud providers (S3, Backblaze B2, Cloudflare R2, OneDrive, SFTP) and want one CLI for all of them.",
          "You run automated, encrypted server-to-server backup jobs (rclone crypt and rclone sync) over cron or systemd.",
          "You need mature streaming flags fine-tuned for media servers like Plex or Jellyfin.",
        ],
      },
      {
        heading: "When bayfs is the better choice",
        list: [
          "You want to mount Google Drive on an Apple Silicon Mac without installing macFUSE or loosening kernel security.",
          "You pool multiple 2 to 30 TB Google Drive accounts (such as Google AI Ultra plus work Drive) and want instant SQLite storage treemaps, staleness audits, and cross-account MD5 deduplication.",
          "You connect Claude Code, Cursor, or Codex to Google Drive and need bounded reads, Git-like workspaces with diffs, folder isolation, and 1-click rollback instead of handing an LLM a raw rclone mount.",
        ],
      },
      {
        heading: "Using both together",
        paragraphs: [
          "Nothing stops you from keeping rclone for S3 and Backblaze backups while using bayfs for interactive Google Drive browsing, pooled storage hygiene, and AI agent MCP access. Because bayfs defaults to an isolated BayFS/ folder and reads Drive state incrementally via the Changes API, it coexists cleanly with existing rclone remotes.",
        ],
        code: {
          lang: "bash",
          content: `curl -fsSL https://bayfs.app/install.sh | sh
bayfs tui --setup
bayfs mount --all --native
claude mcp add bayfs -- bayfs mcp`,
        },
      },
    ],
    faqs: [
      {
        q: "Does bayfs support S3, OneDrive, or Dropbox like rclone?",
        a: "No. bayfs is intentionally focused on Google Drive so it can rely deeply on Google's incremental Changes API, native Docs/Sheets/Slides export, trash-only semantics, and drive.file folder isolation.",
      },
      {
        q: "Is bayfs faster than rclone mount for searching a 10 TB Drive?",
        a: "For listing trees, auditing sizes, finding MD5 duplicates, and filename search, yes: bayfs queries a local WAL-mode SQLite index with zero network calls. For bulk single-stream server transfers, rclone's mature multi-threaded copy engine remains strong.",
      },
    ],
    related: [
      "/use-cases/mount-google-drive-macos/",
      "/use-cases/claude-code-google-drive-mcp/",
      "/compare/google-drive-for-desktop/",
    ],
  },

  // =========================================================================
  // COMPARISON 2: bayfs vs Google Drive for desktop
  // =========================================================================
  {
    section: "compare",
    slug: "google-drive-for-desktop",
    path: "/compare/google-drive-for-desktop/",
    navLabel: "bayfs vs Drive for desktop",
    title: "bayfs vs Google Drive for desktop on macOS and Linux",
    description:
      "Compare bayfs with Google Drive for desktop on Linux support, multi-account storage pooling, AI agent MCP safety, terminal analytics, and OAuth privacy.",
    h1: "bayfs vs Google Drive for desktop",
    lead:
      "Google Drive for desktop works well for ordinary single-account consumer sync on macOS and Windows. It falls short the moment you add Linux machines, pool multiple 2 to 30 TB accounts, audit storage clutter, or let coding agents touch your files.",
    updated: "2026-12-10",
    blocks: [
      {
        heading: "Side-by-side comparison",
        table: {
          headers: ["Dimension", "bayfs", "Google Drive for desktop"],
          rows: [
            [
              "Linux support",
              "First-class CLI, TUI, MCP server, and WebDAV mount (GVfs / mount.davfs)",
              "No official Linux client",
            ],
            [
              "Default safety model",
              "Isolated BayFS/ folder (drive.file) and read-only mount default",
              "Full Drive account sync with live read-write access",
            ],
            [
              "AI coding agents",
              "18 stdio MCP tools, bounded reads, Git-like workspaces, rollback journals",
              "No MCP server; agents must crawl the live mount",
            ],
            [
              "Google Docs and Sheets",
              "Exports read-only as Markdown, CSV, and plain text",
              "Opens .gdoc/.gsheet web shortcut files in your browser",
            ],
            [
              "Multi-account analytics",
              "Pooled SQLite audit, DaisyDisk-style terminal treemap, cross-account MD5 dedupe",
              "No pooled treemap or cross-account duplicate finder",
            ],
            [
              "Setup friction",
              "One-time ~2 minute private Google Cloud Desktop OAuth setup",
              "Built-in Google sign-in",
            ],
          ],
        },
      },
      {
        heading: "When Google Drive for desktop is the better choice",
        list: [
          "You only use macOS or Windows for personal office work and want one-click Google sign-in without creating a Google Cloud OAuth Desktop client.",
          "You rely on double-clicking .gdoc and .gsheet files in Finder to launch them straight into Google Chrome.",
          "You want automatic background photo and Desktop/Documents folder mirroring.",
        ],
      },
      {
        heading: "When bayfs is the better choice",
        list: [
          "You work across both macOS laptops and Linux workstations or remote SSH servers and want one consistent open-source tool everywhere.",
          "You want to inspect where 10 TB or 30 TB of storage actually went using a fast local treemap and duplicate scanner.",
          "You use Claude Code, Cursor, or Codex and want safe, sandboxed Drive access with 1-click rollback instead of exposing your whole Drive folder to shell commands.",
          "You prefer open-source MIT software using your own private OAuth client with zero background proprietary daemon.",
        ],
      },
      {
        heading: "Try bayfs before changing anything",
        paragraphs: [
          "You do not need to uninstall Google Drive for desktop to try bayfs. Run the built-in 9 TB offline demo first, or connect an account in isolated BayFS/ mode so your existing Drive folders remain untouched.",
        ],
        code: {
          lang: "bash",
          content: `curl -fsSL https://bayfs.app/install.sh | sh
bayfs tui
# Press 'd' on the welcome screen for the 9 TB offline showcase`,
        },
      },
    ],
    faqs: [
      {
        q: "Can I run bayfs alongside Google Drive for desktop on the same Mac?",
        a: "Yes. bayfs registers its own File Provider domain (or mounts at any custom WebDAV folder) and stores its SQLite index separately, so it does not conflict with Google Drive for desktop.",
      },
      {
        q: "Why does bayfs ask for a one-time Google Cloud Desktop OAuth client?",
        a: "Using your own private OAuth client avoids third-party token brokers, avoids multi-thousand-dollar CASA audits, and gives your accounts dedicated Google Drive API rate limits. bayfs tui --setup guides you through it in about two minutes.",
      },
    ],
    related: [
      "/use-cases/mount-google-drive-macos/",
      "/use-cases/google-ai-ultra-30tb-nas/",
      "/compare/rclone/",
    ],
  },

  // =========================================================================
  // COMPARISON 3: 30 TB Google Drive + bayfs vs Home NAS (Synology / TrueNAS)
  // =========================================================================
  {
    section: "compare",
    slug: "synology-nas",
    path: "/compare/synology-nas/",
    navLabel: "bayfs vs Synology NAS",
    title: "30 TB Google Drive with bayfs vs buying a Synology or TrueNAS box",
    description:
      "Compare turning existing 2 to 30 TB Google Drive storage into a local-first NAS with bayfs against buying a physical 4-bay Synology or TrueNAS box, drives, power, and VPN setup.",
    h1: "30 TB Google Drive with bayfs vs buying a home NAS",
    lead:
      "Building a quiet 30 TB home NAS with redundancy easily crosses $1,000 before you configure remote VPN access or offsite backups. If you already pay for 2 TB to 30 TB of Google Drive through Google One or Google AI Ultra, bayfs turns that quota into an anywhere-mountable NAS with zero extra hardware.",
    updated: "2026-12-10",
    blocks: [
      {
        heading: "Side-by-side comparison",
        table: {
          headers: ["Dimension", "Google Drive + bayfs", "Physical Home NAS (Synology / TrueNAS)"],
          rows: [
            [
              "Upfront hardware",
              "$0 (uses existing 2 to 30 TB Google Drive quota)",
              "$450 to $700 enclosure + $600 to $1,000 in NAS drives + UPS",
            ],
            [
              "Remote access",
              "Works on any Mac or Linux machine over HTTPS with no port forwarding",
              "Requires Tailscale, WireGuard, or router configuration",
            ],
            [
              "Offsite durability",
              "Geo-redundant Google storage by default",
              "Single-house risk unless you pay for a second offsite backup",
            ],
            [
              "Local LAN speed",
              "Bounded by your internet connection (with local 2 GB read cache)",
              "Full 1 GbE to 10 GbE local throughput, even with internet offline",
            ],
            [
              "AI coding agent tools",
              "18 stdio MCP tools, SQLite metadata index, Git-like workspaces, 1-click undo",
              "SMB or NFS mounts only; no native MCP server or rollback journal",
            ],
            [
              "Ongoing noise and power",
              "Silent; zero extra electricity or failing disks to swap",
              "24/7 spinning drives, fan noise, and periodic drive replacements",
            ],
          ],
        },
      },
      {
        heading: "When a physical Synology or TrueNAS box is the better choice",
        list: [
          "You edit heavy 4K/8K RAW video directly off the share and need sustained 10 GbE local throughput.",
          "You require strict air-gapped or fully offline LAN ownership with zero cloud provider dependency.",
          "You self-host heavy Docker workloads, local NVR security camera recording, or local Plex transcoding on the NAS itself.",
        ],
      },
      {
        heading: "When bayfs + Google Drive is the better choice",
        list: [
          "You already pay for Google AI Ultra (30 TB) or Google One (2 to 10 TB) and want that storage mounted cleanly across your MacBook, Linux workstation, and cloud dev boxes.",
          "You travel or work from multiple locations and want Finder and Linux access without maintaining home power, hard drives, or dynamic DNS.",
          "You want AI coding agents to search archives, pull bounded workspaces, and clean up duplicates with dry-run previews and 1-click rollback.",
        ],
      },
      {
        heading: "Getting started in under three minutes",
        paragraphs: [
          "Install bayfs on your Mac or Linux machine, link your Google Drive accounts once, and mount your pooled storage.",
        ],
        code: {
          lang: "bash",
          content: `curl -fsSL https://bayfs.app/install.sh | sh
bayfs tui --setup
bayfs auth login ultra-30tb
bayfs mount --all --native`,
        },
      },
    ],
    faqs: [
      {
        q: "Does bayfs lock my files into a proprietary format?",
        a: "No. bayfs stores regular files and folders directly in your Google Drive. You can open them in Google Drive on the web, on mobile, or with any other Drive client at any time.",
      },
      {
        q: "What happens if my internet drops while using bayfs?",
        a: "Your local SQLite metadata index remains readable offline (tree listings, audits, and filename search still work), and any local Git-like workspace folders you pulled stay editable on disk until you reconnect and push.",
      },
    ],
    related: [
      "/use-cases/google-ai-ultra-30tb-nas/",
      "/compare/rclone/",
      "/use-cases/mount-google-drive-macos/",
    ],
  },
];
