# Read before run_pi moves Pi's config folder, so a session keeps its conversation when its login changes.
pi_conversations="${PI_CODING_AGENT_DIR:-$HOME/.pi/agent}/sessions"

# run_pi starts Pi, the binary at $1, on this session's conversation, and returns Pi's exit code. $2 is a
# folder of this session's own that outlives a restart.
run_pi() {
	pi_binary=$1
	pi_state=$2
	if [ -n "${DEEPCOVE_LLM_BASE_URL:-}" ]; then
		# Pi takes an address only from a file in its config folder. Other sessions share this home, so
		# this one gets a config folder of its own.
		export PI_CODING_AGENT_DIR="$2"
		mkdir -p "$PI_CODING_AGENT_DIR"
		cat >"$PI_CODING_AGENT_DIR/models.json" <<JSON
{"providers": {
  "anthropic": {"baseUrl": "$DEEPCOVE_LLM_BASE_URL", "apiKey": "\$DEEPCOVE_LLM_TOKEN"},
  "openai": {"baseUrl": "$DEEPCOVE_LLM_BASE_URL/v1", "apiKey": "\$DEEPCOVE_LLM_TOKEN"}
}}
JSON
	fi
	# PI_PROGRAM_STATUS makes Pi print its state, which deepcove reads. TMUX is hidden because Pi warns
	# about a tmux setting that changes nothing in the browser.
	set -- env -u TMUX -u TMUX_PANE PI_PROGRAM_STATUS=1 PI_SKIP_VERSION_CHECK=1 \
		"$pi_binary" --session-id "$DEEPCOVE_SESSION_ID" --session-dir "$pi_conversations"
	if [ -n "${DEEPCOVE_PROXIED_KEYS:-}" ] && [ -f "$DEEPCOVE_KEY_PROXY_HOSTS" ]; then
		# The session uses the API keys the node keeps. Pi holds a stand-in for each and calls the
		# provider by its real name, which leads to the host, where the key is put on. The file that
		# says so is this session's own, made now so it has what the setup script added, and it is
		# mounted for Pi and what Pi starts only. Nothing else in this VM is sent to the host.
		mkdir -p "$pi_state"
		{ echo "127.0.0.1 $DEEPCOVE_KEY_PROXY_NAMES"; cat /etc/hosts; } >"$pi_state/hosts" 2>/dev/null
		# Tried first, since an image with no unshare or no hosts file cannot do it. Pi then starts as it
		# always did, as it does on a VM from before the node could do this.
		if unshare -m mount --bind "$pi_state/hosts" /etc/hosts 2>/dev/null; then
			# What Pi is started with goes in front of its command, one whole word each, so a folder with
			# a space in its name stays one word.
			for stand_in in $DEEPCOVE_PROXIED_KEYS; do
				# A key the session already has is the user's own, and wins.
				eval "own_key=\${${stand_in%%=*}:-}"
				[ -n "$own_key" ] || set -- "$stand_in" "$@"
			done
			# The host answers with a certificate of its own. Each list of certificates a program reads gets
			# it added: the list the image names when it names one, so a private one stays trusted, and else
			# the VM's usual list. Node adds its list to what it has built in, so its usual list is empty.
			usual=
			for known in "${SSL_CERT_FILE:-}" /etc/ssl/certs/ca-certificates.crt /etc/pki/tls/certs/ca-bundle.crt; do
				if [ -f "$known" ]; then
					usual=$known
					break
				fi
			done
			for list in SSL_CERT_FILE REQUESTS_CA_BUNDLE CURL_CA_BUNDLE NODE_EXTRA_CA_CERTS; do
				eval "named=\${$list:-}"
				if [ ! -f "$named" ]; then
					named=$usual
					[ "$list" != NODE_EXTRA_CA_CERTS ] || named=/dev/null
				fi
				# A list can end with no line break, so one goes in before the host's certificate.
				if [ -n "$named" ] && { cat "$named" && echo && cat "$DEEPCOVE_KEY_PROXY_CA"; } >"$pi_state/$list.pem" 2>/dev/null; then
					set -- "$list=$pi_state/$list.pem" "$@"
				fi
			done
			set -- unshare -m sh -c 'mount --bind "$0" /etc/hosts && exec "$@"' "$pi_state/hosts" env "$@"
		fi
	fi
	"$@"
}
