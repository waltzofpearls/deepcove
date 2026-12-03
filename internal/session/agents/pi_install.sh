# install_pi puts a pinned Pi under $HOME, and Node too when this machine has none Pi can run on. The
# body is a subshell, so a failed step ends the install and not the script that called it.
install_pi() (
	set -eu
	pi_version=1.7.0
	node_version=22.21.1
	dest="$HOME/.local/share/deepcove-pi"
	mkdir -p "$dest" "$HOME/.local/bin"
	node_bin=$(command -v node || true)
	# Pi needs Node 22.19 or newer, and npm to install it.
	if [ -z "$node_bin" ] || ! command -v npm >/dev/null || ! "$node_bin" -e 'const [major, minor] = process.versions.node.split(".").map(Number); process.exit(major > 22 || (major === 22 && minor >= 19) ? 0 : 1)'; then
		case "$(uname -s)-$(uname -m)" in
		Linux-x86_64) platform=linux-x64 ;;
		Linux-aarch64) platform=linux-arm64 ;;
		Darwin-arm64) platform=darwin-arm64 ;;
		Darwin-x86_64) platform=darwin-x64 ;;
		*)
			echo "there is no Node download for $(uname -s) $(uname -m), install Node 22.19 or newer and try again" >&2
			exit 1
			;;
		esac
		curl -fsSL "https://nodejs.org/dist/v$node_version/node-v$node_version-$platform.tar.gz" -o "$dest/node.tar.gz"
		rm -rf "$dest/node"
		mkdir "$dest/node"
		tar -xzf "$dest/node.tar.gz" -C "$dest/node" --strip-components 1
		rm "$dest/node.tar.gz"
		node_bin="$dest/node/bin/node"
	fi
	# Pi publishes these two files for each release, naming the exact version of everything it needs.
	curl -fsSL "https://pi.dev/api/installer/releases/$pi_version/package.json" -o "$dest/package.json"
	curl -fsSL "https://pi.dev/api/installer/releases/$pi_version/package-lock.json" -o "$dest/package-lock.json"
	(cd "$dest" && PATH="$(dirname "$node_bin"):$PATH" npm ci --ignore-scripts --no-audit --no-fund)
	# This Node goes last on PATH, for the npm Pi installs its extensions with. Last, so a project's own
	# Node still comes first.
	printf '#!/bin/sh\nPATH="$PATH:%s" exec "%s" "%s/node_modules/@earendil-works/pi-coding-agent/dist/bundle/cli.js" "$@"\n' "$(dirname "$node_bin")" "$node_bin" "$dest" >"$HOME/.local/bin/pi"
	chmod +x "$HOME/.local/bin/pi"
)
