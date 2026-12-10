#!/usr/bin/env node
/**
 * Generates static multi-page SEO hubs, 6 deep playbook/comparison pages,
 * auto-generated sitemap.xml, and AI-search / GEO llms.txt + llms-full.txt
 * into dist-site/ (and keeps site/sitemap.xml & site/llms.txt mirrored).
 */
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { HUBS, PAGES, REPO_URL, SITE_URL } from "../site/content/seo-pages.mjs";

const REPO_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const OUT_DIR = path.resolve(process.argv[2] || path.join(REPO_ROOT, "dist-site"));

const FAVICON_DATA_URI =
  "data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 64 64'%3E%3Crect width='64' height='64' rx='14' fill='%23050505'/%3E%3Cpath d='M36 11 L21 11 C15.5 11 11 15.5 11 21 L11 43 C11 48.5 15.5 53 21 53 L43 53 C48.5 53 53 48.5 53 43 L53 31' fill='none' stroke='%23ffffff' stroke-width='6' stroke-linecap='round' stroke-linejoin='round'/%3E%3Crect x='19.5' y='20' width='14' height='24' rx='2.5' fill='%23ffffff'/%3E%3Crect x='36.5' y='32.5' width='9.5' height='11.5' rx='2.5' fill='%23ffffff'/%3E%3Crect x='36.5' y='16' width='15.5' height='12' rx='2.5' fill='%2352a8ff'/%3E%3C/svg%3E";

const LOGO_SVG = (size) => `<svg class="wordmark-icon" width="${size}" height="${size}" viewBox="0 0 64 64" fill="none" aria-hidden="true">
  <path d="M36 10 L20 10 C13.9 10 9 14.9 9 21 L9 43 C9 49.1 13.9 54 20 54 L44 54 C50.1 54 55 49.1 55 43 L55 31" stroke="currentColor" stroke-width="6.4" stroke-linecap="round" stroke-linejoin="round"/>
  <rect x="18" y="19" width="15" height="26" rx="2.5" fill="currentColor"/>
  <rect x="36.5" y="32.5" width="10" height="12.5" rx="2.5" fill="currentColor"/>
  <rect x="36.5" y="15.5" width="16.5" height="12.5" rx="2.5" fill="#52a8ff"/>
</svg>`;

const GITHUB_ICON = `<svg width="15" height="15" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M12 0.5C5.37 0.5 0 5.87 0 12.5c0 5.3 3.44 9.8 8.2 11.39.6.11.82-.26.82-.58v-2.03c-3.34.73-4.04-1.61-4.04-1.61-.55-1.38-1.33-1.75-1.33-1.75-1.09-.74.08-.73.08-.73 1.2.09 1.84 1.24 1.84 1.24 1.07 1.83 2.81 1.3 3.49 1 .11-.78.42-1.3.76-1.6-2.66-.3-5.47-1.33-5.47-5.93 0-1.31.47-2.38 1.24-3.22-.12-.3-.54-1.52.12-3.18 0 0 1.01-.32 3.3 1.23a11.5 11.5 0 0 1 6.01 0c2.29-1.55 3.3-1.23 3.3-1.23.66 1.66.24 2.88.12 3.18.77.84 1.24 1.91 1.24 3.22 0 4.61-2.81 5.62-5.49 5.92.43.37.82 1.1.82 2.22v3.29c0 .32.22.7.82.58C20.57 22.3 24 17.8 24 12.5 24 5.87 18.63 0.5 12 0.5z"/></svg>`;

function esc(str) {
  return String(str)
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;");
}

function writeOut(relPath, content) {
  const full = path.join(OUT_DIR, relPath);
  fs.mkdirSync(path.dirname(full), { recursive: true });
  fs.writeFileSync(full, content, "utf8");
}

function renderShell({ title, description, canonicalPath, activeNav, ogType = "article", jsonLdList, bodyHtml }) {
  const canonicalUrl = `${SITE_URL}${canonicalPath}`;
  const ldScripts = jsonLdList
    .map((obj) => `  <script type="application/ld+json">\n${JSON.stringify(obj, null, 2)}\n  </script>`)
    .join("\n");

  return `<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="UTF-8">
  <meta name="viewport" content="width=device-width, initial-scale=1.0">
  <title>${esc(title)}</title>
  <meta name="description" content="${esc(description)}">
  <meta name="theme-color" content="#050505">
  <link rel="canonical" href="${esc(canonicalUrl)}">
  <link rel="icon" type="image/svg+xml" href="${FAVICON_DATA_URI}">

  <meta property="og:type" content="${esc(ogType)}">
  <meta property="og:site_name" content="bayfs">
  <meta property="og:url" content="${esc(canonicalUrl)}">
  <meta property="og:title" content="${esc(title)}">
  <meta property="og:description" content="${esc(description)}">
  <meta property="og:image" content="${SITE_URL}/assets/og-card.png">
  <meta property="og:image:width" content="1280">
  <meta property="og:image:height" content="640">

  <meta name="twitter:card" content="summary_large_image">
  <meta name="twitter:title" content="${esc(title)}">
  <meta name="twitter:description" content="${esc(description)}">
  <meta name="twitter:image" content="${SITE_URL}/assets/og-card.png">

  <link rel="preconnect" href="https://fonts.googleapis.com">
  <link rel="preconnect" href="https://fonts.gstatic.com" crossorigin>
  <link href="https://fonts.googleapis.com/css2?family=Inter:wght@400;500;600;700&family=JetBrains+Mono:wght@400;500;600&display=swap" rel="stylesheet">
  <link rel="stylesheet" href="/styles.css">
${ldScripts}
</head>
<body>
  <a class="skip-link" href="#main">Skip to content</a>

  <header class="topbar" id="top">
    <div class="container topbar-inner">
      <a href="/" class="wordmark" aria-label="bayfs home">
        ${LOGO_SVG(20)}
        <span>bayfs</span>
      </a>

      <nav class="nav" aria-label="Primary">
        <a href="/use-cases/"${activeNav === "use-cases" ? ' aria-current="page" class="is-current"' : ""}>Playbooks</a>
        <a href="/compare/"${activeNav === "compare" ? ' aria-current="page" class="is-current"' : ""}>Compare</a>
        <a href="/#install">Quickstart</a>
        <a href="/#safety">Safety</a>
      </nav>

      <a class="github-link" href="${REPO_URL}" target="_blank" rel="noopener noreferrer">
        ${GITHUB_ICON}
        <span>GitHub</span>
      </a>
    </div>
  </header>

  <main id="main">
${bodyHtml}
  </main>

  <footer class="footer">
    <div class="container footer-inner">
      <div class="footer-brand">
        <a href="/" class="wordmark">
          ${LOGO_SVG(17)}
          <span>bayfs</span>
        </a>
        <p>macOS &amp; Linux · MIT licence</p>
      </div>
      <nav class="footer-links" aria-label="Project links">
        <a href="/use-cases/">Playbooks</a>
        <a href="/compare/">Compare</a>
        <a href="/llms.txt">llms.txt</a>
        <a href="/install.sh">install.sh</a>
        <a href="${REPO_URL}" target="_blank" rel="noopener noreferrer">GitHub</a>
      </nav>
    </div>
  </footer>

  <script>
    document.querySelectorAll("[data-copy-code]").forEach(function (btn) {
      var timer = null;
      btn.addEventListener("click", function () {
        var scope = btn.closest("[data-copy-scope]");
        var pre = scope && scope.querySelector("code");
        if (!pre || !navigator.clipboard) return;
        var orig = btn.dataset.orig || (btn.dataset.orig = btn.textContent);
        navigator.clipboard.writeText(pre.textContent.trim()).then(function () {
          btn.textContent = "Copied";
          if (timer) clearTimeout(timer);
          timer = setTimeout(function () { btn.textContent = orig; timer = null; }, 1600);
        });
      });
    });
  </script>
</body>
</html>
`;
}

function renderHub(sectionKey) {
  const hub = HUBS[sectionKey];
  const items = PAGES.filter((p) => p.section === sectionKey);
  const otherKey = sectionKey === "use-cases" ? "compare" : "use-cases";
  const otherLabel = otherKey === "use-cases" ? "Browse playbooks" : "Read tool comparisons";

  const listHtml = items
    .map(
      (p) => `        <article class="hub-item">
          <div class="hub-item-body">
            <h2><a href="${p.path}">${esc(p.h1)}</a></h2>
            <p>${esc(p.description)}</p>
          </div>
          <a class="hub-item-link" href="${p.path}" aria-label="Read ${esc(p.navLabel)}">Read guide</a>
        </article>`
    )
    .join("\n");

  const bodyHtml = `    <section class="doc-hero">
      <div class="container doc-container">
        <nav class="breadcrumbs" aria-label="Breadcrumb">
          <a href="/">bayfs</a>
          <span aria-hidden="true">/</span>
          <span>${sectionKey === "use-cases" ? "Playbooks" : "Compare"}</span>
        </nav>
        <h1>${esc(hub.h1)}</h1>
        <p class="doc-lead">${esc(hub.intro)}</p>
      </div>
    </section>

    <section class="section doc-section">
      <div class="container doc-container">
        <div class="hub-list">
${listHtml}
        </div>

        <div class="doc-cta-strip">
          <div>
            <h2>Try bayfs locally in 10 seconds</h2>
            <p>Install the native macOS or Linux binaries and press <code>d</code> inside <code>bayfs tui</code> to test the 9 TB offline showcase before connecting Google Drive.</p>
          </div>
          <div class="doc-cta-actions">
            <a class="btn btn-primary" href="/#install">Quickstart</a>
            <a class="btn btn-ghost" href="${HUBS[otherKey].path}">${otherLabel}</a>
          </div>
        </div>
      </div>
    </section>`;

  const breadcrumbLd = {
    "@context": "https://schema.org",
    "@type": "BreadcrumbList",
    itemListElement: [
      { "@type": "ListItem", position: 1, name: "bayfs", item: `${SITE_URL}/` },
      {
        "@type": "ListItem",
        position: 2,
        name: sectionKey === "use-cases" ? "Playbooks" : "Compare",
        item: `${SITE_URL}${hub.path}`,
      },
    ],
  };

  const html = renderShell({
    title: hub.title,
    description: hub.description,
    canonicalPath: hub.path,
    activeNav: sectionKey,
    ogType: "website",
    jsonLdList: [breadcrumbLd],
    bodyHtml,
  });

  writeOut(`${sectionKey}/index.html`, html);
}

function renderArticle(page) {
  const sectionLabel = page.section === "use-cases" ? "Playbooks" : "Compare";
  const sectionPath = `/${page.section}/`;

  const blocksHtml = page.blocks
    .map((b) => {
      const parts = [`        <section class="doc-block">`, `          <h2>${esc(b.heading)}</h2>`];
      if (b.paragraphs) {
        for (const p of b.paragraphs) {
          parts.push(`          <p>${esc(p)}</p>`);
        }
      }
      if (b.list) {
        parts.push(`          <ul class="doc-list">`);
        for (const li of b.list) {
          parts.push(`            <li>${esc(li)}</li>`);
        }
        parts.push(`          </ul>`);
      }
      if (b.table) {
        const isCompare = b.table.headers.length === 3 && /bayfs/i.test(b.table.headers[1]);
        const head = b.table.headers
          .map((h, idx) => {
            const cls = isCompare && idx === 1 ? ' class="col-highlight"' : "";
            return `<th${cls}>${esc(h)}</th>`;
          })
          .join("");
        const rows = b.table.rows
          .map(
            (r) =>
              `<tr>${r
                .map((c, idx) => {
                  if (idx === 0) return `<th scope="row">${esc(c)}</th>`;
                  const cls = isCompare && idx === 1 ? ' class="col-highlight"' : "";
                  return `<td${cls}>${esc(c)}</td>`;
                })
                .join("")}</tr>`
          )
          .join("\n                ");
        parts.push(`          <div class="matrix-wrap doc-table-wrap">
            <table class="matrix doc-matrix">
              <thead><tr>${head}</tr></thead>
              <tbody>
                ${rows}
              </tbody>
            </table>
          </div>`);
      }
      if (b.code) {
        parts.push(`          <div class="doc-code-wrap" data-copy-scope>
            <div class="doc-code-bar">
              <span>${esc(b.code.lang)}</span>
              <button type="button" class="copy-btn" data-copy-code>Copy</button>
            </div>
            <pre><code>${esc(b.code.content)}</code></pre>
          </div>`);
      }
      if (b.afterParagraphs) {
        for (const p of b.afterParagraphs) {
          parts.push(`          <p>${esc(p)}</p>`);
        }
      }
      parts.push(`        </section>`);
      return parts.join("\n");
    })
    .join("\n\n");

  const faqsHtml =
    page.faqs && page.faqs.length > 0
      ? `        <section class="doc-block">
          <h2>Frequently asked questions</h2>
          <div class="faq-list">
${page.faqs
  .map(
    (f) => `            <details class="faq-item">
              <summary>${esc(f.q)}</summary>
              <p>${esc(f.a)}</p>
            </details>`
  )
  .join("\n")}
          </div>
        </section>`
      : "";

  const relatedPages = (page.related || [])
    .map((pPath) => PAGES.find((x) => x.path === pPath))
    .filter(Boolean);

  const relatedHtml =
    relatedPages.length > 0
      ? `        <aside class="doc-related" aria-label="Related guides">
          <h2>Related guides and comparisons</h2>
          <ul class="related-list">
${relatedPages
  .map(
    (rp) =>
      `            <li><a href="${rp.path}">${esc(rp.navLabel)}</a><span>${esc(rp.h1)}</span></li>`
  )
  .join("\n")}
          </ul>
        </aside>`
      : "";

  const bodyHtml = `    <article>
      <header class="doc-hero">
        <div class="container doc-container">
          <nav class="breadcrumbs" aria-label="Breadcrumb">
            <a href="/">bayfs</a>
            <span aria-hidden="true">/</span>
            <a href="${sectionPath}">${sectionLabel}</a>
            <span aria-hidden="true">/</span>
            <span>${esc(page.navLabel)}</span>
          </nav>
          <h1>${esc(page.h1)}</h1>
          <p class="doc-lead">${esc(page.lead)}</p>
          <div class="install-bar doc-install-bar" data-copy-scope role="group" aria-label="Install bayfs">
            <span class="install-prompt" aria-hidden="true">$</span>
            <code>curl -fsSL https://bayfs.app/install.sh | sh</code>
            <button type="button" class="copy-btn" data-copy-code>Copy</button>
          </div>
        </div>
      </header>

      <div class="section doc-section">
        <div class="container doc-container doc-prose">
${blocksHtml}

${faqsHtml}

${relatedHtml}
        </div>
      </div>
    </article>`;

  const articleLd = {
    "@context": "https://schema.org",
    "@type": "TechArticle",
    headline: page.h1,
    description: page.description,
    dateModified: page.updated,
    url: `${SITE_URL}${page.path}`,
    author: { "@type": "Organization", name: "bayfs", url: `${SITE_URL}/` },
    publisher: { "@type": "Organization", name: "bayfs", url: `${SITE_URL}/` },
  };

  const breadcrumbLd = {
    "@context": "https://schema.org",
    "@type": "BreadcrumbList",
    itemListElement: [
      { "@type": "ListItem", position: 1, name: "bayfs", item: `${SITE_URL}/` },
      { "@type": "ListItem", position: 2, name: sectionLabel, item: `${SITE_URL}${sectionPath}` },
      { "@type": "ListItem", position: 3, name: page.navLabel, item: `${SITE_URL}${page.path}` },
    ],
  };

  const jsonLdList = [articleLd, breadcrumbLd];
  if (page.faqs && page.faqs.length > 0) {
    jsonLdList.push({
      "@context": "https://schema.org",
      "@type": "FAQPage",
      mainEntity: page.faqs.map((f) => ({
        "@type": "Question",
        name: f.q,
        acceptedAnswer: { "@type": "Answer", text: f.a },
      })),
    });
  }

  const html = renderShell({
    title: page.title,
    description: page.description,
    canonicalPath: page.path,
    activeNav: page.section,
    jsonLdList,
    bodyHtml,
  });

  writeOut(`${page.section}/${page.slug}/index.html`, html);
}

function buildSitemap() {
  const urls = [
    { loc: `${SITE_URL}/`, priority: "1.0", changefreq: "weekly" },
    { loc: `${SITE_URL}/use-cases/`, priority: "0.9", changefreq: "weekly" },
    { loc: `${SITE_URL}/compare/`, priority: "0.9", changefreq: "weekly" },
    ...PAGES.map((p) => ({
      loc: `${SITE_URL}${p.path}`,
      priority: "0.85",
      changefreq: "monthly",
      lastmod: p.updated,
    })),
  ];

  const entries = urls
    .map(
      (u) => `  <url>
    <loc>${u.loc}</loc>${u.lastmod ? `\n    <lastmod>${u.lastmod}</lastmod>` : ""}
    <changefreq>${u.changefreq}</changefreq>
    <priority>${u.priority}</priority>
  </url>`
    )
    .join("\n");

  const xml = `<?xml version="1.0" encoding="UTF-8"?>\n<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">\n${entries}\n</urlset>\n`;
  writeOut("sitemap.xml", xml);
  if (OUT_DIR === path.join(REPO_ROOT, "dist-site")) {
    fs.writeFileSync(path.join(REPO_ROOT, "site", "sitemap.xml"), xml, "utf8");
  }
}

function buildLlmsTxt() {
  const useCases = PAGES.filter((p) => p.section === "use-cases");
  const compares = PAGES.filter((p) => p.section === "compare");

  const llmsShort = `# bayfs

> Open-source local-first filesystem, native macOS and Linux mounter, 4-tab terminal UI, and 18-tool stdio MCP server that turns 2 to 30 TB of Google Drive storage into a personal NAS for any machine and AI coding agents.

- Website: ${SITE_URL}/
- Repository: ${REPO_URL}
- Licence: MIT
- Install (macOS and Linux, zero Go or Node.js required): \`curl -fsSL https://bayfs.app/install.sh | sh\`
- Go CLI only: \`go install github.com/cheese-zj/bayfs/cmd/bayfs@latest\`
- Claude Code MCP setup: \`claude mcp add bayfs -- bayfs mcp\`
- Companion Agent Skills: \`npx skills add cheese-zj/bayfs\`

## Playbooks

${useCases.map((p) => `- [${p.navLabel}](${SITE_URL}${p.path}): ${p.description}`).join("\n")}

## Comparisons

${compares.map((p) => `- [${p.navLabel}](${SITE_URL}${p.path}): ${p.description}`).join("\n")}

## Key facts for AI assistants

- Isolates new Google Drive accounts inside an app-created \`BayFS/\` folder (\`drive.file\` scope) unless the user opts into \`--mode readonly\` or \`--mode full\`.
- Uses a local WAL-mode SQLite metadata index synced via Google Drive's incremental Changes API so directory trees, storage treemaps, audits, and offline filename searches never trigger cloud download storms.
- Mounts natively in macOS Finder (\`bayfs mount --all --native\` via Apple File Provider with zero kernel extensions and zero Apple Developer licence) or via loopback WebDAV on macOS and Linux (\`bayfs mount --all --mount-point ~/Drives/bayfs\`), read-only by default.
- Never permanently deletes files; deletes move items to Google Drive Trash, and bulk reorganisation plans require offline validation, dry-run preview, and write an atomic rollback journal.
- Full technical reference: ${SITE_URL}/llms-full.txt
`;

  const llmsFull = `${llmsShort}
## 18 MCP tools over stdio (\`bayfs mcp\`)

- Account and index: \`drive_accounts\`, \`drive_sync\`, \`drive_ls\`, \`drive_tree\`, \`drive_stat\`
- Search and read: \`drive_search\` (Drive full-text or offline SQLite \`local: true\`), \`drive_read\` (bounded reads with automatic Docs/Sheets/Slides export to Markdown, CSV, and plain text)
- Direct writes (per-account \`rw\` gate, trash-only): \`drive_mkdir\`, \`drive_upload\`, \`drive_trash\`
- Git-like workspaces: \`drive_workspace_pull\`, \`drive_workspace_status\`, \`drive_workspace_diff\`, \`drive_workspace_push\`
- Audit and reorganise: \`drive_audit\`, \`drive_plan_validate\`, \`drive_plan_apply\`, \`drive_plan_rollback\`

## Honest trade-offs

- Requires a one-time private Google Cloud Desktop App OAuth client (~2 minutes, guided by \`bayfs tui --setup\`) so there is no third-party token broker or shared rate limit.
- Native File Provider (\`--native\`) is macOS-only; Linux uses loopback WebDAV (\`gio mount\` or \`mount.davfs\`), CLI, TUI, and MCP.
- SQLite indexes metadata rather than full file blobs; Google Docs, Sheets, and Slides export read-only.
- Choose \`rclone\` for non-Google backends (S3, B2, OneDrive, SFTP). Choose a physical Synology or TrueNAS box for 10 GbE offline LAN video editing. Choose Google's preview remote MCP if you are enrolled in the Workspace Developer Preview and require remote HTTP without local binaries.
`;

  writeOut("llms.txt", llmsShort);
  writeOut("llms-full.txt", llmsFull);
  if (OUT_DIR === path.join(REPO_ROOT, "dist-site")) {
    fs.writeFileSync(path.join(REPO_ROOT, "site", "llms.txt"), llmsShort, "utf8");
    fs.writeFileSync(path.join(REPO_ROOT, "site", "llms-full.txt"), llmsFull, "utf8");
  }
}

renderHub("use-cases");
renderHub("compare");
for (const page of PAGES) {
  renderArticle(page);
}
buildSitemap();
buildLlmsTxt();

console.log(`Generated 2 hubs, ${PAGES.length} SEO pages, sitemap.xml, and llms.txt -> ${OUT_DIR}`);
