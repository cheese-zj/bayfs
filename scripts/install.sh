#!/bin/sh
set -eu

REPO="${AGENTDRIVE_REPO:-cheese-zj/agentdrive}"
VERSION="${AGENTDRIVE_VERSION:-}"
INSTALL_DIR="${AGENTDRIVE_INSTALL_DIR:-}"

say() {
  printf '%s\n' "$*"
}

err() {
  printf 'error: %s\n' "$*" >&2
  exit 1
}

need_cmd() {
  command -v "$1" >/dev/null 2>&1
}

detect_os() {
  os=$(uname -s | tr '[:upper:]' '[:lower:]')
  case "$os" in
    darwin) printf 'darwin' ;;
    linux) printf 'linux' ;;
    *) err "unsupported OS '$os' (supported: darwin, linux)" ;;
  esac
}

detect_arch() {
  arch=$(uname -m)
  case "$arch" in
    x86_64|amd64) printf 'amd64' ;;
    arm64|aarch64) printf 'arm64' ;;
    *) err "unsupported architecture '$arch' (supported: arm64, amd64)" ;;
  esac
}

download_file() {
  url=$1
  dest=$2
  if need_cmd curl; then
    curl -fsSL "$url" -o "$dest"
  elif need_cmd wget; then
    wget -qO "$dest" "$url"
  else
    err "curl or wget is required to download agentdrive"
  fi
}

sha256_file() {
  file=$1
  if need_cmd sha256sum; then
    sha256sum "$file" | awk '{print $1}'
  elif need_cmd shasum; then
    shasum -a 256 "$file" | awk '{print $1}'
  elif need_cmd openssl; then
    openssl dgst -sha256 "$file" | awk '{print $NF}'
  else
    err "sha256sum, shasum, or openssl is required to verify checksums"
  fi
}

resolve_install_dir() {
  if [ -n "$INSTALL_DIR" ]; then
    printf '%s' "$INSTALL_DIR"
    return
  fi
  if [ -d /usr/local/bin ] && [ -w /usr/local/bin ]; then
    printf '/usr/local/bin'
    return
  fi
  printf '%s/.local/bin' "$HOME"
}

main() {
  need_cmd tar || err "tar is required to unpack release archives"

  os=$(detect_os)
  arch=$(detect_arch)
  archive="agentdrive_${os}_${arch}.tar.gz"
  target_dir=$(resolve_install_dir)

  if [ -n "$VERSION" ]; then
    case "$VERSION" in
      v*) tag="$VERSION" ;;
      *) tag="v$VERSION" ;;
    esac
    base_url="https://github.com/${REPO}/releases/download/${tag}"
  else
    base_url="https://github.com/${REPO}/releases/latest/download"
  fi

  tmpdir=$(mktemp -d 2>/dev/null || mktemp -d -t agentdrive-install)
  cleanup() {
    rm -rf "$tmpdir"
  }
  trap cleanup EXIT INT TERM

  say "Downloading ${archive}..."
  download_file "${base_url}/${archive}" "${tmpdir}/${archive}"
  download_file "${base_url}/checksums.txt" "${tmpdir}/checksums.txt"

  expected=$(awk -v f="$archive" '$2 == f || $2 == ("./" f) { print $1; exit }' "${tmpdir}/checksums.txt")
  [ -n "$expected" ] || err "checksum entry not found for ${archive} in checksums.txt"

  actual=$(sha256_file "${tmpdir}/${archive}")
  if [ "$actual" != "$expected" ]; then
    err "checksum mismatch for ${archive}: expected ${expected}, got ${actual}"
  fi

  tar -xzf "${tmpdir}/${archive}" -C "$tmpdir"
  [ -f "${tmpdir}/agentdrive" ] || err "release archive missing agentdrive binary"

  mkdir -p "$target_dir"
  chmod 0755 "${tmpdir}/agentdrive"
  mv -f "${tmpdir}/agentdrive" "${target_dir}/agentdrive"

  if [ -f "${tmpdir}/agentdrive-tui" ]; then
    chmod 0755 "${tmpdir}/agentdrive-tui"
    mv -f "${tmpdir}/agentdrive-tui" "${target_dir}/agentdrive-tui"
    say "Installed agentdrive CLI and standalone TUI to ${target_dir}:"
    say "  ${target_dir}/agentdrive"
    say "  ${target_dir}/agentdrive-tui"
  else
    say "Installed agentdrive CLI to ${target_dir}/agentdrive"
  fi
  "${target_dir}/agentdrive" version || true

  case ":${PATH:-}:" in
    *":${target_dir}:"*) ;;
    *)
      say ""
      say "Add ${target_dir} to your PATH:"
      say "  export PATH=\"${target_dir}:\$PATH\""
      ;;
  esac

  say ""
  say "Next steps:"
  say "  agentdrive tui --setup   # guided Google Drive OAuth & onboarding studio"
  say "  agentdrive mcp           # start the stdio MCP server for AI agents"
  say "  agentdrive mount --all   # mount your configured Google Drive accounts"
}

main "$@"
