# fddsrelay and `fddspc1 -fast`: PC1's pushes and reads without a new connection each time

12/18 PC1, through SSR, a segment pushed in 4.7 s (git's push alone 3.4 s), and an answer shown 9-12 s
after the draw where the player plays in about ten.  A git process opens its own connection every
time: the SOCKS connect to SSR, TCP and TLS to GitHub, the credential helper, then its two HTTP
round trips.  Two programs keep one connection open instead.

Measured on the real repository (`cmd/ghfastbench`), the link standing in for SSR a SOCKS5 proxy
that holds each chunk 150 ms each way (300 ms round trip, +300 ms for each connect):

| what | git, a process each | through the relay | API, kept connection |
|---|---|---|---|
| push of a segment, main and hand together | 2.50 s | 1.56 s | 2.50 s (commit 1.6 + hand 0.9) |
| a look at the answers branch, nothing new | 1.75 s (`ls-remote`) | 0.77 s | 0.52 s (304) |
| a look when an answer is there | 3.5 s (`ls-remote` + `fetch`) | 1.5 s | 0.52 s (the commits come with it) |

On the direct link of the sandbox (about 120 ms) the API commit is slower than git's push (1.76 s
against 1.03 s): GitHub takes about a second to make a commit through its API and half a second to
move a ref, so the writes go by git, through the relay, and only the reads by the API.

## On PC1

    go run ./cmd/fddsrelay -git-repo ..\dds_einsteinOS          # window 1: keeps the connection to GitHub
    powershell -ExecutionPolicy Bypass -File einsteinOS\fiddler\send_segments.ps1 `
        -GitRepo ..\dds_einsteinOS -Relay http://127.0.0.1:8866   # window 2 (branch fiddler_dds-relay)
    go run ./cmd/fddspc1 -git-repo ..\dds_einsteinOS -calibrate ..\calibrate   # window 3: -fast is on

* `fddsrelay` takes the clone's `origin` (with its token) and the clone's `http.proxy`
  (`socks5h://127.0.0.1:1080`), so it goes out as git did.  It listens on this machine only, serves
  that one repository and git's three paths, and puts its own token on what it forwards.
* `send_segments.ps1 -Relay` looks at `/healthz` every 5 s: the push goes to the relay while it
  answers, to `origin` when it does not, and to `origin` at once (said in the log, the relay left alone
  for 30 s) when a push through the relay fails.  A refusal by the branch (`fetch first`) is
  git's own and handled as before.
* `fddspc1 -fast` (the default) reads the `answers` branch with a conditional request (ETag, 304 for
  nothing new, which GitHub does not count against its rate limit) on a connection kept open;
  when it fails git reads for 10 s, then the API is tried again.  `-fast=false` is git alone.
  The token must be in the clone's origin address or in `GITHUB_TOKEN`.

## What it does not change

* The commits are git's: author, message, the files, `--atomic`, `main` and `hand` to the same
  commit, the local clone in step.  linux1 reads the same refs.
* GitHub's secondary limits (80 requests a minute and 500 an hour that create content) are
  written for its REST and GraphQL API; the relay carries git's own protocol, and `fddspc1`
  only reads through the API.  The API client (`net/ghfast`.Client) that can write keeps its own
  budget below those numbers (60 a minute, 450 an hour) and fails at once, for the caller to use git,
  when GitHub asks for a pause.  Nothing here has been run for hours against GitHub: watch the
  relay's log for 403 and 429.

## Measuring it again

    set FDDS_REPO=https://<user>:<token>@github.com/<owner>/<repo>
    go run ./cmd/ghfastbench -n 8 -delay 150ms

It uses temporary `fast-test-*` branches and deletes them.  Without `-delay` the link is the
machine's own; PC1 should be measured without it, as the real thing.

## Sending all the logs at once

Each window writes a file as well as the screen; `fiddler/collect_logs.ps1` (branch fiddler_dds) gathers
them and pushes one snapshot to the branch `logs` of the capture repository, to be read from there:

    powershell -ExecutionPolicy Bypass -File einsteinOS\fiddler\collect_logs.ps1 -Note "20:51 the disc was left of the card"
    powershell -ExecutionPolicy Bypass -File einsteinOS\fiddler\collect_logs.ps1 -Every 60     # again every minute

* from `Captures\`: `fdds\send_segments.log`, `fddspc1.log`, `fddspc1.jsonl`, `fddsrelay.log` (also the one in
  `einsteinOS-pc1\`), the newest `fdds\<capture>\fdds.log`, the newest pictures of `calibrate\`, and `info.txt`
  (the code each clone is at, the programs running, the screen's and the game window's rectangles).
* tokens are taken out of every text first; the branch is rewritten each time, one commit.
* start `fddspc1` with `-log ..\fddspc1.log -calibrate ..\calibrate` so that the files are where it looks.

### Are the coordinates right

`fddspc1` writes one line to `fddspc1.jsonl` for each answer: the hand, the canvas as measured
(`WxH+titlebar`), the client area's size and its origin on the screen, the slot (its place from the left,
its bounds, its centre in client pixels, the titlebar in them), where the disc went on the screen
(`disc_screen`: x, y, radius), and whether that is inside the client area.  With `-calibrate` it also saves
`<time>_seq<N>_marker.jpg` 350 ms after the disc is up — the game window and 150 px around it, the disc in it
(layered windows included) — and `<time>_seq<N>_overlay.png`, the slots drawn on the window.  A disc that
falls off its card can then be told as a wrong canvas, a wrong origin or a wrong slot from the numbers.
