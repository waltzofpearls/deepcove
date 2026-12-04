# Pi runs on Node and looks for files with fd and ripgrep, which it would otherwise download on first use.
apk add --no-cache curl bash git tmux ripgrep fd nodejs npm
# install_pi comes from pi_install.sh, which deepcove puts ahead of this script.
if ! command -v pi >/dev/null 2>&1 && [ ! -x "$HOME/.local/bin/pi" ]; then
  install_pi
fi
[ -x /root/.local/bin/pi ] && ln -sf /root/.local/bin/pi /usr/local/bin/pi
# Setup fails here when Pi is missing, rather than leave the agent window failing to start it.
command -v pi >/dev/null
