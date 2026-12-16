#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/../.."
mkdir -p /tmp/shepherd-demo-bin-dir
go build -o /tmp/shepherd-demo-bin-dir/shepherd ./cmd/shepherd
export HOME=/tmp/shepherd-demo-home SHEPHERD_HOME=/tmp/shepherd-demo-home SHEPHERD_TMUX_SOCKET=demo
export SHELL=/bin/bash USER=demo BASH_SILENCE_DEPRECATION_WARNING=1
export PATH=/tmp/shepherd-demo-bin-dir:$PATH
mkdir -p /tmp/shepherd-demo-bin-dir /tmp/shepherd-demo-project
# This socket and directory belong exclusively to the recording.
tmux -L demo kill-server 2>/dev/null || true
rm -rf "$SHEPHERD_HOME"
mkdir -p "$SHEPHERD_HOME"
printf "export PS1='demo \\$ '\n" > "$HOME/.bash_profile"
shepherd ws create Garden -C /tmp/shepherd-demo-project >/dev/null
shepherd ws create Studio -C /tmp/shepherd-demo-project >/dev/null
export DEMO_ID
DEMO_ID=$(shepherd spawn --json -r no-agent -t 'Plant ideas' -C /tmp/shepherd-demo-project -w Garden 'Plan the garden' | python3 -c 'import sys,json; print(json.load(sys.stdin)["id"])')
shepherd spawn --json -r no-agent -t 'Color palette' -C /tmp/shepherd-demo-project -w Studio 'Pick cheerful colors' >/dev/null
shepherd send "$DEMO_ID" "echo 'Seedlings are ready 🌱'" >/dev/null
vhs docs/demo/demo.tape
tmux -L demo kill-server 2>/dev/null || true
