#!/usr/bin/env node
/**
 * Deterministic anti-slop & Cloudflare static-site lint for bayfs (agentdrive).
 * Exit 0 on pass; non-zero with file:line findings on violation.
 */

import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const REPO_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");

function walkHtml(dir, baseDir) {
  const out = [];
  if (!fs.existsSync(dir)) return out;
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      out.push(...walkHtml(full, baseDir));
    } else if (entry.name.endsWith(".html") || entry.name === "llms.txt" || entry.name === "llms-full.txt") {
      out.push(path.relative(baseDir, full));
    }
  }
  return out;
}

const DIST_FILES = walkHtml(path.join(REPO_ROOT, "dist-site"), REPO_ROOT);
const SITE_FILES = [...new Set(["site/index.html", "site/404.html", ...DIST_FILES])];
const PROSE_FILES = [...new Set([...SITE_FILES, "README.md", "docs/MCP_COMPARISON.md"])];

const SITE_ONLY_BANNED = [
  { re: /\bVercel Labs TUI\b/i, reason: "Avoid internal UI-library name-dropping on public landing pages; describe user value instead." },
  { re: /\bDisallowUnknownFields\b/, reason: "Avoid leaking Go JSON parser internals on public landing pages." },
];

const PROSE_BANNED = [
  { re: /\b(supercharge|revolutioni[sz]e|unleash|delve|future-proof|game-changer|blazing-fast)\b/i, reason: "AI hype buzzword; use plain, concrete engineering prose." },
];

const MICRO_EYEBROW_RE = />\s*0[1-9]\s*\/\s*[A-Z][A-Z\s]{2,}</;

const findings = [];

for (const rel of PROSE_FILES) {
  const full = path.join(REPO_ROOT, rel);
  if (!fs.existsSync(full)) continue;
  const text = fs.readFileSync(full, "utf8");
  const lines = text.split(/\r?\n/);
  const isSite = SITE_FILES.includes(rel);
  let inFence = false;

  lines.forEach((line, idx) => {
    if (rel.endsWith(".md") && /^\s*```/.test(line)) {
      inFence = !inFence;
      return;
    }
    if (inFence) return;

    const rules = isSite ? [...SITE_ONLY_BANNED, ...PROSE_BANNED] : PROSE_BANNED;
    for (const rule of rules) {
      const m = line.match(rule.re);
      if (m) {
        findings.push(`${rel}:${idx + 1}: "${m[0]}" — ${rule.reason}`);
      }
    }
    if (isSite && MICRO_EYEBROW_RE.test(line)) {
      findings.push(`${rel}:${idx + 1}: numbered uppercase micro-eyebrow detected — remove AI landing-page boilerplate.`);
    }
  });

  if (rel === "site/index.html" || rel.startsWith("dist-site/use-cases/") || rel.startsWith("dist-site/compare/")) {
    const bodyMatch = text.match(/<body[\s\S]*<\/body>/i);
    const body = bodyMatch ? bodyMatch[0] : text;
    const emDashes = (body.match(/—/g) || []).length;
    const maxEm = rel === "site/index.html" ? 4 : 0;
    if (emDashes > maxEm) {
      findings.push(`${rel}: body contains ${emDashes} em dashes (max ${maxEm}) — tighten punctuation.`);
    }
  }
}

// Guard against Cloudflare Workers unsupported host-based _redirects rules
const redirectsPath = path.join(REPO_ROOT, "site/_redirects");
if (fs.existsSync(redirectsPath)) {
  const lines = fs.readFileSync(redirectsPath, "utf8").split(/\r?\n/);
  lines.forEach((line, idx) => {
    const trimmed = line.trim();
    if (!trimmed || trimmed.startsWith("#")) return;
    if (/^https?:\/\//i.test(trimmed)) {
      findings.push(`site/_redirects:${idx + 1}: host-based redirect is unsupported by Cloudflare Workers static assets; bind custom domains in Cloudflare Dashboard.`);
    }
  });
}

if (findings.length > 0) {
  console.error("slop-lint failed:");
  for (const f of findings) {
    console.error(`  - ${f}`);
  }
  process.exit(1);
}

console.log("slop-lint passed.");
