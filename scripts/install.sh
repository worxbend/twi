#!/usr/bin/env sh
set -eu

usage() {
	cat <<'USAGE'
Usage: install.sh [--version TAG] [--dir DIR]

Download a twi release binary from GitHub Releases, verify its sha256
checksum, and install it as `twi` in a directory on PATH. If that directory
is not already on PATH, add it to the startup file of the shell in $SHELL:
~/.zshrc for zsh; for bash, ~/.bashrc on Linux and, on macOS, where
terminals start bash as a login shell, the first of ~/.bash_profile,
~/.bash_login and ~/.profile that exists (else ~/.bash_profile). For any
other shell, print the line to add. The twi(1) man page,
checksum-verified too, goes to share/man/man1 beside that directory; a
release without one or a directory that cannot be written only warns.

Options:
  --version TAG   Install a specific release tag instead of the latest
                   (e.g. v0.3.0)
  --dir DIR       Install directory (default: $HOME/.local/bin)
  --help          Show this help text

Environment overrides:
  TWI_INSTALL_VERSION  Same as --version
  TWI_INSTALL_DIR      Same as --dir
  TWI_INSTALL_VERIFY   Set to "attestation" to also check the binary's
                       build provenance with an authenticated GitHub CLI
                       (gh attestation verify) before installing it

Linux and macOS binaries are published for amd64 and arm64; see
docs/release.md to build from source on other platforms.
USAGE
}

repo="worxbend/twi"
version=${TWI_INSTALL_VERSION:-latest}
install_dir=${TWI_INSTALL_DIR:-"$HOME/.local/bin"}
verify=${TWI_INSTALL_VERIFY:-}

while [ "$#" -gt 0 ]; do
	case "$1" in
	--version)
		if [ "$#" -lt 2 ]; then
			echo "missing value for --version" >&2
			exit 2
		fi
		version=$2
		shift 2
		;;
	--dir)
		if [ "$#" -lt 2 ]; then
			echo "missing value for --dir" >&2
			exit 2
		fi
		install_dir=$2
		shift 2
		;;
	--help | -h)
		usage
		exit 0
		;;
	*)
		echo "unknown option: $1" >&2
		usage >&2
		exit 2
		;;
	esac
done

case "$verify" in
"" | attestation) ;;
*)
	echo "TWI_INSTALL_VERIFY must be empty or attestation (got $verify)" >&2
	exit 2
	;;
esac
if [ "$verify" = attestation ] && ! command -v gh >/dev/null 2>&1; then
	echo "TWI_INSTALL_VERIFY=attestation needs the GitHub CLI (gh)" >&2
	exit 1
fi

os=$(uname -s)
case "$os" in
Linux) goos=linux ;;
Darwin) goos=darwin ;;
*)
	echo "twi's install script only supports Linux and macOS (got $os)." >&2
	echo "Build from source or run scripts/release-dry-run.sh; see docs/release.md." >&2
	exit 1
	;;
esac

arch=$(uname -m)
case "$arch" in
x86_64 | amd64) goarch=amd64 ;;
aarch64 | arm64) goarch=arm64 ;;
*)
	echo "unsupported architecture: $arch (twi publishes amd64 and arm64 only)" >&2
	exit 1
	;;
esac

asset="twi_${goos}_${goarch}"

if [ "$version" = "latest" ]; then
	base_url="https://github.com/${repo}/releases/latest/download"
else
	base_url="https://github.com/${repo}/releases/download/${version}"
fi

fetch() {
	url=$1
	out=$2
	if command -v curl >/dev/null 2>&1; then
		curl --proto '=https' --tlsv1.2 -fsSL "$url" -o "$out"
	elif command -v wget >/dev/null 2>&1; then
		wget -q "$url" -O "$out"
	else
		echo "curl or wget is required to install twi" >&2
		exit 1
	fi
}

verify_checksum() {
	dir=$1
	file=$2
	(
		cd "$dir"
		if command -v sha256sum >/dev/null 2>&1; then
			sha256sum -c "$file.sha256"
		elif command -v shasum >/dev/null 2>&1; then
			shasum -a 256 -c "$file.sha256"
		else
			echo "sha256sum or shasum is required to verify the download" >&2
			exit 1
		fi
	)
}

tmp_dir=$(mktemp -d "${TMPDIR:-/tmp}/twi-install.XXXXXX")
cleanup() {
	rm -rf "$tmp_dir"
}
trap cleanup EXIT HUP INT TERM

echo "downloading $asset ($version)..." >&2
fetch "$base_url/$asset" "$tmp_dir/$asset"
fetch "$base_url/$asset.sha256" "$tmp_dir/$asset.sha256"

echo "verifying checksum..." >&2
verify_checksum "$tmp_dir" "$asset"

if [ "$verify" = attestation ]; then
	echo "verifying build provenance..." >&2
	gh attestation verify "$tmp_dir/$asset" \
		--repo "$repo" \
		--signer-workflow "$repo/.github/workflows/release.yml"
fi

mkdir -p "$install_dir"
install -m 0755 "$tmp_dir/$asset" "$install_dir/twi"
echo "installed twi to $install_dir/twi" >&2

# The man page is optional: releases before it have none, and a missing or
# unwritable man directory must not fail an install that already succeeded.
install_man_page() {
	man_dir="$(dirname "$install_dir")/share/man/man1"
	if ! fetch "$base_url/twi.1" "$tmp_dir/twi.1" 2>/dev/null ||
		! fetch "$base_url/twi.1.sha256" "$tmp_dir/twi.1.sha256" 2>/dev/null; then
		echo "warning: this release has no twi(1) man page; skipped it" >&2
		return 0
	fi
	if ! verify_checksum "$tmp_dir" twi.1; then
		echo "warning: the twi(1) man page failed its checksum; skipped it" >&2
		return 0
	fi
	if ! { mkdir -p "$man_dir" && install -m 0644 "$tmp_dir/twi.1" "$man_dir/twi.1"; } 2>/dev/null; then
		echo "warning: cannot write $man_dir; skipped the twi(1) man page" >&2
		return 0
	fi
	echo "installed the twi(1) man page to $man_dir/twi.1" >&2
}
install_man_page

add_path_line() {
	rc_file=$1
	if grep -qF "$install_dir" "$rc_file" 2>/dev/null; then
		return 0
	fi
	{
		echo ""
		echo "# added by twi's install.sh"
		echo "export PATH=\"$install_dir:\$PATH\""
	} >>"$rc_file"
	echo "added $install_dir to PATH in $rc_file" >&2
}

# Linux terminals start bash as an interactive non-login shell, which reads
# ~/.bashrc. macOS terminals start a login shell, which reads only the first
# of ~/.bash_profile, ~/.bash_login and ~/.profile that exists, so the line
# goes there; creating ~/.bash_profile beside an existing ~/.profile would
# stop bash from reading ~/.profile.
bash_startup_file() {
	if [ "$goos" != darwin ]; then
		echo "$HOME/.bashrc"
		return 0
	fi
	for startup_file in "$HOME/.bash_profile" "$HOME/.bash_login" "$HOME/.profile"; do
		if [ -e "$startup_file" ]; then
			echo "$startup_file"
			return 0
		fi
	done
	echo "$HOME/.bash_profile"
}

case ":$PATH:" in
*":$install_dir:"*) ;;
*)
	login_shell=${SHELL:-}
	case "${login_shell##*/}" in
	bash) rc_file=$(bash_startup_file) ;;
	zsh) rc_file="${ZDOTDIR:-$HOME}/.zshrc" ;;
	*) rc_file= ;;
	esac
	if [ -n "$rc_file" ]; then
		add_path_line "$rc_file"
		echo "PATH updated; restart your shell (or run: export PATH=\"$install_dir:\$PATH\") to use twi" >&2
	else
		echo "$install_dir is not on PATH; add it in your shell's startup file, e.g.: export PATH=\"$install_dir:\$PATH\"" >&2
	fi
	;;
esac

"$install_dir/twi" --help >/dev/null
echo "twi installed successfully; run 'twi --help' to get started" >&2
