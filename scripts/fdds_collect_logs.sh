#!/usr/bin/env bash
# fdds_collect_logs.sh [note] — everything a run of fdds on this machine wrote, in one bundle, pushed to
# a branch of the capture repository (linux1-<time>) for reading.  A run on the machine is the one
# chance: this takes the program's own log and the conversations' transcripts (the log directory), the
# other logs of the pipeline, the whole scrollback of every tmux pane, the versions, the environment
# (secrets left out) and the time of a few `git ls-remote` as this machine makes them, takes the
# tokens and cookies out of every text file, and pushes — three tries, the bundle left on the disk
# if all fail.
#
#   bash scripts/fdds_collect_logs.sh "first run with the pool"
#
# FDDS_LOGS_REMOTE (default git@github.com:gong-sisi2131/dds_einsteinOS.git), FDDS_LOGS_KEY (the deploy
# key, /root/.ssh/dds_saz), EINSTEINOS_LOG_DIR (~/.einsteinos/logs), FDDS_EOS_DIR (the checkout the
# kernel runs from, /root/einsteinos-fiddler), FDDS_LOGS_HOURS (12: how far back the files are taken),
# FDDS_LOGS_OUT (/root/fdds-logs: where the bundle is made), FDDS_LOGS_BRANCH.
set -u
NOTE="${1:-}"
TS=$(date +%Y%m%d-%H%M%S)
BASE="${FDDS_LOGS_OUT:-/root/fdds-logs}"
OUT="$BASE/$TS"
LOG_DIR="${EINSTEINOS_LOG_DIR:-$HOME/.einsteinos/logs}"
EOS_DIR="${FDDS_EOS_DIR:-/root/einsteinos-fiddler}"
HOURS="${FDDS_LOGS_HOURS:-12}"
REMOTE="${FDDS_LOGS_REMOTE:-git@github.com:gong-sisi2131/dds_einsteinOS.git}"
KEY="${FDDS_LOGS_KEY:-/root/.ssh/dds_saz}"
BRANCH="${FDDS_LOGS_BRANCH:-linux1-$TS}"
MAXBYTES=$((40 * 1024 * 1024))

mkdir -p "$OUT/logs" "$OUT/tmux" "$OUT/other"
say() { echo "fdds_collect_logs: $*"; }

# ---- what machine, what code, what environment
{
  echo "collected: $(date -Is)   note: $NOTE"
  echo "host: $(hostname)   uptime: $(uptime -p 2>/dev/null)"
  echo "--- code ($EOS_DIR)"
  git -C "$EOS_DIR" log -3 --format='%H %s' 2>&1 | cut -c1-200
  git -C "$EOS_DIR" status --short 2>&1 | head -20
  git -C "$EOS_DIR" rev-parse --abbrev-ref HEAD 2>&1
  echo "--- go: $(command -v go >/dev/null && go version 2>&1 || echo none)"
  echo "--- environment (secrets left out)"
  env | grep -E '^(EINSTEINOS_|CLAUDE_WEB_|FDDS_|GOFLAGS|GOPROXY|GOTOOLCHAIN|ALL_PROXY|HTTPS?_PROXY|NO_PROXY)' | sort |
    sed -E 's/^([^=]*(COOKIE|TOKEN|PASS|KEY|SECRET|ACCOUNTS|AUTH)[^=]*)=.*/\1=<left out>/I'
  echo "--- processes"
  ps -eo pid,etime,pcpu,pmem,args 2>/dev/null | grep -E 'claudeweb|fdds|fiddler|einsteinos|go run|tmux|redsocks|shadowsocks|ssr' | grep -v grep | cut -c1-220
  echo "--- resources"
  df -h /dev/shm / 2>/dev/null; free -m 2>/dev/null
} > "$OUT/meta.txt" 2>&1

# ---- the files of this run
if [ -d "$LOG_DIR" ]; then
  find "$LOG_DIR" -type f -mmin "-$((HOURS * 60))" -print0 2>/dev/null | while IFS= read -r -d '' f; do
    cp -p "$f" "$OUT/logs/" 2>/dev/null
  done
fi
for f in "$HOME"/.einsteinos/claudeweb.log "$HOME"/.einsteinos/nnmj.log /root/shared-storage/fiddler/*.log "$HOME"/.einsteinos/api_window.json "$HOME"/.einsteinos/conv_accounts_quota.json; do
  [ -f "$f" ] && cp -p "$f" "$OUT/other/" 2>/dev/null
done

# ---- tmux: the whole scrollback of every pane
if command -v tmux >/dev/null 2>&1 && tmux list-sessions >/dev/null 2>&1; then
  tmux list-panes -a -F '#{session_name}:#{window_index}.#{pane_index} #{window_name} #{pane_pid} #{pane_current_command}' > "$OUT/tmux/panes.txt" 2>&1
  tmux list-panes -a -F '#{session_name}:#{window_index}.#{pane_index}' 2>/dev/null | while IFS= read -r p; do
    tmux capture-pane -p -J -S - -t "$p" > "$OUT/tmux/$(echo "$p" | tr ':.' '__').txt" 2>&1
  done
else
  echo "no tmux server" > "$OUT/tmux/panes.txt"
fi

# ---- this machine's git to GitHub, as the kernel's ls-remote makes it: three times, timed
{
  echo "git ls-remote $REMOTE (key $KEY), three times:"
  for i in 1 2 3; do
    t0=$(date +%s.%N)
    GIT_SSH_COMMAND="ssh -i $KEY -o IdentitiesOnly=yes -o BatchMode=yes -o ConnectTimeout=10 -o StrictHostKeyChecking=accept-new" \
      timeout 30 git ls-remote "$REMOTE" 'refs/heads/main' 'refs/heads/hand' 'refs/heads/answers' 2>&1 | cut -c1-120
    echo "  try $i: exit ${PIPESTATUS[0]} in $(echo "$(date +%s.%N) - $t0" | bc -l 2>/dev/null | cut -c1-6)s"
  done
} > "$OUT/other/git_latency.txt" 2>&1

# ---- the tokens and the cookies out of every text file; a file over 40 MB keeps its last 40 MB
find "$OUT" -type f | while IFS= read -r f; do
  if [ "$(stat -c %s "$f")" -gt "$MAXBYTES" ]; then
    tail -c "$MAXBYTES" "$f" > "$f.tail" && mv "$f.tail" "$f"
  fi
  sed -E -i \
    -e 's/ghp_[A-Za-z0-9]{20,}/<github-token>/g' \
    -e 's/github_pat_[A-Za-z0-9_]{20,}/<github-token>/g' \
    -e 's/sk-ant-[A-Za-z0-9_-]{20,}/<anthropic-key>/g' \
    -e 's/(sessionKey|cf_clearance|__cf_bm|lastActiveOrg|share-session)=[^;" ,\\]+/\1=<cookie>/g' \
    -e 's#(x-access-token:|gong-sisi2131:)[^@/ ]+@#\1<token>@#g' "$f" 2>/dev/null
done

# ---- index (plain, to be read without unpacking), the bundle
( cd "$OUT" && find . -type f -printf '%10s  %p\n' | sort -k2 ) > "$OUT/INDEX.txt"
tar czf "$BASE/$TS.tgz" -C "$BASE" "$TS" 2>/dev/null
SUM=$(sha256sum "$BASE/$TS.tgz" | cut -c1-16)
say "bundle $BASE/$TS.tgz, $(stat -c %s "$BASE/$TS.tgz") bytes, sha256 $SUM…"
cat "$OUT/INDEX.txt" | head -60

# ---- push: a repository of its own, the branch linux1-<time>, three tries
W=$(mktemp -d)
cp "$BASE/$TS.tgz" "$OUT/INDEX.txt" "$OUT/meta.txt" "$W/" 2>/dev/null
(
  cd "$W" && git init -q && git checkout -q -b "$BRANCH" 2>/dev/null
  git remote add origin "$REMOTE"
  git add -A && git -c user.name=claude -c user.email=claude@anthropic.com commit -q -m "linux1 logs $TS: $NOTE"
)
OK=0
for try in 1 2 3; do
  if (cd "$W" && GIT_SSH_COMMAND="ssh -i $KEY -o IdentitiesOnly=yes -o BatchMode=yes -o ConnectTimeout=15 -o ServerAliveInterval=15 -o ServerAliveCountMax=4 -o StrictHostKeyChecking=accept-new" \
      timeout 240 git push -q -f origin "HEAD:refs/heads/$BRANCH"); then OK=1; break; fi
  say "push try $try failed"; sleep 5
done
if [ "$OK" = 1 ]; then
  say "pushed: branch $BRANCH of $REMOTE ($TS.tgz, sha256 $SUM…)"
else
  say "NOT PUSHED: the bundle is $BASE/$TS.tgz — copy it out by hand, or run again"
  exit 1
fi
