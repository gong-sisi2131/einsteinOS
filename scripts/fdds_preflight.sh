#!/usr/bin/env bash
# fdds_preflight.sh — before a run on linux1: every thing that can be found wrong without running is
# found here, since a run is the one chance.  PASS/FAIL a line; exit 1 if any FAIL.
#
#   bash scripts/fdds_preflight.sh
#
# FDDS_EOS_DIR (the checkout the kernel runs from, /root/einsteinos-fiddler), the environment the run
# will have (EINSTEINOS_FDDS_SAZ_REPO, EINSTEINOS_FDDS_SAMPLE, CLAUDE_WEB_ACCOUNTS …) — source the
# env file first: `. /root/fdds-home/fdds.env`
set -u
EOS_DIR="${FDDS_EOS_DIR:-/root/einsteinos-fiddler}"
KEY="${FDDS_LOGS_KEY:-/root/.ssh/dds_saz}"
FAIL=0
ok()   { echo "PASS  $*"; }
bad()  { echo "FAIL  $*"; FAIL=1; }
warn() { echo "WARN  $*"; }

# the code
if [ -d "$EOS_DIR/.git" ]; then
  ok "code: $(git -C "$EOS_DIR" rev-parse --abbrev-ref HEAD) $(git -C "$EOS_DIR" log -1 --format='%h %s' | cut -c1-90)"
  [ -n "$(git -C "$EOS_DIR" status --short | head -1)" ] && warn "the checkout has local changes: $(git -C "$EOS_DIR" status --short | head -3 | tr '\n' ' ')"
else
  bad "no checkout at $EOS_DIR"
fi
command -v go >/dev/null && ok "go: $(go version)" || bad "no go"

# it builds: the kernel, the model and the program as one
if [ -d "$EOS_DIR" ] && command -v go >/dev/null; then
  if (cd "$EOS_DIR" && timeout 280 go build ./examples/claudeweb/ ./model/claudeweb/ ./kernel/ ./cmd/fddsgame/ 2>&1 | tail -15 | tee /tmp/fdds_preflight_build.txt | grep -q .); then
    bad "it does not build:"; sed 's/^/        /' /tmp/fdds_preflight_build.txt
  else
    ok "go build ./examples/claudeweb ./model/claudeweb ./kernel ./cmd/fddsgame"
  fi
fi

# the config of the run
need() { [ -n "${!1:-}" ] && ok "$1 set" || bad "$1 is not set: $2"; }
need EINSTEINOS_FDDS_SAZ_REPO "the capture repository, git@github.com:<owner>/<name>.git"
need CLAUDE_WEB_ACCOUNTS "the accounts file"
if [ -n "${EINSTEINOS_FDDS_SAMPLE:-}" ]; then
  if [ -s "$EINSTEINOS_FDDS_SAMPLE" ]; then
    SZ=$(stat -c %s "$EINSTEINOS_FDDS_SAMPLE")
    ok "sample: $EINSTEINOS_FDDS_SAMPLE ($SZ bytes)"
    [ "$SZ" -gt 204800 ] && warn "the sample is over 200 kB: it is meant to be the decoder's lines for a recorded game (cmd/fddsgame/testdata/1215_decisions.txt, 1.7 kB), not a capture"
  else
    bad "EINSTEINOS_FDDS_SAMPLE=$EINSTEINOS_FDDS_SAMPLE is not a file"
  fi
else
  bad "EINSTEINOS_FDDS_SAMPLE is not set: with no sample there is no pool and no conversation is started before the hand — export EINSTEINOS_FDDS_SAMPLE=$EOS_DIR/cmd/fddsgame/testdata/1215_decisions.txt (in the checkout already)"
fi
echo "      pool: ${EINSTEINOS_FDDS_POOL_N:-3} conversations; effort: ${EINSTEINOS_FDDS_EFFORT:-?}; decoder: ${EINSTEINOS_FDDS_DECODER:-(the pinned one)}"
[ -n "${CLAUDE_WEB_ACCOUNTS:-}" ] && [ -f "$CLAUDE_WEB_ACCOUNTS" ] && ok "accounts file: $(grep -c . "$CLAUDE_WEB_ACCOUNTS") lines" || bad "accounts file not there"

# the log directory is writable
LOG_DIR="${EINSTEINOS_LOG_DIR:-$HOME/.einsteinos/logs}"
mkdir -p "$LOG_DIR" 2>/dev/null && touch "$LOG_DIR/.w" 2>/dev/null && rm -f "$LOG_DIR/.w" && ok "log directory $LOG_DIR" || bad "log directory $LOG_DIR is not writable"
FREE=$(df -Pm "$LOG_DIR" 2>/dev/null | awk 'NR==2{print $4}')
[ "${FREE:-0}" -gt 500 ] && ok "disk: ${FREE} MB free" || bad "disk: ${FREE:-?} MB free"

# tmux keeps a scrollback worth reading
if command -v tmux >/dev/null 2>&1; then
  HL=$(tmux show-options -gv history-limit 2>/dev/null || echo 2000)
  [ "$HL" -ge 50000 ] && ok "tmux history-limit $HL" || warn "tmux history-limit is $HL: set 'tmux set -g history-limit 200000' BEFORE the windows are made (the program's own log file has it all anyway)"
fi

# git to GitHub, as the kernel's ls-remote makes it
if [ -n "${EINSTEINOS_FDDS_SAZ_REPO:-}" ]; then
  t0=$(date +%s.%N)
  OUT=$(GIT_SSH_COMMAND="ssh -i ${EINSTEINOS_FDDS_SAZ_KEY:-$KEY} -o IdentitiesOnly=yes -o BatchMode=yes -o ConnectTimeout=10 -o StrictHostKeyChecking=accept-new" timeout 30 git ls-remote "$EINSTEINOS_FDDS_SAZ_REPO" refs/heads/main refs/heads/hand 2>&1)
  RC=$?
  T=$(echo "$(date +%s.%N) - $t0" | bc -l 2>/dev/null | cut -c1-5)
  [ $RC = 0 ] && ok "ls-remote $EINSTEINOS_FDDS_SAZ_REPO in ${T}s: $(echo "$OUT" | cut -c1-9,41- | tr '\n' ' ')" || bad "ls-remote failed (${T}s): $(echo "$OUT" | head -2)"
fi
[ -f "$KEY" ] && ok "deploy key $KEY (for fdds_collect_logs.sh)" || warn "no deploy key $KEY: fdds_collect_logs.sh will not push"

# the layers: a repository on this machine, and the deploy key able to push their lines
if [ -n "${EINSTEINOS_FDDS_LAYERS:-}" ]; then
  mkdir -p "$(dirname "$EINSTEINOS_FDDS_LAYERS")" 2>/dev/null && touch "$(dirname "$EINSTEINOS_FDDS_LAYERS")/.w" 2>/dev/null && rm -f "$(dirname "$EINSTEINOS_FDDS_LAYERS")/.w" \
    && ok "layers: $EINSTEINOS_FDDS_LAYERS (newest $(N=$(git -C "$EINSTEINOS_FDDS_LAYERS" ls-tree --name-only HEAD 2>/dev/null | grep -E '^[0-9]+$' | sort -n | tail -1); echo "${N:-none: the first is made when the first hand is over}"))" \
    || bad "layers: $(dirname "$EINSTEINOS_FDDS_LAYERS") is not writable"
  if [ -n "${EINSTEINOS_FDDS_SAZ_REPO:-}" ]; then
    # a branch that is not there, dry run: write access is what receive-pack asks of the key, a branch
    # never made — the layers' branch itself, once made, refuses an unrelated commit as not a fast
    # forward: 12/29 09:53 "the key may not push" after layer 1 was pushed with that very key
    T=$(mktemp -d); git -C "$T" init -q
    C=$(git -C "$T" -c user.name=p -c user.email=p@p commit-tree "$(git -C "$T" hash-object -t tree -w /dev/null)" -m preflight)
    OUT=$(cd "$T" && GIT_SSH_COMMAND="ssh -i ${EINSTEINOS_FDDS_SAZ_KEY:-$KEY} -o IdentitiesOnly=yes -o BatchMode=yes -o ConnectTimeout=10" timeout 30 git push --dry-run "$EINSTEINOS_FDDS_SAZ_REPO" "$C:refs/heads/${EINSTEINOS_FDDS_LAYER_BRANCH:-layers}-preflight-$$" 2>&1)
    [ $? = 0 ] && ok "the key may push ${EINSTEINOS_FDDS_LAYER_BRANCH:-layers} (dry run)" || bad "the key may not push the layers' lines: $(echo "$OUT" | head -2) — give the deploy key write access"
    rm -rf "$T"
  fi
else
  warn "EINSTEINOS_FDDS_LAYERS is not set: no layers, layer=- in every line (export EINSTEINOS_FDDS_LAYERS=/root/shared-storage/fdds_layers)"
fi

# nothing of an earlier run left running
OLD=$(pgrep -af 'examples/claudeweb|/claudeweb' 2>/dev/null | grep -v 'pgrep\|preflight' | head -3)
[ -z "$OLD" ] && ok "no claudeweb running" || warn "a claudeweb is running: $OLD"

echo
[ $FAIL = 0 ] && echo "preflight: all clear" || { echo "preflight: FAILED — fix the FAIL lines before the run"; exit 1; }
