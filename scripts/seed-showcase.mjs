#!/usr/bin/env node
/**
 * Seeds a realistic multi-terabyte, 3-account fake Google Drive dataset for
 * showcasing agentdrive's TUI (Overview, DaisyDisk Treemap, Hygiene & Plans,
 * Setup & Health) without consuming real disk space.
 *
 * Usage:
 *   node scripts/seed-showcase.mjs [dest-dir]
 */

import { execFileSync } from "node:child_process"
import { createHash } from "node:crypto"
import { existsSync, mkdirSync, rmSync, writeFileSync } from "node:fs"
import { dirname, join, resolve } from "node:path"
import { fileURLToPath } from "node:url"

const GB = 1024 ** 3
const MB = 1024 ** 2
const TB = 1024 ** 4

const NOW = new Date("2026-12-09T12:00:00Z").getTime()
function daysAgo(days) {
  return new Date(NOW - days * 86400 * 1000).toISOString()
}

function md5Hex(seed) {
  return createHash("md5").update(seed).digest("hex")
}

function makeMockBuilder(mockAccountDir, email, quotaLimit) {
  const blobsDir = join(mockAccountDir, "blobs")
  mkdirSync(blobsDir, { recursive: true })
  const rootId = `root_${email.replace(/[^a-z0-9]/gi, "").slice(0, 12).toLowerCase()}`
  const state = {
    root_id: rootId,
    quota: {
      email,
      display_name: email,
      limit: quotaLimit,
      usage: 0,
      usage_in_drive: 0,
      usage_in_drive_trash: 0,
    },
    files: {
      [rootId]: {
        id: rootId,
        name: "My Drive",
        mime_type: "application/vnd.google-apps.folder",
        size: 0,
        modified_time: daysAgo(1),
        trashed: false,
        owned_by_me: true,
      },
    },
    exports: {},
    changes: [],
    seq: 0,
  }

  function nextId(prefix) {
    state.seq += 1
    return `${prefix}_${String(state.seq).padStart(4, "0")}`
  }

  function folder(parentId, name, ageDays = 30) {
    const id = nextId("fld")
    const f = {
      id,
      name,
      mime_type: "application/vnd.google-apps.folder",
      size: 0,
      modified_time: daysAgo(ageDays),
      trashed: false,
      parents: [parentId || rootId],
      web_view_link: `https://drive.google.com/drive/folders/${id}`,
      owned_by_me: true,
    }
    state.files[id] = f
    return id
  }

  function virtualFile(parentId, name, mimeType, sizeBytes, opts = {}) {
    const id = nextId("fil")
    const md5 = opts.md5 || md5Hex(`${email}:${parentId}:${name}:${sizeBytes}`)
    const f = {
      id,
      name,
      mime_type: mimeType,
      size: Math.round(sizeBytes),
      md5,
      modified_time: daysAgo(opts.ageDays ?? 45),
      trashed: Boolean(opts.trashed),
      parents: [parentId || rootId],
      web_view_link: `https://drive.google.com/file/d/${id}/view`,
      shared: Boolean(opts.shared),
      owned_by_me: opts.ownedByMe ?? true,
    }
    state.files[id] = f
    if (opts.content !== undefined) {
      writeFileSync(join(blobsDir, id), opts.content, "utf8")
    } else {
      writeFileSync(join(blobsDir, id), `virtual-showcase-blob:${name}`, "utf8")
    }
    return id
  }

  function textFile(parentId, name, mimeType, content, opts = {}) {
    const buf = Buffer.from(content, "utf8")
    const md5 = opts.md5 || createHash("md5").update(buf).digest("hex")
    return virtualFile(parentId, name, mimeType, opts.displaySize ?? buf.length, {
      ...opts,
      md5,
      content,
    })
  }

  function googleDoc(parentId, name, nativeMime, exportMime, content, opts = {}) {
    const id = nextId("gdoc")
    const f = {
      id,
      name,
      mime_type: nativeMime,
      size: 0,
      modified_time: daysAgo(opts.ageDays ?? 12),
      trashed: Boolean(opts.trashed),
      parents: [parentId || rootId],
      web_view_link: `https://docs.google.com/document/d/${id}/edit`,
      shared: Boolean(opts.shared),
      owned_by_me: opts.ownedByMe ?? true,
    }
    state.files[id] = f
    state.exports[id] = { [exportMime]: content }
    return id
  }

  function save() {
    let inDrive = 0
    let inTrash = 0
    for (const f of Object.values(state.files)) {
      if (f.mime_type === "application/vnd.google-apps.folder") continue
      if (f.trashed) inTrash += f.size
      else inDrive += f.size
    }
    state.quota.usage_in_drive = inDrive
    state.quota.usage_in_drive_trash = inTrash
    state.quota.usage = inDrive + inTrash
    writeFileSync(join(mockAccountDir, "state.json"), JSON.stringify(state, null, 2), "utf8")
    return { rootId, inDrive, inTrash, count: Object.keys(state.files).length - 1 }
  }

  return { rootId, folder, virtualFile, textFile, googleDoc, save }
}

const here = dirname(fileURLToPath(import.meta.url))
const repoRoot = resolve(here, "..")
const destDir = resolve(process.argv[2] || "/tmp/agentdrive-showcase")
const binPath =
  process.env.AGENTDRIVE_BIN && existsSync(process.env.AGENTDRIVE_BIN)
    ? process.env.AGENTDRIVE_BIN
    : join(repoRoot, "bin", "agentdrive")

rmSync(destDir, { recursive: true, force: true })
const cfgDir = join(destDir, "config")
const dataDir = join(destDir, "data")
const mockDir = join(destDir, "mock")
mkdirSync(cfgDir, { recursive: true })
mkdirSync(dataDir, { recursive: true })
mkdirSync(mockDir, { recursive: true })

// Shared MD5 hashes for realistic intra-account AND cross-account duplicates.
const MD5_KEYNOTE = md5Hex("dup-keynote-4k-master-2026")
const MD5_WALKTHROUGH = md5Hex("dup-product-walkthrough-final")
const MD5_MBP_BACKUP = md5Hex("dup-macbookpro-m3-2025-dmg")
const MD5_VISION_FRAMES = md5Hex("dup-vision-encoder-frames-tar")
const MD5_INVOICE = md5Hex("dup-invoice-cloudcompute-0142")
const MD5_ICELAND_RAW = md5Hex("dup-iceland-drone-raw-tar")

// ============================================================================
// 1. personal (2 TB Google AI Pro — AgentDrive/ sandbox, ~1.48 TB used, 74%)
// ============================================================================
const p = makeMockBuilder(join(mockDir, "personal"), "alex.chen@gmail.com", 2 * TB)
const pRoot = p.folder(p.rootId, "AgentDrive", 2)

// Video_Projects/ (~542 GB)
const pVideo = p.folder(pRoot, "Video_Projects", 8)
const pLaunch = p.folder(pVideo, "2026_Launch_Film", 12)
p.virtualFile(pLaunch, "Launch_Keynote_4K_ProRes.mov", "video/quicktime", 114 * GB, {
  ageDays: 18,
  md5: MD5_KEYNOTE,
  shared: true,
})
p.virtualFile(pLaunch, "Studio_B_Roll_A7S3.mov", "video/quicktime", 68 * GB, { ageDays: 24 })
p.virtualFile(pLaunch, "Product_Walkthrough_Final.mp4", "video/mp4", 44 * GB, {
  ageDays: 11,
  md5: MD5_WALKTHROUGH,
  shared: true,
})
p.virtualFile(pLaunch, "Audio_Master_Stems.wav", "audio/wav", 22 * GB, { ageDays: 14 })

const pPodcast = p.folder(pVideo, "Podcast_Season_4", 40)
p.virtualFile(pPodcast, "Ep14_Multicam_Raw.mov", "video/quicktime", 64 * GB, { ageDays: 42 })
p.virtualFile(pPodcast, "Ep13_Multicam_Raw.mov", "video/quicktime", 56 * GB, { ageDays: 71 })
p.virtualFile(pPodcast, "Ep12_Final_Cut.mp4", "video/mp4", 42 * GB, { ageDays: 108 })

const pExports = p.folder(pVideo, "Old_Exports", 150)
p.virtualFile(pExports, "Copy of Product_Walkthrough_Final.mp4", "video/mp4", 44 * GB, {
  ageDays: 10,
  md5: MD5_WALKTHROUGH,
})
p.virtualFile(pExports, "2024_Conference_Keynote_RAW.mov", "video/quicktime", 88 * GB, {
  ageDays: 680,
})

// ML_Datasets/ (~386 GB)
const pML = p.folder(pRoot, "ML_Datasets", 9)
const pTeleop = p.folder(pML, "Robotics_Teleop", 9)
p.virtualFile(pTeleop, "aloha_episodes_v3.parquet", "application/octet-stream", 86 * GB, { ageDays: 9 })
p.virtualFile(pTeleop, "vision_encoder_frames.tar.gz", "application/gzip", 66 * GB, {
  ageDays: 38,
  md5: MD5_VISION_FRAMES,
})
p.virtualFile(pTeleop, "eval_rollouts_2026.hdf5", "application/octet-stream", 42 * GB, { ageDays: 21 })

const pCkpt = p.folder(pML, "Checkpoints", 62)
p.virtualFile(pCkpt, "llama3_8b_lora_sft_ep4.safetensors", "application/octet-stream", 58 * GB, { ageDays: 62 })
p.virtualFile(pCkpt, "whisper_v3_finetuned.bin", "application/octet-stream", 44 * GB, { ageDays: 140 })
p.virtualFile(pCkpt, "diffusion_policy_v1_old.pt", "application/octet-stream", 26 * GB, { ageDays: 560 })

const pAudio = p.folder(pML, "Audio_Corpus", 95)
p.virtualFile(pAudio, "podcast_transcripts_wav.tar", "application/x-tar", 41 * GB, { ageDays: 215 })
p.virtualFile(pAudio, "eval_clips_24khz.zip", "application/zip", 23 * GB, { ageDays: 95 })

// Photos_Archive/ (~264 GB)
const pPhotos = p.folder(pRoot, "Photos_Archive", 132)
const pJapan = p.folder(pPhotos, "2025_Japan_A7IV_RAW", 132)
p.virtualFile(pJapan, "Kyoto_Autumn_ARW_Batch1.zip", "application/zip", 62 * GB, { ageDays: 135 })
p.virtualFile(pJapan, "Tokyo_Street_ARW_Batch2.zip", "application/zip", 56 * GB, { ageDays: 132 })

const pIceland = p.folder(pPhotos, "2024_Iceland_Drone", 510)
p.virtualFile(pIceland, "DJI_Mavic3_Pro_DNG.tar", "application/x-tar", 54 * GB, {
  ageDays: 520,
  md5: MD5_ICELAND_RAW,
  shared: true,
})
p.virtualFile(pIceland, "Highlights_Edited_TIFF.zip", "application/zip", 30 * GB, { ageDays: 505 })

const pPhone = p.folder(pPhotos, "2023_Phone_Exports", 820)
p.virtualFile(pPhone, "iPhone_15_Pro_Originals.zip", "application/zip", 62 * GB, { ageDays: 820 })

// Backups/ (~194 GB — huge 92 GB exact duplicate!)
const pBackups = p.folder(pRoot, "Backups", 180)
p.virtualFile(pBackups, "MacBookPro_M3_2025.dmg", "application/x-apple-diskimage", 92 * GB, {
  ageDays: 180,
  md5: MD5_MBP_BACKUP,
})
p.virtualFile(pBackups, "MacBookPro_M3_2025 (1).dmg", "application/x-apple-diskimage", 92 * GB, {
  ageDays: 179,
  md5: MD5_MBP_BACKUP,
})
p.virtualFile(pBackups, "Docker_Volumes_2023.tar.gz", "application/gzip", 10 * GB, { ageDays: 940 })
p.folder(pBackups, "Unused_Archive_2022", 1100)

// Design_And_Docs/ (~72 GB + rich readable Google Docs/Sheets/Slides)
const pDocs = p.folder(pRoot, "Design_And_Docs", 6)
p.virtualFile(pDocs, "3D_Blender_Product_Scenes.zip", "application/zip", 44 * GB, { ageDays: 54 })
p.virtualFile(pDocs, "Brand_Kit_Figma_Exports.zip", "application/zip", 28 * GB, {
  ageDays: 88,
  shared: true,
})
p.googleDoc(
  pDocs,
  "Architecture_RFC_2026",
  "application/vnd.google-apps.document",
  "text/markdown",
  `# Architecture RFC: Local-First Cloud Storage for Agents

## Summary
Keep directory metadata in local WAL-mode SQLite synced via the Drive Changes API so AI agents never trigger recursive network search storms.

## Safety Boundaries
- Default OAuth scope is \`drive.file\` rooted at \`AgentDrive/\`.
- Bulk reorganisation compiles to a strict declarative \`plan.json\`.
- Every applied plan writes an atomic rollback journal.

## Storage Pool Status
- \`personal\`: 2 TB Google AI Pro (74% utilised)
- \`studio-5tb\`: 5 TB Gemini Ultra (63% utilised)
- \`work\`: 2 TB Team Drive (read-only)
`,
  { ageDays: 5, shared: true },
)
p.googleDoc(
  pDocs,
  "Q1_Cloud_Spend_2026",
  "application/vnd.google-apps.spreadsheet",
  "text/csv",
  `month,provider,plan,cost_usd,quota_tb
2026-01,Google One,AI Pro Personal,19.99,2
2026-01,Google One,Gemini Ultra Studio,124.99,5
2026-02,Google One,AI Pro Personal,19.99,2
2026-02,Google One,Gemini Ultra Studio,124.99,5
2026-03,AWS S3,Glacier Archive,41.20,1.4
`,
  { ageDays: 7 },
)
p.googleDoc(
  pDocs,
  "Product_Roadmap_Deck",
  "application/vnd.google-apps.presentation",
  "text/plain",
  `Slide 1: agentdrive 2026 Roadmap
Slide 2: Instant SQLite Metadata Index + Pooled Health Audits
Slide 3: Native macOS File Provider & Linux WebDAV Mounts
Slide 4: Strict Declarative Reorganisation + 1-Click Rollback
`,
  { ageDays: 19 },
)

const pTax = p.folder(pDocs, "Tax_2025", 120)
const invoiceText = "INVOICE #2026-0142\nVendor: CloudCompute Pty Ltd\nDate: 2026-02-15\nAmount: USD $420.00\n"
p.textFile(pTax, "2026-02-15-cloudcompute-invoice.pdf", "application/pdf", invoiceText, {
  ageDays: 90,
  displaySize: 2.1 * MB,
  md5: MD5_INVOICE,
})
p.textFile(pTax, "Receipt_GPU_Cluster_Jan.pdf", "application/pdf", "GPU Cluster Receipt - $840.00\n", {
  ageDays: 115,
  displaySize: 1.8 * MB,
})

// Messy root loose files, clutter, duplicate PDF, colliding filenames, empty dir
p.textFile(pRoot, "Copy of Scan_Invoice_0142.pdf", "application/pdf", invoiceText, {
  ageDays: 89,
  displaySize: 2.1 * MB,
  md5: MD5_INVOICE,
})
p.textFile(pRoot, "Screenshot 2026-03-14 at 10.12.01.png", "image/png", "png-screenshot-data", {
  ageDays: 45,
  displaySize: 4.8 * MB,
})
p.textFile(pRoot, "IMG_4821.jpg", "image/jpeg", "jpeg-photo-data", {
  ageDays: 78,
  displaySize: 9.2 * MB,
})
p.textFile(pRoot, "Q4_Budget.csv", "text/csv", "month,budget_usd\n2025-11,4200\n2025-12,4800\n", {
  ageDays: 110,
  displaySize: 18 * 1024,
})
p.textFile(pRoot, "Q4_Budget.csv", "text/csv", "month,budget_usd\n2026-01,5100\n2026-02,5400\n", {
  ageDays: 32,
  displaySize: 22 * 1024,
})
p.textFile(
  pRoot,
  "notes_sync_architecture.md",
  "text/markdown",
  `# Sync Architecture Notes

- Incremental \`Changes API\` cursor keeps \`index.db\` fresh in <200 ms.
- Avoid downloading large video blobs during triage; deduplicate via Drive MD5 hashes.
- Reclaim ~136 GB of exact duplicates on \`personal\` and 180 GB cross-account duplicates on \`studio-5tb\`.
`,
  { ageDays: 3 },
)
p.googleDoc(
  pRoot,
  "Untitled document",
  "application/vnd.google-apps.document",
  "text/markdown",
  `# Scratchpad: Q2 Priorities\n\n1. Clean up duplicate 4K ProRes exports\n2. Consolidate MacBook backups\n3. Move receipts into /Design_And_Docs/Tax_2025\n`,
  { ageDays: 22 },
)
p.folder(pRoot, "Temp_Scratch_2023", 960)

// Trashed items (~86 GB recoverable in Trash!)
p.virtualFile(pRoot, "Old_FinalCut_Render_Cache.dmg", "application/x-apple-diskimage", 54 * GB, {
  ageDays: 25,
  trashed: true,
})
p.virtualFile(pRoot, "Unsorted_Raw_Clips_2024.mov", "video/quicktime", 32 * GB, {
  ageDays: 19,
  trashed: true,
})

const pRes = p.save()

// ============================================================================
// 2. studio-5tb (5 TB Gemini Ultra — full rw, ~3.16 TB used + 112 GB Trash)
// ============================================================================
const s = makeMockBuilder(join(mockDir, "studio-5tb"), "alex.studio@gmail.com", 5 * TB)

const sRaw = s.folder(s.rootId, "Raw_Footage_Archive", 16)
s.virtualFile(sRaw, "Launch_Keynote_4K_ProRes.mov", "video/quicktime", 114 * GB, {
  ageDays: 18,
  md5: MD5_KEYNOTE, // Cross-account duplicate with personal!
  shared: true,
})
s.virtualFile(sRaw, "Documentary_Shoot_Day1_RED.mov", "video/quicktime", 420 * GB, { ageDays: 65 })
s.virtualFile(sRaw, "Documentary_Shoot_Day2_RED.mov", "video/quicktime", 385 * GB, { ageDays: 64 })
s.virtualFile(sRaw, "Studio_Interviews_2025_Master.mov", "video/quicktime", 340 * GB, {
  ageDays: 290,
  shared: true,
})
s.virtualFile(sRaw, "2023_Summit_Multicam_Archive.mov", "video/quicktime", 310 * GB, { ageDays: 840 })

const sTrain = s.folder(s.rootId, "Training_Corpora", 34)
s.virtualFile(sTrain, "vision_encoder_frames.tar.gz", "application/gzip", 66 * GB, {
  ageDays: 38,
  md5: MD5_VISION_FRAMES, // Cross-account duplicate with personal!
})
s.virtualFile(sTrain, "web_code_dedup_2025.parquet", "application/octet-stream", 460 * GB, { ageDays: 145 })
s.virtualFile(sTrain, "multimodal_eval_suite_v4.tar", "application/x-tar", 295 * GB, { ageDays: 82 })
s.virtualFile(sTrain, "speech_benchmark_raw_2024.tar.gz", "application/gzip", 190 * GB, { ageDays: 580 })

const sClients = s.folder(s.rootId, "Client_Deliverables", 28)
s.virtualFile(sClients, "Acme_2026_Campaign_Masters.zip", "application/zip", 240 * GB, {
  ageDays: 28,
  shared: true,
})
s.virtualFile(sClients, "DJI_Mavic3_Pro_DNG.tar", "application/x-tar", 54 * GB, {
  ageDays: 520,
  md5: MD5_ICELAND_RAW, // Cross-account duplicate with personal!
})
s.virtualFile(sClients, "Northstar_Brand_Film_4K.mov", "video/quicktime", 185 * GB, {
  ageDays: 195,
  shared: true,
})
s.virtualFile(sClients, "Legacy_Client_Exports_2023.zip", "application/zip", 105 * GB, { ageDays: 910 })
s.folder(s.rootId, "Empty_Exports_2024", 620)

// Trashed items on studio-5tb (~112 GB)
s.virtualFile(s.rootId, "Failed_Transcode_Temp.mov", "video/quicktime", 112 * GB, {
  ageDays: 12,
  trashed: true,
})

const sRes = s.save()

// ============================================================================
// 3. work (2 TB Team Drive — readonly ro, ~390 GB used, 20%)
// ============================================================================
const w = makeMockBuilder(join(mockDir, "work"), "alex@acme.dev", 2 * TB)

const wEng = w.folder(w.rootId, "Engineering", 10)
w.googleDoc(
  wEng,
  "Engineering_Handbook",
  "application/vnd.google-apps.document",
  "text/markdown",
  `# Acme Engineering Handbook\n\n- Naming convention: \`YYYY-MM-DD-kebab-case\`\n- Store financial records in \`/Finance/YYYY/\`\n- Keep raw datasets immutable; archive snapshots before pruning.\n`,
  { ageDays: 14, shared: true },
)
w.virtualFile(wEng, "LoadTest_Traces_2025.tar.gz", "application/gzip", 148 * GB, { ageDays: 230 })
w.virtualFile(wEng, "CI_Build_Cache_Snapshot.zip", "application/zip", 112 * GB, { ageDays: 410 })

const wDesign = w.folder(w.rootId, "Product_Design", 19)
w.virtualFile(wDesign, "Design_System_v4_Assets.zip", "application/zip", 82 * GB, { ageDays: 52, shared: true })
w.virtualFile(wDesign, "Customer_Interviews_2025.mov", "video/quicktime", 48 * GB, { ageDays: 185, shared: true })
w.googleDoc(
  w.rootId,
  "Q4_OKRs_2026",
  "application/vnd.google-apps.document",
  "text/markdown",
  `# Q4 2026 OKRs\n\n1. Cut Drive storage waste by 30% across engineering teams\n2. Roll out isolated agentdrive MCP workspaces\n`,
  { ageDays: 6, shared: true },
)

const wRes = w.save()

// ============================================================================
// Write agentdrive config.json and run real `agentdrive sync --all` into SQLite
// ============================================================================
const config = {
  version: 1,
  default_account: "personal",
  default_client: "mock",
  clients: {},
  accounts: {
    personal: {
      name: "personal",
      email: "alex.chen@gmail.com",
      client_name: "mock",
      mode: "agent-disk",
      access: "rw",
      root_folder_id: pRoot,
      root_folder_name: "AgentDrive",
      created_at: daysAgo(120),
    },
    "studio-5tb": {
      name: "studio-5tb",
      email: "alex.studio@gmail.com",
      client_name: "mock",
      mode: "full",
      access: "rw",
      root_folder_id: sRes.rootId,
      root_folder_name: "My Drive",
      created_at: daysAgo(90),
    },
    work: {
      name: "work",
      email: "alex@acme.dev",
      client_name: "mock",
      mode: "readonly",
      access: "ro",
      root_folder_id: wRes.rootId,
      root_folder_name: "My Drive",
      created_at: daysAgo(60),
    },
  },
}

writeFileSync(join(cfgDir, "config.json"), JSON.stringify(config, null, 2) + "\n", "utf8")

const env = {
  ...process.env,
  AGENTDRIVE_CONFIG_DIR: cfgDir,
  AGENTDRIVE_DATA_DIR: dataDir,
  AGENTDRIVE_MOCK_DIR: mockDir,
}

execFileSync(binPath, ["sync", "--all", "--full", "--json"], { env, encoding: "utf8" })

console.log(
  JSON.stringify(
    {
      dest_dir: destDir,
      config_dir: cfgDir,
      data_dir: dataDir,
      mock_dir: mockDir,
      accounts: {
        personal: { items: pRes.count, in_drive_gb: Math.round(pRes.inDrive / GB), in_trash_gb: Math.round(pRes.inTrash / GB) },
        "studio-5tb": { items: sRes.count, in_drive_gb: Math.round(sRes.inDrive / GB), in_trash_gb: Math.round(sRes.inTrash / GB) },
        work: { items: wRes.count, in_drive_gb: Math.round(wRes.inDrive / GB), in_trash_gb: Math.round(wRes.inTrash / GB) },
      },
    },
    null,
    2,
  ),
)
