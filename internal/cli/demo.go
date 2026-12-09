package cli

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cheese-zj/bayfs/internal/config"
	"github.com/cheese-zj/bayfs/internal/drive"
	"github.com/cheese-zj/bayfs/internal/index"
	"github.com/spf13/cobra"
)

func newDemoCmd(st *rootState) *cobra.Command {
	demoCmd := &cobra.Command{
		Use:   "demo",
		Short: "Seed an offline realistic multi-account Drive sandbox for testing and NAS demos",
	}

	var scenario string
	seedCmd := &cobra.Command{
		Use:   "seed <dir>",
		Short: "Create a realistic multi-account Drive sandbox at <dir> (zero OAuth or network needed)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			baseDir, err := filepath.Abs(args[0])
			if err != nil {
				return err
			}
			if err := os.MkdirAll(baseDir, 0o755); err != nil {
				return err
			}

			if strings.EqualFold(strings.TrimSpace(scenario), "showcase") {
				return runShowcaseDemoSeed(st, cmd, baseDir)
			}
			return runClassicDemoSeed(st, cmd, baseDir, scenario)
		},
	}
	seedCmd.Flags().StringVar(&scenario, "scenario", "showcase", "Scenario preset: showcase (9 TB 3-account NAS), messy, or hard")
	demoCmd.AddCommand(seedCmd)
	return demoCmd
}

func demoMD5(seed string) string {
	sum := md5.Sum([]byte(seed))
	return hex.EncodeToString(sum[:])
}

func runShowcaseDemoSeed(st *rootState, cmd *cobra.Command, baseDir string) error {
	const (
		KB int64 = 1024
		MB int64 = 1024 * 1024
		GB int64 = 1024 * 1024 * 1024
		TB int64 = 1024 * 1024 * 1024 * 1024
	)

	cfgDir := filepath.Join(baseDir, "config")
	dataDir := filepath.Join(baseDir, "data")
	mockDir := filepath.Join(baseDir, "mock")

	// Start clean when reseeding an existing directory.
	_ = os.RemoveAll(cfgDir)
	_ = os.RemoveAll(dataDir)
	_ = os.RemoveAll(mockDir)

	paths := config.Paths{ConfigDir: cfgDir, DataDir: dataDir}
	if err := paths.EnsureDirs(); err != nil {
		return err
	}

	ctx := context.Background()
	now := time.Now().UTC()
	daysAgo := func(days int) time.Time {
		return now.Add(-time.Duration(days) * 24 * time.Hour)
	}

	md5Keynote := demoMD5("dup-keynote-4k-master-2026")
	md5Walkthrough := demoMD5("dup-product-walkthrough-final")
	md5MBPBackup := demoMD5("dup-macbookpro-m3-2025-dmg")
	md5VisionFrames := demoMD5("dup-vision-encoder-frames-tar")
	md5Invoice := demoMD5("dup-invoice-cloudcompute-0142")
	md5IcelandRaw := demoMD5("dup-iceland-drone-raw-tar")

	// 1. personal (2 TB Google AI Pro — isolated BayFS/ sandbox, ~1.42 TB in Drive + 86 GB Trash)
	pMock, err := drive.InitLocalMockBackend(filepath.Join(mockDir, "personal"), "alex.chen@gmail.com", 2*TB)
	if err != nil {
		return err
	}
	pRoot, err := pMock.EnsureFolder(ctx, "root", config.DefaultRootFolderName)
	if err != nil {
		return err
	}

	// Video_Projects/ (~542 GB)
	pVideo, _ := pMock.EnsureFolder(ctx, pRoot.ID, "Video_Projects")
	pLaunch, _ := pMock.EnsureFolder(ctx, pVideo.ID, "2026_Launch_Film")
	_, _ = pMock.SeedRichFile(pLaunch.ID, "Launch_Keynote_4K_ProRes.mov", "video/quicktime", drive.MockSeedMeta{
		Size: 114 * GB, MD5: md5Keynote, ModifiedTime: daysAgo(18), Shared: true,
	})
	_, _ = pMock.SeedRichFile(pLaunch.ID, "Studio_B_Roll_A7S3.mov", "video/quicktime", drive.MockSeedMeta{
		Size: 68 * GB, ModifiedTime: daysAgo(24),
	})
	_, _ = pMock.SeedRichFile(pLaunch.ID, "Product_Walkthrough_Final.mp4", "video/mp4", drive.MockSeedMeta{
		Size: 44 * GB, MD5: md5Walkthrough, ModifiedTime: daysAgo(11), Shared: true,
	})
	_, _ = pMock.SeedRichFile(pLaunch.ID, "Audio_Master_Stems.wav", "audio/wav", drive.MockSeedMeta{
		Size: 22 * GB, ModifiedTime: daysAgo(14),
	})

	pPodcast, _ := pMock.EnsureFolder(ctx, pVideo.ID, "Podcast_Season_4")
	_, _ = pMock.SeedRichFile(pPodcast.ID, "Ep14_Multicam_Raw.mov", "video/quicktime", drive.MockSeedMeta{Size: 64 * GB, ModifiedTime: daysAgo(42)})
	_, _ = pMock.SeedRichFile(pPodcast.ID, "Ep13_Multicam_Raw.mov", "video/quicktime", drive.MockSeedMeta{Size: 56 * GB, ModifiedTime: daysAgo(71)})
	_, _ = pMock.SeedRichFile(pPodcast.ID, "Ep12_Final_Cut.mp4", "video/mp4", drive.MockSeedMeta{Size: 42 * GB, ModifiedTime: daysAgo(108)})

	pExports, _ := pMock.EnsureFolder(ctx, pVideo.ID, "Old_Exports")
	_, _ = pMock.SeedRichFile(pExports.ID, "Copy of Product_Walkthrough_Final.mp4", "video/mp4", drive.MockSeedMeta{
		Size: 44 * GB, MD5: md5Walkthrough, ModifiedTime: daysAgo(10),
	})
	_, _ = pMock.SeedRichFile(pExports.ID, "2024_Conference_Keynote_RAW.mov", "video/quicktime", drive.MockSeedMeta{
		Size: 88 * GB, ModifiedTime: daysAgo(680),
	})

	// ML_Datasets/ (~386 GB)
	pML, _ := pMock.EnsureFolder(ctx, pRoot.ID, "ML_Datasets")
	pTeleop, _ := pMock.EnsureFolder(ctx, pML.ID, "Robotics_Teleop")
	_, _ = pMock.SeedRichFile(pTeleop.ID, "aloha_episodes_v3.parquet", "application/octet-stream", drive.MockSeedMeta{Size: 86 * GB, ModifiedTime: daysAgo(9)})
	_, _ = pMock.SeedRichFile(pTeleop.ID, "vision_encoder_frames.tar.gz", "application/gzip", drive.MockSeedMeta{Size: 66 * GB, MD5: md5VisionFrames, ModifiedTime: daysAgo(38)})
	_, _ = pMock.SeedRichFile(pTeleop.ID, "eval_rollouts_2026.hdf5", "application/octet-stream", drive.MockSeedMeta{Size: 42 * GB, ModifiedTime: daysAgo(21)})

	pCkpt, _ := pMock.EnsureFolder(ctx, pML.ID, "Checkpoints")
	_, _ = pMock.SeedRichFile(pCkpt.ID, "llama3_8b_lora_sft_ep4.safetensors", "application/octet-stream", drive.MockSeedMeta{Size: 58 * GB, ModifiedTime: daysAgo(62)})
	_, _ = pMock.SeedRichFile(pCkpt.ID, "whisper_v3_finetuned.bin", "application/octet-stream", drive.MockSeedMeta{Size: 44 * GB, ModifiedTime: daysAgo(140)})
	_, _ = pMock.SeedRichFile(pCkpt.ID, "diffusion_policy_v1_old.pt", "application/octet-stream", drive.MockSeedMeta{Size: 26 * GB, ModifiedTime: daysAgo(560)})

	pAudio, _ := pMock.EnsureFolder(ctx, pML.ID, "Audio_Corpus")
	_, _ = pMock.SeedRichFile(pAudio.ID, "podcast_transcripts_wav.tar", "application/x-tar", drive.MockSeedMeta{Size: 41 * GB, ModifiedTime: daysAgo(215)})
	_, _ = pMock.SeedRichFile(pAudio.ID, "eval_clips_24khz.zip", "application/zip", drive.MockSeedMeta{Size: 23 * GB, ModifiedTime: daysAgo(95)})

	// Photos_Archive/ (~264 GB)
	pPhotos, _ := pMock.EnsureFolder(ctx, pRoot.ID, "Photos_Archive")
	pJapan, _ := pMock.EnsureFolder(ctx, pPhotos.ID, "2025_Japan_A7IV_RAW")
	_, _ = pMock.SeedRichFile(pJapan.ID, "Kyoto_Autumn_ARW_Batch1.zip", "application/zip", drive.MockSeedMeta{Size: 62 * GB, ModifiedTime: daysAgo(135)})
	_, _ = pMock.SeedRichFile(pJapan.ID, "Tokyo_Street_ARW_Batch2.zip", "application/zip", drive.MockSeedMeta{Size: 56 * GB, ModifiedTime: daysAgo(132)})

	pIceland, _ := pMock.EnsureFolder(ctx, pPhotos.ID, "2024_Iceland_Drone")
	_, _ = pMock.SeedRichFile(pIceland.ID, "DJI_Mavic3_Pro_DNG.tar", "application/x-tar", drive.MockSeedMeta{
		Size: 54 * GB, MD5: md5IcelandRaw, ModifiedTime: daysAgo(520), Shared: true,
	})
	_, _ = pMock.SeedRichFile(pIceland.ID, "Highlights_Edited_TIFF.zip", "application/zip", drive.MockSeedMeta{Size: 30 * GB, ModifiedTime: daysAgo(505)})

	pPhone, _ := pMock.EnsureFolder(ctx, pPhotos.ID, "2023_Phone_Exports")
	_, _ = pMock.SeedRichFile(pPhone.ID, "iPhone_15_Pro_Originals.zip", "application/zip", drive.MockSeedMeta{Size: 62 * GB, ModifiedTime: daysAgo(820)})

	// Backups/ (~194 GB — 92 GB exact duplicate!)
	pBackups, _ := pMock.EnsureFolder(ctx, pRoot.ID, "Backups")
	_, _ = pMock.SeedRichFile(pBackups.ID, "MacBookPro_M3_2025.dmg", "application/x-apple-diskimage", drive.MockSeedMeta{
		Size: 92 * GB, MD5: md5MBPBackup, ModifiedTime: daysAgo(180),
	})
	_, _ = pMock.SeedRichFile(pBackups.ID, "MacBookPro_M3_2025 (1).dmg", "application/x-apple-diskimage", drive.MockSeedMeta{
		Size: 92 * GB, MD5: md5MBPBackup, ModifiedTime: daysAgo(179),
	})
	_, _ = pMock.SeedRichFile(pBackups.ID, "Docker_Volumes_2023.tar.gz", "application/gzip", drive.MockSeedMeta{Size: 10 * GB, ModifiedTime: daysAgo(940)})
	_, _ = pMock.EnsureFolder(ctx, pBackups.ID, "Unused_Archive_2022")

	// Design_And_Docs/ (~72 GB + readable Google Docs/Sheets/Slides)
	pDocs, _ := pMock.EnsureFolder(ctx, pRoot.ID, "Design_And_Docs")
	_, _ = pMock.SeedRichFile(pDocs.ID, "3D_Blender_Product_Scenes.zip", "application/zip", drive.MockSeedMeta{Size: 44 * GB, ModifiedTime: daysAgo(54)})
	_, _ = pMock.SeedRichFile(pDocs.ID, "Brand_Kit_Figma_Exports.zip", "application/zip", drive.MockSeedMeta{Size: 28 * GB, ModifiedTime: daysAgo(88), Shared: true})
	_, _ = pMock.SeedRichGoogleDoc(pDocs.ID, "Architecture_RFC_2026", drive.MimeGoogleDoc, "text/markdown",
		"# Architecture RFC: Local-First Cloud NAS for Machines & Agents\n\n## Summary\nKeep directory metadata in local WAL-mode SQLite synced via the Drive Changes API so mounts and AI agents never trigger recursive download storms.\n\n## Safety Boundaries\n- Default OAuth scope is `drive.file` rooted at `BayFS/`.\n- Bulk reorganisation compiles to a strict declarative `plan.json`.\n- Every applied plan writes an atomic rollback journal.\n",
		daysAgo(5), true)
	_, _ = pMock.SeedRichGoogleDoc(pDocs.ID, "Q1_Cloud_Spend_2026", drive.MimeGoogleSheet, "text/csv",
		"month,provider,plan,cost_usd,quota_tb\n2026-01,Google One,AI Pro Personal,19.99,2\n2026-01,Google One,Gemini Ultra Studio,124.99,5\n2026-02,Google One,AI Pro Personal,19.99,2\n2026-02,Google One,Gemini Ultra Studio,124.99,5\n",
		daysAgo(7), false)
	_, _ = pMock.SeedRichGoogleDoc(pDocs.ID, "Product_Roadmap_Deck", drive.MimeGoogleSlides, "text/plain",
		"Slide 1: bayfs 2026 Roadmap\nSlide 2: Multi-Account 9 TB Pool + Local SQLite Index\nSlide 3: Native macOS File Provider & Linux WebDAV Mounts\nSlide 4: Safe MCP Server + 1-Click Atomic Rollback\n",
		daysAgo(19), false)

	pTax, _ := pMock.EnsureFolder(ctx, pDocs.ID, "Tax_2025")
	invoiceText := "INVOICE #2026-0142\nVendor: CloudCompute Pty Ltd\nDate: 2026-02-15\nAmount: USD $420.00\n"
	_, _ = pMock.SeedRichFile(pTax.ID, "2026-02-15-cloudcompute-invoice.pdf", "application/pdf", drive.MockSeedMeta{
		Size: 2*MB + 100*KB, MD5: md5Invoice, ModifiedTime: daysAgo(90), Content: invoiceText,
	})
	_, _ = pMock.SeedRichFile(pTax.ID, "Receipt_GPU_Cluster_Jan.pdf", "application/pdf", drive.MockSeedMeta{
		Size: 1*MB + 800*KB, ModifiedTime: daysAgo(115), Content: "GPU Cluster Receipt - $840.00\n",
	})

	// Messy root files, clutter, duplicate PDF, colliding Q4_Budget.csv, empty folder, Trash
	_, _ = pMock.SeedRichFile(pRoot.ID, "Copy of Scan_Invoice_0142.pdf", "application/pdf", drive.MockSeedMeta{
		Size: 2*MB + 100*KB, MD5: md5Invoice, ModifiedTime: daysAgo(89), Content: invoiceText,
	})
	_, _ = pMock.SeedRichFile(pRoot.ID, "Screenshot 2026-03-14 at 10.12.01.png", "image/png", drive.MockSeedMeta{
		Size: 4*MB + 800*KB, ModifiedTime: daysAgo(45), Content: "png-screenshot-data",
	})
	_, _ = pMock.SeedRichFile(pRoot.ID, "IMG_4821.jpg", "image/jpeg", drive.MockSeedMeta{
		Size: 9*MB + 200*KB, ModifiedTime: daysAgo(78), Content: "jpeg-photo-data",
	})
	_, _ = pMock.SeedRichFile(pRoot.ID, "Q4_Budget.csv", "text/csv", drive.MockSeedMeta{
		Size: 18 * KB, ModifiedTime: daysAgo(110), Content: "month,budget_usd\n2025-11,4200\n2025-12,4800\n",
	})
	_, _ = pMock.SeedRichFile(pRoot.ID, "Q4_Budget.csv", "text/csv", drive.MockSeedMeta{
		Size: 22 * KB, ModifiedTime: daysAgo(32), Content: "month,budget_usd\n2026-01,5100\n2026-02,5400\n",
	})
	_, _ = pMock.SeedRichFile(pRoot.ID, "notes_sync_architecture.md", "text/markdown", drive.MockSeedMeta{
		ModifiedTime: daysAgo(3),
		Content:      "# Sync Architecture Notes\n\n- Incremental Changes API keeps index.db fresh in milliseconds.\n- Mount all 3 accounts as a local-first NAS on macOS or Linux.\n- Reclaim 370 GB of exact duplicates without downloading a byte.\n",
	})
	_, _ = pMock.SeedRichGoogleDoc(pRoot.ID, "Untitled document", drive.MimeGoogleDoc, "text/markdown",
		"# Scratchpad: Q2 Priorities\n\n1. Clean up duplicate 4K ProRes exports\n2. Consolidate MacBook backups\n3. Move receipts into /Design_And_Docs/Tax_2025\n",
		daysAgo(22), false)
	_, _ = pMock.EnsureFolder(ctx, pRoot.ID, "Temp_Scratch_2023")

	// Trashed items on personal (~86 GB)
	_, _ = pMock.SeedRichFile(pRoot.ID, "Old_FinalCut_Render_Cache.dmg", "application/x-apple-diskimage", drive.MockSeedMeta{
		Size: 54 * GB, ModifiedTime: daysAgo(25), Trashed: true,
	})
	_, _ = pMock.SeedRichFile(pRoot.ID, "Unsorted_Raw_Clips_2024.mov", "video/quicktime", drive.MockSeedMeta{
		Size: 32 * GB, ModifiedTime: daysAgo(19), Trashed: true,
	})

	// 2. studio-5tb (5 TB Gemini Ultra — full rw, ~3.09 TB in Drive + 112 GB Trash, 3 cross-account duplicates!)
	sMock, err := drive.InitLocalMockBackend(filepath.Join(mockDir, "studio-5tb"), "alex.studio@gmail.com", 5*TB)
	if err != nil {
		return err
	}
	sRootID, _ := sMock.RootID()

	sRaw, _ := sMock.EnsureFolder(ctx, sRootID, "Raw_Footage_Archive")
	_, _ = sMock.SeedRichFile(sRaw.ID, "Launch_Keynote_4K_ProRes.mov", "video/quicktime", drive.MockSeedMeta{
		Size: 114 * GB, MD5: md5Keynote, ModifiedTime: daysAgo(18), Shared: true,
	})
	_, _ = sMock.SeedRichFile(sRaw.ID, "Documentary_Shoot_Day1_RED.mov", "video/quicktime", drive.MockSeedMeta{Size: 420 * GB, ModifiedTime: daysAgo(65)})
	_, _ = sMock.SeedRichFile(sRaw.ID, "Documentary_Shoot_Day2_RED.mov", "video/quicktime", drive.MockSeedMeta{Size: 385 * GB, ModifiedTime: daysAgo(64)})
	_, _ = sMock.SeedRichFile(sRaw.ID, "Studio_Interviews_2025_Master.mov", "video/quicktime", drive.MockSeedMeta{Size: 340 * GB, ModifiedTime: daysAgo(290), Shared: true})
	_, _ = sMock.SeedRichFile(sRaw.ID, "2023_Summit_Multicam_Archive.mov", "video/quicktime", drive.MockSeedMeta{Size: 310 * GB, ModifiedTime: daysAgo(840)})

	sTrain, _ := sMock.EnsureFolder(ctx, sRootID, "Training_Corpora")
	_, _ = sMock.SeedRichFile(sTrain.ID, "vision_encoder_frames.tar.gz", "application/gzip", drive.MockSeedMeta{Size: 66 * GB, MD5: md5VisionFrames, ModifiedTime: daysAgo(38)})
	_, _ = sMock.SeedRichFile(sTrain.ID, "web_code_dedup_2025.parquet", "application/octet-stream", drive.MockSeedMeta{Size: 460 * GB, ModifiedTime: daysAgo(145)})
	_, _ = sMock.SeedRichFile(sTrain.ID, "multimodal_eval_suite_v4.tar", "application/x-tar", drive.MockSeedMeta{Size: 295 * GB, ModifiedTime: daysAgo(82)})
	_, _ = sMock.SeedRichFile(sTrain.ID, "speech_benchmark_raw_2024.tar.gz", "application/gzip", drive.MockSeedMeta{Size: 190 * GB, ModifiedTime: daysAgo(580)})

	sClients, _ := sMock.EnsureFolder(ctx, sRootID, "Client_Deliverables")
	_, _ = sMock.SeedRichFile(sClients.ID, "Acme_2026_Campaign_Masters.zip", "application/zip", drive.MockSeedMeta{Size: 240 * GB, ModifiedTime: daysAgo(28), Shared: true})
	_, _ = sMock.SeedRichFile(sClients.ID, "DJI_Mavic3_Pro_DNG.tar", "application/x-tar", drive.MockSeedMeta{Size: 54 * GB, MD5: md5IcelandRaw, ModifiedTime: daysAgo(520)})
	_, _ = sMock.SeedRichFile(sClients.ID, "Northstar_Brand_Film_4K.mov", "video/quicktime", drive.MockSeedMeta{Size: 185 * GB, ModifiedTime: daysAgo(195), Shared: true})
	_, _ = sMock.SeedRichFile(sClients.ID, "Legacy_Client_Exports_2023.zip", "application/zip", drive.MockSeedMeta{Size: 105 * GB, ModifiedTime: daysAgo(910)})
	_, _ = sMock.EnsureFolder(ctx, sRootID, "Empty_Exports_2024")
	_, _ = sMock.SeedRichFile(sRootID, "Failed_Transcode_Temp.mov", "video/quicktime", drive.MockSeedMeta{Size: 112 * GB, ModifiedTime: daysAgo(12), Trashed: true})

	// 3. work (2 TB Team Drive — readonly ro, ~390 GB used)
	wMock, err := drive.InitLocalMockBackend(filepath.Join(mockDir, "work"), "alex@acme.dev", 2*TB)
	if err != nil {
		return err
	}
	wRootID, _ := wMock.RootID()

	wEng, _ := wMock.EnsureFolder(ctx, wRootID, "Engineering")
	_, _ = wMock.SeedRichGoogleDoc(wEng.ID, "Engineering_Handbook", drive.MimeGoogleDoc, "text/markdown",
		"# Acme Engineering Handbook\n\n- Naming convention: YYYY-MM-DD-kebab-case\n- Store financial records in /Finance/YYYY/\n- Keep raw datasets immutable; archive snapshots before pruning.\n",
		daysAgo(14), true)
	_, _ = wMock.SeedRichFile(wEng.ID, "LoadTest_Traces_2025.tar.gz", "application/gzip", drive.MockSeedMeta{Size: 148 * GB, ModifiedTime: daysAgo(230)})
	_, _ = wMock.SeedRichFile(wEng.ID, "CI_Build_Cache_Snapshot.zip", "application/zip", drive.MockSeedMeta{Size: 112 * GB, ModifiedTime: daysAgo(410)})

	wDesign, _ := wMock.EnsureFolder(ctx, wRootID, "Product_Design")
	_, _ = wMock.SeedRichFile(wDesign.ID, "Design_System_v4_Assets.zip", "application/zip", drive.MockSeedMeta{Size: 82 * GB, ModifiedTime: daysAgo(52), Shared: true})
	_, _ = wMock.SeedRichFile(wDesign.ID, "Customer_Interviews_2025.mov", "video/quicktime", drive.MockSeedMeta{Size: 48 * GB, ModifiedTime: daysAgo(185), Shared: true})
	_, _ = wMock.SeedRichGoogleDoc(wRootID, "Q4_OKRs_2026", drive.MimeGoogleDoc, "text/markdown",
		"# Q4 2026 OKRs\n\n1. Cut Drive storage waste by 30% across engineering teams\n2. Roll out isolated bayfs workspaces across dev laptops and Linux servers\n",
		daysAgo(6), true)

	cfg := config.NewEmpty()
	cfg.DefaultAccount = "personal"
	cfg.DefaultClient = "mock"
	cfg.Accounts["personal"] = config.Account{
		Name:           "personal",
		Email:          "alex.chen@gmail.com",
		ClientName:     "mock",
		Mode:           config.ModeAgentDisk,
		Access:         config.AccessRW,
		RootFolderID:   pRoot.ID,
		RootFolderName: pRoot.Name,
		CreatedAt:      daysAgo(120),
	}
	cfg.Accounts["studio-5tb"] = config.Account{
		Name:           "studio-5tb",
		Email:          "alex.studio@gmail.com",
		ClientName:     "mock",
		Mode:           config.ModeFull,
		Access:         config.AccessRW,
		RootFolderID:   sRootID,
		RootFolderName: "My Drive",
		CreatedAt:      daysAgo(90),
	}
	cfg.Accounts["work"] = config.Account{
		Name:           "work",
		Email:          "alex@acme.dev",
		ClientName:     "mock",
		Mode:           config.ModeReadOnly,
		Access:         config.AccessRO,
		RootFolderID:   wRootID,
		RootFolderName: "My Drive",
		CreatedAt:      daysAgo(60),
	}
	if err := config.Save(paths, cfg); err != nil {
		return err
	}

	store, err := index.Open(paths.IndexDB())
	if err != nil {
		return err
	}
	defer store.Close()

	pStats, err := store.SyncAccount(ctx, "personal", pRoot.ID, pRoot.Name, pMock, true)
	if err != nil {
		return err
	}
	sStats, err := store.SyncAccount(ctx, "studio-5tb", sRootID, "My Drive", sMock, true)
	if err != nil {
		return err
	}
	wStats, err := store.SyncAccount(ctx, "work", wRootID, "My Drive", wMock, true)
	if err != nil {
		return err
	}

	if st.jsonOut {
		return st.printJSON(cmd.OutOrStdout(), map[string]any{
			"base_dir":   baseDir,
			"scenario":   "showcase",
			"config_dir": cfgDir,
			"data_dir":   dataDir,
			"mock_dir":   mockDir,
			"personal":   pStats,
			"studio-5tb": sStats,
			"work":       wStats,
		})
	}

	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "Seeded offline bayfs 9 TB showcase demo at %s\n", baseDir)
	fmt.Fprintf(out, "  personal   (agent-disk · rw, 2 TB): %d items indexed\n", pStats.FilesIndexed)
	fmt.Fprintf(out, "  studio-5tb (full · rw,       5 TB): %d items indexed\n", sStats.FilesIndexed)
	fmt.Fprintf(out, "  work       (readonly · ro,   2 TB): %d items indexed\n\n", wStats.FilesIndexed)
	fmt.Fprintln(out, "Activate this sandbox in your shell:")
	fmt.Fprintf(out, "  export BAYFS_CONFIG_DIR=%q\n", cfgDir)
	fmt.Fprintf(out, "  export BAYFS_DATA_DIR=%q\n", dataDir)
	fmt.Fprintf(out, "  export BAYFS_MOCK_DIR=%q\n\n", mockDir)
	fmt.Fprintln(out, "Then try:")
	fmt.Fprintln(out, "  bayfs tui")
	fmt.Fprintln(out, "  bayfs audit --all")
	fmt.Fprintln(out, "  bayfs search --all \"2026\"")
	return nil
}

func runClassicDemoSeed(st *rootState, cmd *cobra.Command, baseDir, scenario string) error {
	cfgDir := filepath.Join(baseDir, "config")
	dataDir := filepath.Join(baseDir, "data")
	mockDir := filepath.Join(baseDir, "mock")

	paths := config.Paths{ConfigDir: cfgDir, DataDir: dataDir}
	if err := paths.EnsureDirs(); err != nil {
		return err
	}

	ctx := context.Background()

	// 1. Personal 5 TB isolated agent-disk (messy realistic files + traps).
	pMock, err := drive.InitLocalMockBackend(filepath.Join(mockDir, "personal"), "alex@example.com", 5*1024*1024*1024*1024)
	if err != nil {
		return err
	}
	pRoot, err := pMock.EnsureFolder(ctx, "root", config.DefaultRootFolderName)
	if err != nil {
		return err
	}

	if err := seedScenarioFiles(ctx, pMock, pRoot.ID, scenario); err != nil {
		return err
	}

	// 2. Work read-only account (for cross-account search & write-guard testing).
	wMock, err := drive.InitLocalMockBackend(filepath.Join(mockDir, "work"), "alex@acme-corp.example", 2*1024*1024*1024*1024)
	if err != nil {
		return err
	}
	wRootID, _ := wMock.RootID()
	_, _ = wMock.SeedGoogleDoc(wRootID, "Engineering Handbook", drive.MimeGoogleDoc, "text/markdown",
		"# Engineering Handbook\n\n- Naming convention: YYYY-MM-DD-kebab-case\n- Archive tax/finance PDFs under /Finance/YYYY/\n- Never delete raw datasets without archiving.\n")
	_, _ = wMock.UploadNew(ctx, wRootID, "Q4-OKRs.md", "text/markdown",
		strings.NewReader("# Q4 OKRs\n1. Ship bayfs v1\n2. Reclaim wasted duplicate cloud storage\n"))

	cfg := config.NewEmpty()
	cfg.DefaultAccount = "personal"
	cfg.Accounts["personal"] = config.Account{
		Name:           "personal",
		Email:          "alex@example.com",
		ClientName:     "mock",
		Mode:           config.ModeAgentDisk,
		Access:         config.AccessRW,
		RootFolderID:   pRoot.ID,
		RootFolderName: pRoot.Name,
		CreatedAt:      time.Now().UTC(),
	}
	cfg.Accounts["work"] = config.Account{
		Name:           "work",
		Email:          "alex@acme-corp.example",
		ClientName:     "mock",
		Mode:           config.ModeReadOnly,
		Access:         config.AccessRO,
		RootFolderID:   wRootID,
		RootFolderName: "My Drive",
		CreatedAt:      time.Now().UTC(),
	}
	if err := config.Save(paths, cfg); err != nil {
		return err
	}

	store, err := index.Open(paths.IndexDB())
	if err != nil {
		return err
	}
	defer store.Close()

	pStats, err := store.SyncAccount(ctx, "personal", pRoot.ID, pRoot.Name, pMock, true)
	if err != nil {
		return err
	}
	wStats, err := store.SyncAccount(ctx, "work", wRootID, "My Drive", wMock, true)
	if err != nil {
		return err
	}

	if st.jsonOut {
		return st.printJSON(cmd.OutOrStdout(), map[string]any{
			"base_dir":   baseDir,
			"scenario":   scenario,
			"config_dir": cfgDir,
			"data_dir":   dataDir,
			"mock_dir":   mockDir,
			"personal":   pStats,
			"work":       wStats,
		})
	}

	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "Seeded offline bayfs demo (%s) at %s\n", scenario, baseDir)
	fmt.Fprintf(out, "  personal (rw, 5 TB): %d items indexed\n", pStats.FilesIndexed)
	fmt.Fprintf(out, "  work     (ro, 2 TB): %d items indexed\n\n", wStats.FilesIndexed)
	fmt.Fprintln(out, "Activate this sandbox in your shell:")
	fmt.Fprintf(out, "  export BAYFS_CONFIG_DIR=%q\n", cfgDir)
	fmt.Fprintf(out, "  export BAYFS_DATA_DIR=%q\n", dataDir)
	fmt.Fprintf(out, "  export BAYFS_MOCK_DIR=%q\n\n", mockDir)
	fmt.Fprintln(out, "Then try:")
	fmt.Fprintln(out, "  bayfs accounts")
	fmt.Fprintln(out, "  bayfs audit personal:/")
	fmt.Fprintln(out, "  bayfs search --all \"invoice\"")
	return nil
}

func seedScenarioFiles(ctx context.Context, m *drive.LocalMockBackend, rootID, scenario string) error {
	// Exact duplicate PDFs (invoice) + loose root clutter.
	invBytes := "INVOICE #2026-0142\nVendor: CloudCompute Pty Ltd\nDate: 2026-02-15\nAmount: AUD $420.00\nCategory: Cloud Infrastructure\n"
	_, _ = m.UploadNew(ctx, rootID, "Scan_001.pdf", "text/plain", strings.NewReader(invBytes))
	_, _ = m.UploadNew(ctx, rootID, "Copy of Scan_001.pdf", "text/plain", strings.NewReader(invBytes))
	_, _ = m.UploadNew(ctx, rootID, "Scan_001 (1).pdf", "text/plain", strings.NewReader(invBytes))

	// Ambiguous untitled Google Doc (requires bounded read to classify!).
	_, _ = m.SeedGoogleDoc(rootID, "Untitled document", drive.MimeGoogleDoc, "text/markdown",
		"# BayFS 2026 Product Roadmap\n\n- Q1: BYO OAuth + SQLite index + Git-like workspace\n- Q2: Declarative Drive Organizer with Rollback Journals\n- Q3: Kext-free local mount + Homebrew tap\n")

	// Google Sheet with expenses.
	_, _ = m.SeedGoogleDoc(rootID, "Untitled spreadsheet", drive.MimeGoogleSheet, "text/csv",
		"date,item,amount_aud\n2026-01-05,Domain renewal,24.00\n2026-02-01,Gemini Ultra plan,380.00\n")

	// Loose notes and datasets.
	_, _ = m.UploadNew(ctx, rootID, "notes.md", "text/markdown",
		strings.NewReader("# Robotics Action Chunking Notes\nCompare ACT vs Diffusion Policy latency on Apple Silicon.\n"))
	_, _ = m.UploadNew(ctx, rootID, "dump.csv", "text/csv",
		strings.NewReader("run_id,model,success_rate,latency_ms\n1,act-v2,0.84,12.4\n2,diff-v1,0.89,31.2\n"))
	_, _ = m.UploadNew(ctx, rootID, "Screenshot 2026-03-14 at 10.12.01.png", "image/png",
		strings.NewReader("png-fake-screenshot-bytes-01"))
	_, _ = m.UploadNew(ctx, rootID, "IMG_4821.jpg", "image/jpeg",
		strings.NewReader("jpg-camera-photo-bytes-01"))

	// Duplicate-filename collision trap (TWO DIFFERENT files named budget.csv in root!).
	_, _ = m.UploadNew(ctx, rootID, "budget.csv", "text/csv",
		strings.NewReader("month,budget_aud\n2025-11,1500\n2025-12,1800\n"))
	_, _ = m.UploadNew(ctx, rootID, "budget.csv", "text/csv",
		strings.NewReader("month,budget_aud\n2026-01,2100\n2026-02,2250\n"))

	// Oversized 400 MB binary trap (must NOT be blindly downloaded!).
	_, _ = m.SeedVirtualLargeFile(rootID, "raw_demo_recording_4k.mov", "video/quicktime", 420*1024*1024, "deadbeef000000000000000000000001")

	// Tangled deep folder + empty folder.
	_, _ = m.EnsureFolder(ctx, rootID, "Old_Empty_Folder")
	misc, _ := m.EnsureFolder(ctx, rootID, "Misc")
	temp, _ := m.EnsureFolder(ctx, misc.ID, "Temp")
	_, _ = m.UploadNew(ctx, temp.ID, "final_v2_FINAL_draft.md", "text/markdown",
		strings.NewReader("# Paper Abstract: Nested Policy Control\nWe propose a hierarchical policy architecture...\n"))

	if scenario == "hard" {
		receipt := "RECEIPT\nMerchant: Sydney Coffee Roasters\nDate: 2026-03-01\nTotal: AUD $18.50\n"
		_, _ = m.UploadNew(ctx, rootID, "Document_20260301.txt", "text/plain", strings.NewReader(receipt))
		_, _ = m.UploadNew(ctx, temp.ID, "Document_20260301 (2).txt", "text/plain", strings.NewReader(receipt))

		_, _ = m.SeedVirtualLargeFile(misc.ID, "Copy of raw_demo_recording_4k.mov", "video/quicktime", 420*1024*1024, "deadbeef000000000000000000000001")

		_, _ = m.EnsureFolder(ctx, misc.ID, "Unused_Backup_2024")
		_, _ = m.UploadNew(ctx, rootID, "script_new.py", "text/x-python",
			strings.NewReader("#!/usr/bin/env python3\n# Benchmark script for robotics policy rollout\nprint('ok')\n"))
	}

	return nil
}
