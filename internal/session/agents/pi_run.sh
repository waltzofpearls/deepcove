# Read before run_pi moves Pi's config folder, so a session keeps its conversation when its login changes.
pi_conversations="${PI_CODING_AGENT_DIR:-$HOME/.pi/agent}/sessions"

# run_pi starts Pi, the binary at $1, on this session's conversation, and returns Pi's exit code. $2 is a
# folder of this session's own that outlives a restart.
run_pi() {
	pi_binary=$1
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
	env -u TMUX -u TMUX_PANE PI_PROGRAM_STATUS=1 PI_SKIP_VERSION_CHECK=1 \
		"$pi_binary" --session-id "$DEEPCOVE_SESSION_ID" --session-dir "$pi_conversations"
}
