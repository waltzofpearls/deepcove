if ! cd "$DEEPCOVE_WORKDIR"; then
	echo "The folder this session works in is gone:"
	echo "  $DEEPCOVE_WORKDIR"
	echo "Recreate it, or make a new session. Dropping to a shell so you can look around."
	exec "${SHELL:-/bin/sh}"
fi
# run_pi comes from pi_run.sh, which deepcove puts ahead of this script. No out-of-memory
# branch here, because the machine has swap and this session has no memory cap.
while true; do
	# In the session's own folder, which is deleted with the session.
	run_pi "$DEEPCOVE_AGENT" "$state_dir/pi"
	ec=$?
	echo ""
	echo "pi exited ($ec), restarting in 3s"
	sleep 3
done
