#!/usr/bin/env bash
# cyber_baseline.sh — the baseline of moonds' completion standard: Apollo Cyber's own tests,
# started by Apollo's own scripts in Apollo's own dev image, against the Fast-RTPS 1.5.0 (with
# Apollo's patch) that image ships at /usr/local/fast-rtps. What passes here is what moonds,
# installed in its place, must pass; a failure is the reference's only if it fails again alone.
#
#   bash cyber_baseline.sh env       # can this pod run Apollo's container at all
#   bash cyber_baseline.sh speed     # gitee, github and the image registry: through the proxy and direct
#   bash cyber_baseline.sh fetch     # Apollo at the pinned commit (APOLLO_SRC=gitee-git|gitee|github, APOLLO_DIRECT=1: no proxy)
#   bash cyber_baseline.sh start     # Apollo's dev container (docker/scripts/dev_start.sh -y); without
#                                    # docker: its dev image, pulled by the registry API (rootfs)
#   bash cyber_baseline.sh rootfs    # that image unpacked, run without docker (fakechroot; RUNNER=proot: proot)
#   bash cyber_baseline.sh test      # ./apollo.sh test cyber inside it
#   bash cyber_baseline.sh recheck   # each failed target again, alone, with Apollo's own options
#   bash cyber_baseline.sh summary   # the result, and the DDS-touching part of it
#   bash cyber_baseline.sh all       # fetch start test recheck summary
#   bash cyber_baseline.sh bg        # all, detached from the ssh session
#   bash cyber_baseline.sh log       # how far bg has got
#   bash cyber_baseline.sh stop      # stop bg and what it started
#   bash cyber_baseline.sh status    # is the test run working: compilers, bazel's server, downloads
#   bash cyber_baseline.sh diag      # why bazel's actions cannot start under fakechroot
#   bash cyber_baseline.sh jobs      # Apollo's command on one target at 128, 16 and 1 concurrent
#   bash cyber_baseline.sh why       # the tests failing alone again, with Cyber's log: why
#   bash cyber_baseline.sh accept DIR  # moonds' acceptance: Cyber's tests with DIR in place of Fast-RTPS, compared
#   bash cyber_baseline.sh accept-src SRC  # the same, SRC (a CMake project) built inside the image first
#   bash cyber_baseline.sh compare   # the candidate's run against the baseline
set -u
APOLLO_SHA=${APOLLO_SHA:-d53aa3da47a06a08e6d0cd175d5623a34fa0d6aa}
W=${CYBER_BASELINE_DIR:-/root/cyber_baseline}
A=$W/apollo
R=$W/results
HB=$(hostname | cut -c1-12 | sed "s/-*$//")
H=$HB${CYBER_TAG:+-$CYBER_TAG}  # a candidate's run (accept) keeps its files apart: <host>-cand-*
C=apollo_dev_${USER:-root}
mkdir -p "$R"
[ -r /etc/profile.d/proxy.sh ] && . /etc/profile.d/proxy.sh
say() { echo "== $(date -u +%FT%TZ) $*"; }
# 12/15 04:37 the summary of a finished run was empty: Apollo's bazel colours its result lines
# ("<target>  ESC[32mPASSED ESC[0m in …"), and every reading of the log matched words after spaces
plain() { sed 's/\x1b\[[0-9;]*[A-Za-z]//g' "$@"; }
# 12/11 08:58 bg said "already running: pid 38614" after stop had ended it: the pod's pid 1 does not
# reap orphans, so a process that ended stays a zombie, and kill -0 answers for a zombie too
alive() { local st; st=$(awk '{print $3}' "/proc/$1/stat" 2>/dev/null); [ -n "$st" ] && [ "$st" != Z ]; }
group_alive() { local p; for p in $(pgrep -g "$1" 2>/dev/null); do alive "$p" && return 0; done; return 1; }
bg_running() { [ -f "$W/all.pid" ] && group_alive "$(cat "$W/all.pid")"; }

IMG_REG=${IMG_REG:-registry.baidubce.com}  # Apollo's own -g cn mirror (docker/scripts/docker_base.sh)
# 12/11 07:35 the registry gave this realm; 07:47 it sent no WWW-Authenticate at all
IMG_REALM_FALLBACK=${IMG_REALM_FALLBACK:-"https://$IMG_REG/service/token?service=harbor-registry"}
# Apollo's dev image for the pinned commit (its docker/scripts/dev_start.sh, VERSION_X86_64): known
# before the source is, so the image (8.68 GB) is fetched while the source (986 MB) is; fetch
# checks the two agree
IMG_TAG=${IMG_TAG:-dev-x86_64-18.04-20240620_1444}
img_tag() { local t; t=$(sed -n 's/^VERSION_X86_64="\(.*\)"/\1/p' "$A/docker/scripts/dev_start.sh" 2>/dev/null); echo "${t:-$IMG_TAG}"; }
NOPROXY=(env -u http_proxy -u https_proxy -u HTTP_PROXY -u HTTPS_PROXY -u ALL_PROXY -u all_proxy)
# 12/11 the pod has no docker, and AppArmor docker-default denies mount even in a user namespace;
# ptrace works: the dev image runs under proot, /proc /dev /sys bound in, /dev/shm a directory
in_proot() {
  local penv=() v
  while IFS= read -r v; do [ -n "$v" ] && penv+=("$v"); done < "$W/image/env"
  for v in http_proxy https_proxy no_proxy HTTP_PROXY HTTPS_PROXY NO_PROXY; do [ -n "${!v:-}" ] && penv+=("$v=${!v}"); done
  mkdir -p "$W/shm"
  env -i "${penv[@]}" HOME=/root USER=root TERM=xterm proot -r "$W/image/rootfs" \
    -b /proc -b /dev -b /sys -b "$W/shm:/dev/shm" -b /etc/resolv.conf -b /etc/hosts -b "$A:/apollo" \
    -w /apollo /bin/bash -lc "$*"
}
write_fetcher() {
  cat > "$W/fetch_image.py" <<'FETCH_IMAGE_PY'
#!/usr/bin/env python3
"""fetch_image.py REGISTRY REPO TAG OUT [FALLBACK_REALM]

An image pulled by the registry v2 API alone — no docker on the pod (cyber_baseline.sh env,
12/11: docker, podman and nerdctl absent, the docker socket too). Its layers are unpacked into
OUT/rootfs in order, docker's whiteouts applied; its config's Env is written to OUT/env. The
link is unreliable (12/11 07:47 the registry answered 401 to one request and nothing to the next
three): every request is retried, a blob is resumed where it stopped and kept only if its
sha256 is the one the manifest names.
"""
import hashlib, json, os, re, shutil, subprocess, sys, tarfile, time, urllib.request, urllib.error

TRIES = int(os.environ.get("FETCH_TRIES", "8"))
MANIFEST_TYPES = ", ".join([
    "application/vnd.docker.distribution.manifest.v2+json",
    "application/vnd.docker.distribution.manifest.list.v2+json",
    "application/vnd.oci.image.manifest.v1+json",
    "application/vnd.oci.image.index.v1+json"])


def log(*a):
    print("fetch_image:", *a, flush=True)


class Registry:
    def __init__(self, base, repo, fallback_realm=None):
        self.base, self.repo, self.fallback = base.rstrip("/"), repo, fallback_realm
        self.token = None

    def _auth(self, www):
        realm = re.search(r'realm="([^"]+)"', www or "")
        svc = re.search(r'service="([^"]+)"', www or "")
        if realm:
            url = realm.group(1) + ("?service=" + svc.group(1) if svc else "")
        elif self.fallback:
            url = self.fallback
            log("no WWW-Authenticate received; token from the realm measured before:", url)
        else:
            raise RuntimeError("401 without a realm")
        url += ("&" if "?" in url else "?") + "scope=repository:%s:pull" % self.repo
        body = json.loads(self._get(url, auth=False).read())
        self.token = body.get("token") or body.get("access_token")
        if not self.token:
            raise RuntimeError("token endpoint gave no token: keys %s" % sorted(body))

    def _get(self, url, auth=True, headers=None, tries=TRIES):
        last = None
        for i in range(tries):
            h = dict(headers or {})
            if auth and self.token:
                h["Authorization"] = "Bearer " + self.token
            try:
                return urllib.request.urlopen(urllib.request.Request(url, headers=h), timeout=60)
            except urllib.error.HTTPError as e:
                if e.code == 401 and auth:
                    self._auth(e.headers.get("WWW-Authenticate"))
                    last = e
                    continue
                if e.code in (404, 403):
                    raise RuntimeError("%s %s: %s" % (e.code, url, e.read()[:300].decode("utf-8", "replace")))
                last = e
            except Exception as e:  # connection reset, timeout, DNS
                last = e
            log("try %d/%d of %s: %s" % (i + 1, tries, url.split("?")[0], last))
            time.sleep(min(2 ** i, 30))
        raise RuntimeError("gave up on %s: %s" % (url, last))

    def manifest(self, ref):
        r = self._get("%s/v2/%s/manifests/%s" % (self.base, self.repo, ref), headers={"Accept": MANIFEST_TYPES})
        m = json.loads(r.read())
        if "manifests" in m:  # a list: the linux/amd64 one
            pick = [x for x in m["manifests"] if x.get("platform", {}).get("architecture") == "amd64"
                    and x.get("platform", {}).get("os") == "linux"]
            if not pick:
                raise RuntimeError("no linux/amd64 image in the list")
            return self.manifest(pick[0]["digest"])
        return m

    def blob(self, digest, path, size=None):
        algo, want = digest.split(":", 1)
        if os.path.exists(path) and self._sha(path) == want:
            return path
        part = path + ".part"
        for i in range(TRIES):
            have = os.path.getsize(part) if os.path.exists(part) else 0
            if size and have > size:
                os.remove(part); have = 0
            try:
                r = self._get("%s/v2/%s/blobs/%s" % (self.base, self.repo, digest),
                              headers={"Range": "bytes=%d-" % have} if have else None, tries=3)
                mode = "ab" if have and r.status == 206 else "wb"
                with open(part, mode) as f:
                    shutil.copyfileobj(r, f, 1 << 20)
            except Exception as e:
                log("blob %s try %d/%d stopped at %d bytes: %s" % (digest[7:19], i + 1, TRIES,
                    os.path.getsize(part) if os.path.exists(part) else 0, e))
                continue
            got = os.path.getsize(part)
            if size and got < size:  # the connection ended early: the next try resumes from here
                log("blob %s try %d/%d: %d of %d bytes, resuming" % (digest[7:19], i + 1, TRIES, got, size))
                continue
            if self._sha(part) == want:
                os.replace(part, path)
                return path
            if size and os.path.getsize(part) >= size:
                log("blob %s: sha256 mismatch at full size, starting it again" % digest[7:19]); os.remove(part)
        raise RuntimeError("blob %s not fetched whole" % digest)

    @staticmethod
    def _sha(path):
        h = hashlib.sha256()
        with open(path, "rb") as f:
            for c in iter(lambda: f.read(1 << 20), b""):
                h.update(c)
        return h.hexdigest()


def apply_layer(tarpath, root):
    """docker's whiteouts: .wh.NAME removes NAME of the layers below; .wh..wh..opq empties its dir."""
    with tarfile.open(tarpath) as t:
        names = t.getnames()
    for n in names:
        d, b = os.path.split(os.path.normpath(n))
        if b == ".wh..wh..opq":
            target = os.path.join(root, d)
            if os.path.isdir(target) and not os.path.islink(target):
                for e in os.listdir(target):
                    p = os.path.join(target, e)
                    shutil.rmtree(p) if os.path.isdir(p) and not os.path.islink(p) else os.remove(p)
        elif b.startswith(".wh."):
            p = os.path.join(root, d, b[4:])
            if os.path.islink(p) or os.path.isfile(p):
                os.remove(p)
            elif os.path.isdir(p):
                shutil.rmtree(p)
    subprocess.run(["tar", "-xf", tarpath, "-C", root, "--numeric-owner", "-p", "--same-owner",
                    "--exclude=*.wh.*"], check=True)


def probe(r, tag, seconds):
    """FETCH_PROBE: the manifest, then the largest layer for `seconds` — how fast this registry is here."""
    t0 = time.time()
    m = r.manifest(tag)
    layers = m["layers"]
    log("manifest in %.1fs: %d layers, %.2f GB" % (time.time() - t0, len(layers), sum(l["size"] for l in layers) / 1e9))
    big = max(layers, key=lambda l: l["size"])
    resp = r._get("%s/v2/%s/blobs/%s" % (r.base, r.repo, big["digest"]), tries=3)
    got, t0 = 0, time.time()
    while time.time() - t0 < seconds:
        c = resp.read(1 << 20)
        if not c:
            break
        got += len(c)
    dt = time.time() - t0
    log("largest layer (%.2f GB): %.1f MB in %.1fs = %.2f MB/s, served from %s" % (
        big["size"] / 1e9, got / 1e6, dt, got / 1e6 / dt, resp.geturl().split("/")[2]))


def main():
    reg, repo, tag, out = sys.argv[1:5]
    fallback = sys.argv[5] if len(sys.argv) > 5 else None
    root, blobs = os.path.join(out, "rootfs"), os.path.join(out, "blobs")
    if os.environ.get("FETCH_PROBE"):
        return probe(Registry(reg if "://" in reg else "https://" + reg, repo, fallback), tag, float(os.environ["FETCH_PROBE"]))
    if os.path.exists(os.path.join(out, "rootfs.done")):
        log("rootfs already unpacked:", root); return
    os.makedirs(blobs, exist_ok=True)
    r = Registry(reg if "://" in reg else "https://" + reg, repo, fallback)
    m = r.manifest(tag)
    layers = m["layers"]
    log("%s/%s:%s — %d layers, %.1f GB" % (reg, repo, tag, len(layers), sum(l["size"] for l in layers) / 1e9))
    cfg = json.load(open(r.blob(m["config"]["digest"], os.path.join(blobs, "config.json"))))
    for i, l in enumerate(layers):
        p = r.blob(l["digest"], os.path.join(blobs, l["digest"].split(":")[1]), l.get("size"))
        log("layer %d/%d fetched (%.0f MB)" % (i + 1, len(layers), l["size"] / 1e6))
    if os.path.exists(root):
        shutil.rmtree(root)
    os.makedirs(root)
    for i, l in enumerate(layers):
        apply_layer(os.path.join(blobs, l["digest"].split(":")[1]), root)
        log("layer %d/%d unpacked" % (i + 1, len(layers)))
    with open(os.path.join(out, "env"), "w") as f:
        for e in cfg.get("config", {}).get("Env") or []:
            f.write(e + "\n")
    open(os.path.join(out, "rootfs.done"), "w").write("%s/%s:%s %s\n" % (reg, repo, tag, m["config"]["digest"]))
    log("rootfs ready:", root)


if __name__ == "__main__":
    try:
        main()
    except RuntimeError as e:
        log("FAILED:", e); sys.exit(1)
FETCH_IMAGE_PY
}

# ---- fakechroot: the image without ptrace -------------------------------------------------------
# 12/11 10:24 under proot the one tracer ran at 100 % (157 JVM threads behind it) and bazel had loaded
# nothing in 27 min. fakechroot rewrites paths inside each process (LD_PRELOAD): no tracer, no mount.
# Measured in an 18.04 rootfs: bazel 5.2.0 built and tested C++ with the rootfs's gcc 7.3 (host 13.3),
# its test saw VERSION_ID="18.04"; walking /usr cost 0.03 s against proot's 0.12 s. What it needs:
#  - 18.04's libfakechroot.so (glibc 2.27), fetched and checked as apt does (fc_fetch)
#  - the image's absolute links made relative: the kernel resolves an absolute link against the real /
#  - <rootfs><rootfs path> -> the rootfs root: a program started through the image's loader sees its
#    host path as argv[0] (gcc builds its paths from it), and fakechroot prefixes them again
#  - selfexe.so: /proc/self/exe is the loader; bazel opens itself through it
#  - Apollo's tree inside the rootfs (/apollo), no bind mount; /dev/shm a directory of the rootfs
FCR=$W/image/rootfs
FC_LIB=$FCR/usr/lib/x86_64-linux-gnu/fakechroot/libfakechroot.so
FC_SHIM=$FCR/opt/cyber_baseline/selfexe.so
FC_EXCLUDE=/proc:/sys:/dev/null:/dev/zero:/dev/full:/dev/random:/dev/urandom:/dev/tty:/dev/pts:/dev/ptmx:/dev/fd:/dev/stdin:/dev/stdout:/dev/stderr
# fc_fetch DEST: bionic's libfakechroot.so (glibc 2.27, as Apollo's image), verified as apt does:
# InRelease's signature by this machine's Ubuntu keyring, then Packages.gz's sha256 in it, then the .deb's
fc_get() {  # URL FILE: 12/11 21:03 one try each failed (ustc: curl 18 mid-InRelease; archive.ubuntu.com: curl 52)
  local i; for i in 1 2 3 4 5; do curl -fsS --connect-timeout 20 -o "$2" "$1" && return 0; done; return 1
}
fc_fetch() {
  local dest=$1 m t k pg deb want got
  m=$(sed -n 's#^deb \(\[[^]]*\] \)\{0,1\}\(https\{0,1\}://[^ ]*ubuntu[^ ]*\) .*#\2#p' /etc/apt/sources.list 2>/dev/null | head -1)
  for base in ${m:+"$m"} http://archive.ubuntu.com/ubuntu; do
    t=$(mktemp -d)
    k=$(ls /usr/share/keyrings/ubuntu-archive-keyring.gpg 2>/dev/null)
    if ! fc_get "$base/dists/bionic/InRelease" "$t/InRelease"; then echo "  $base: no InRelease"; rm -rf "$t"; continue; fi
    if [ -z "$k" ] || ! gpgv --keyring "$k" "$t/InRelease" >/dev/null 2>&1; then echo "  $base: InRelease not signed by the Ubuntu archive key"; rm -rf "$t"; continue; fi
    want=$(awk '/^SHA256:/{s=1;next} /^[A-Z]/{s=0} s && $3=="universe/binary-amd64/Packages.gz"{print $1}' "$t/InRelease")
    fc_get "$base/dists/bionic/universe/binary-amd64/Packages.gz" "$t/Packages.gz" || { echo "  $base: no Packages.gz"; rm -rf "$t"; continue; }
    got=$(sha256sum "$t/Packages.gz" | cut -d' ' -f1)
    [ -n "$want" ] && [ "$want" = "$got" ] || { echo "  $base: Packages.gz sha256 $got, InRelease says $want"; rm -rf "$t"; continue; }
    pg=$(zcat "$t/Packages.gz" | awk -v RS= '/^Package: libfakechroot\n/ && /Architecture: amd64/')
    deb=$(echo "$pg" | sed -n 's/^Filename: //p'); want=$(echo "$pg" | sed -n 's/^SHA256: //p')
    fc_get "$base/$deb" "$t/lib.deb" || { echo "  $base: no $deb"; rm -rf "$t"; continue; }
    got=$(sha256sum "$t/lib.deb" | cut -d' ' -f1)
    [ "$want" = "$got" ] || { echo "  $base: $deb sha256 $got, Packages says $want"; rm -rf "$t"; continue; }
    dpkg-deb -x "$t/lib.deb" "$t/x" && install -D -m 644 "$t/x/usr/lib/x86_64-linux-gnu/fakechroot/libfakechroot.so" "$dest" \
      && echo "  libfakechroot from $base/$deb, $(echo "$pg" | sed -n 's/^Version: //p'), signature and sha256 checked"
    rm -rf "$t"; [ -f "$dest" ] && return 0
  done
  return 1
}

# 12/15 091c4f44: //cyber/common:file_test was built, and stopped at "error while loading shared
# libraries: libgflags.so.2.2". The image's loader works outside fakechroot: its own search (default
# directories, /etc/ld.so.cache) is the host's, and it is given LD_LIBRARY_PATH as --library-path. The
# directories the image's ld.so.conf lists (Apollo's apollo.conf among them, written as it runs) are
# its library search: read each time, under the image's root, before the standard ones
fc_libdirs() {
  python3 - "$FCR" <<'LIBDIRS_PY'
import glob, os, sys
root = sys.argv[1]; seen = []; out = []
def read(conf):
    if conf in seen or not os.path.isfile(conf): return
    seen.append(conf)
    for line in open(conf, errors="replace"):
        line = line.split("#", 1)[0].strip()
        if not line: continue
        if line.startswith("include"):
            for f in sorted(glob.glob(root + line.split(None, 1)[1].strip())): read(f)
        elif line.startswith("/"):
            d = root + line.rstrip("/")
            if os.path.isdir(d) and d not in out: out.append(d)
read(root + "/etc/ld.so.conf")
print(":".join(out))
LIBDIRS_PY
}
fc_env() {  # the environment a process inside runs with: the image's own, the pod's proxies, fakechroot's
  local v L=$FCR/lib/x86_64-linux-gnu:$FCR/usr/lib/x86_64-linux-gnu:$FCR/usr/lib/x86_64-linux-gnu/fakechroot
  local conf; conf=$(fc_libdirs 2>/dev/null); [ -n "$conf" ] && L=$conf:$L
  FCENV=()
  while IFS= read -r v; do [ -n "$v" ] && FCENV+=("$v"); done < "$W/image/env"
  for v in http_proxy https_proxy no_proxy HTTP_PROXY HTTPS_PROXY NO_PROXY CUSTOM_JOB_ARGS; do [ -n "${!v:-}" ] && FCENV+=("$v=${!v}"); done
  FCENV+=(HOME=/root USER=root TERM=xterm FAKECHROOT=true FAKECHROOT_BASE="$FCR" FAKECHROOT_VERSION=2.19
    FAKECHROOT_EXCLUDE_PATH="$FC_EXCLUDE" FAKECHROOT_ELFLOADER="$FCR/lib64/ld-linux-x86-64.so.2" LD_LIBRARY_PATH="$L"
    FAKECHROOT_CMD_SUBST="/sbin/ldconfig.real=$FCR/opt/cyber_baseline/ldconfig_chroot")
  FCLP=$L
}
in_fakechroot() {
  fc_env
  env -i "${FCENV[@]}" LD_PRELOAD="$FC_SHIM:$FC_LIB" "$FCR/lib64/ld-linux-x86-64.so.2" --library-path "$FCLP" "$FCR/bin/bash" -lc "cd /apollo && $*"
}
# the /proc/self/exe shim, built by the image's gcc whenever its source here differs from the one built
# (12/15: an image prepared before keeps its old shim otherwise)
fc_shim() {
  mkdir -p "$FCR/opt/cyber_baseline"
  local new="$FCR/opt/cyber_baseline/selfexe.c.new"
  cat > "$new" <<'SELFEXE_C'
// selfexe.so: under fakechroot every program is started through the rootfs's own loader
// (FAKECHROOT_ELFLOADER), so /proc/self/exe is the loader. The program is the first argument after
// the loader's own options in /proc/self/cmdline; for /proc/self/exe (and /proc/<own pid>/exe)
// readlink and open answer with it. Everything else passes through.
#define _GNU_SOURCE
#include <dlfcn.h>
#include <fcntl.h>
#include <stdarg.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#include <sys/types.h>
static int is_self(const char *p) {
  char own[64];
  if (!p) return 0;
  if (!strcmp(p, "/proc/self/exe") || !strcmp(p, "/proc/thread-self/exe")) return 1;
  snprintf(own, sizeof own, "/proc/%d/exe", (int)getpid());
  return !strcmp(p, own);
}
/* The program, as libc knows it: started through the image's loader, a program is given its own path
 * as argv[0], which libc keeps as program_invocation_name. 12/15 091c4f44: a Cyber test got
 * "ld-linux-x86-64.so.2" from the command line's reading, in a way this rootfs never showed. */
extern char *program_invocation_name;
static int real_prog_cmdline(char *out, size_t n);
static int real_prog(char *out, size_t n) {
  int l = -1, how = 1;
  const char *loader = getenv("FAKECHROOT_ELFLOADER");
  if (program_invocation_name && program_invocation_name[0] == '/' && (!loader || strcmp(program_invocation_name, loader) != 0)) {
    snprintf(out, n, "%s", program_invocation_name); l = (int)strlen(out);
  }
  if (l <= 0) { l = real_prog_cmdline(out, n); how = 2; }
  if (getenv("CYBER_SHIM_DEBUG")) fprintf(stderr, "selfexe: %s -> %s\n", how == 1 ? "argv[0]" : "cmdline", l > 0 ? out : "(none)");
  return l;
}
static int real_prog_cmdline(char *out, size_t n) {  // loader [--library-path X] [--preload X] [--inhibit-cache] PROG ...
  static char buf[65536]; int fd = open("/proc/self/cmdline", O_RDONLY); if (fd < 0) return -1;
  ssize_t len = read(fd, buf, sizeof buf - 1); close(fd); if (len <= 0) return -1; buf[len] = 0;
  char *a = buf, *end = buf + len; int i = 0;
  const char *loader = getenv("FAKECHROOT_ELFLOADER");
  if (!loader || !strstr(a, "ld-")) return -1;               // not started through the loader
  for (a += strlen(a) + 1; a < end; a += strlen(a) + 1, i++) {
    if (!strcmp(a, "--library-path") || !strcmp(a, "--preload") || !strcmp(a, "--audit")) { a += strlen(a) + 1; continue; }
    if (!strncmp(a, "--", 2)) continue;
    break;
  }
  if (a >= end) return -1;
  if (a[0] != '/') {  // a name found by PATH: what the shell resolved is in /proc/self/... too late; keep realpath of cwd-relative
    char cwd[4096]; if (!getcwd(cwd, sizeof cwd)) return -1; snprintf(out, n, "%s/%s", cwd, a);
  } else snprintf(out, n, "%s", a);
  return (int)strlen(out);
}
ssize_t readlink(const char *p, char *b, size_t n) {
  static ssize_t (*r)(const char *, char *, size_t); if (!r) r = dlsym(RTLD_NEXT, "readlink");
  if (is_self(p)) { char t[4096]; int l = real_prog(t, sizeof t); if (l > 0) { size_t c = (size_t)l < n ? (size_t)l : n; memcpy(b, t, c); return c; } }
  return r(p, b, n);
}
#define OPEN_WRAP(name) int name(const char *p, int f, ...) { \
  static int (*r)(const char *, int, ...); if (!r) r = dlsym(RTLD_NEXT, #name); \
  mode_t m = 0; if (f & O_CREAT) { va_list ap; va_start(ap, f); m = va_arg(ap, mode_t); va_end(ap); } \
  char t[4096]; if (is_self(p) && real_prog(t, sizeof t) > 0) return r(t, f, m); return r(p, f, m); }
OPEN_WRAP(open)
OPEN_WRAP(open64)
SELFEXE_C
  if [ -f "$FC_SHIM" ] && cmp -s "$new" "$FCR/opt/cyber_baseline/selfexe.c"; then rm -f "$new"; return 0; fi
  mv "$new" "$FCR/opt/cyber_baseline/selfexe.c"
  fc_env  # the shim is built by the image's gcc, under fakechroot without it
  env -i "${FCENV[@]}" LD_PRELOAD="$FC_LIB" "$FCR/lib64/ld-linux-x86-64.so.2" --library-path "$FCLP" "$FCR/bin/bash" -c \
    'gcc -Wall -Werror -shared -fPIC -O2 -o /opt/cyber_baseline/selfexe.so /opt/cyber_baseline/selfexe.c -ldl' || { echo "selfexe.so not built"; return 1; }
  echo "  selfexe.so built from this script's source"
}
# 12/15 091c4f44: apollo.sh's CUDA configuration ran "/sbin/ldconfig -p", which died (SIGSEGV):
# ldconfig.real is static, and fakechroot hands every program to the image's loader. In its place
# (FAKECHROOT_CMD_SUBST) a static program, run by the kernel outside fakechroot, chroots into the
# image for real and runs ldconfig.real: "-p" prints the image's cache, a rebuild rebuilds it.
fc_ldconfig() {
  [ -x "$FCR/opt/cyber_baseline/ldconfig_chroot" ] && return 0
  mkdir -p "$FCR/opt/cyber_baseline"
  cat > "$FCR/opt/cyber_baseline/ldconfig_chroot.c" <<'LDCONFIG_C'
/* ldconfig_chroot: what fakechroot runs in place of /sbin/ldconfig.real (FAKECHROOT_CMD_SUBST).
 * ldconfig.real is static, and a static program run under fakechroot dies (SIGSEGV: it is handed to
 * the image's loader). A program run in a command's place is run by the kernel as it is, on the
 * host's paths, outside fakechroot, with the image's root as FAKECHROOT_BASE_ORIG: this one is
 * static too, chroots there for real (CAP_SYS_CHROOT is given in these pods, mount is not) and runs
 * the real ldconfig.real with the same arguments, so "-p" prints the image's cache as it is and a
 * rebuild rebuilds it. */
#include <stdio.h>
#include <stdlib.h>
#include <unistd.h>
int main(int argc, char **argv) {
  const char *base = getenv("FAKECHROOT_BASE_ORIG");
  if (!base || !*base) base = getenv("FAKECHROOT_BASE");
  if (!base || !*base) { fprintf(stderr, "ldconfig_chroot: no FAKECHROOT_BASE_ORIG\n"); return 1; }
  if (chroot(base) != 0) { perror("ldconfig_chroot: chroot"); return 1; }
  if (chdir("/") != 0) { perror("ldconfig_chroot: chdir"); return 1; }
  (void)argc;
  argv[0] = "/sbin/ldconfig.real";
  execv("/sbin/ldconfig.real", argv);
  perror("ldconfig_chroot: /sbin/ldconfig.real");
  return 127;
}
LDCONFIG_C
  fc_env
  env -i "${FCENV[@]}" LD_PRELOAD="$FC_LIB" "$FCR/lib64/ld-linux-x86-64.so.2" --library-path "$FCLP" "$FCR/bin/bash" -c \
    'gcc -static -O2 -Wall -Werror -o /opt/cyber_baseline/ldconfig_chroot /opt/cyber_baseline/ldconfig_chroot.c' \
    || { echo "  ldconfig_chroot not built"; return 1; }
  local c; c=$(in_fakechroot 'ldconfig -p | head -1' 2>/dev/null | tail -1)
  echo "  ldconfig under fakechroot (through a real chroot): $c"
  case "$c" in *"libs found in cache"*) ;; *) echo "  ldconfig -p does not answer"; return 1 ;; esac
}
fc_prepare() {
  if [ -f "$W/image/fakechroot.done" ]; then fc_shim && fc_ldconfig; return; fi
  say "fakechroot: preparing the image"
  if [ ! -f "$FC_LIB" ] && ! fc_fetch "$FC_LIB"; then  # the image's own apt, under proot: short, apt checks its signatures
    echo "  the image's apt, under proot:"
    in_proot 'DEBIAN_FRONTEND=noninteractive apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq libfakechroot' 2>&1 | tail -3 | sed 's/^/    /'
    [ -f "$FC_LIB" ] || { echo "no libfakechroot"; return 1; }
    echo "  libfakechroot from the image's apt"
  fi
  if [ ! -L "$A" ] && [ -d "$A" ]; then  # Apollo's tree into the rootfs; $A stays its path from outside
    rm -rf "$FCR/apollo" && mv "$A" "$FCR/apollo" && ln -s image/rootfs/apollo "$A" || return 1
  fi
  cat > "$W/relink.py" <<'RELINK_PY'
#!/usr/bin/env python3
"""relink.py ROOT [DEBDIR]: links of a rootfs made relative to the rootfs — what fakechroot needs
(an absolute link is resolved by the kernel against the real /), and what keeps every link inside
the folder. With DEBDIR, links the unpacking left as plain files (their target as their content)
are taken from the packages' own manifests (dpkg-deb -c) and made again, relative."""
import os, subprocess, sys
root = os.path.abspath(sys.argv[1])
def rel(path_in_root, target):
    if not target.startswith("/"):
        return target
    return os.path.relpath(target, os.path.dirname(path_in_root)) if os.path.dirname(path_in_root) != "/" else target.lstrip("/") or "."
made = fixed = 0
if len(sys.argv) > 2:
    for deb in sorted(os.listdir(sys.argv[2])):
        if not deb.endswith(".deb"): continue
        out = subprocess.run(["dpkg-deb", "-c", os.path.join(sys.argv[2], deb)], capture_output=True, text=True).stdout
        for line in out.splitlines():
            if not line.startswith("l") or " -> " not in line: continue
            name, target = line.split(None, 5)[5].split(" -> ", 1)
            p = "/" + name.lstrip("./")
            host = root + p
            if os.path.islink(host): continue
            if os.path.isfile(host) or not os.path.exists(host):
                if os.path.isfile(host): os.remove(host)
                os.makedirs(os.path.dirname(host), exist_ok=True)
                os.symlink(rel(p, target), host); made += 1
for d, dirs, files in os.walk(root):
    for n in dirs + files:
        host = os.path.join(d, n)
        if os.path.islink(host):
            t = os.readlink(host)
            if t.startswith("/"):
                p = "/" + os.path.relpath(host, root)
                os.remove(host); os.symlink(rel(p, t), host); fixed += 1
print("relink: %d link(s) made from the manifests, %d absolute link(s) made relative" % (made, fixed))
RELINK_PY
  python3 "$W/relink.py" "$FCR" | sed 's/^/  /'
  local self=$FCR$FCR up                # <rootfs><rootfs path> -> <rootfs>, relative
  # the link sits in <rootfs>/<dirname of rootfs path>: one ".." per component of that dirname
  up=$(echo "${FCR#/}" | awk -F/ '{if (NF==1) {printf "."; exit} for(i=1;i<NF-1;i++) printf "../"; printf ".."}')
  mkdir -p "$(dirname "$self")" && rm -rf "$self" && ln -s "$up" "$self" && echo "  self-link ${self#"$FCR"} -> $up"
  mkdir -p "$FCR/dev" && rm -rf "$FCR/dev/shm" && mkdir -p "$FCR/dev/shm" && chmod 1777 "$FCR/dev/shm"
  cp /etc/resolv.conf "$FCR/etc/resolv.conf" 2>/dev/null; cp /etc/hosts "$FCR/etc/hosts" 2>/dev/null
  mkdir -p "$FCR/opt/cyber_baseline"
  fc_shim || return 1
  local chk
  chk=$(in_fakechroot '. /etc/os-release; echo "$VERSION_ID $(gcc -dumpversion) $(readlink /proc/self/exe)"' 2>/dev/null | tail -1)
  echo "  inside: $chk"
  case "$chk" in 18.04*) ;; *) echo "fakechroot does not run the image"; return 1 ;; esac
  fc_ldconfig || return 1
  touch "$W/image/fakechroot.done"
}

in_container() {
  if command -v docker >/dev/null && docker ps -q --filter "name=$C" | grep -q .; then
    docker exec -u root "$C" bash -lc "cd /apollo && $*"
  elif [ -f "$W/image/rootfs.done" ] && [ "${RUNNER:-fakechroot}" = fakechroot ] && [ -f "$W/image/fakechroot.done" ]; then
    # 12/15 recheck ran with the old shim: only test prepared the image. Every mode does now, the
    # prepared image's check being the shim's source compared and ldconfig's stand-in found
    fc_prepare >&2 || return 1
    in_fakechroot "$*"
  elif [ -f "$W/image/rootfs.done" ]; then
    in_proot "$*"
  else
    echo "neither Apollo's container nor its unpacked image: run '$0 start'" >&2; return 1
  fi
}

case "${1:-}" in
env)
  say "env"
  for t in docker podman nerdctl; do printf '%-8s %s\n' "$t" "$(command -v $t || echo absent)"; done
  [ -S /var/run/docker.sock ] && echo "docker.sock present" || echo "docker.sock absent"
  command -v docker >/dev/null && { docker info --format 'server {{.ServerVersion}}, driver {{.Driver}}, cgroup {{.CgroupVersion}}' 2>&1 | head -3; }
  echo "cpus $(nproc) | mem $(awk '/MemTotal/{printf "%.0f GiB",$2/1048576}' /proc/meminfo) | /dev/shm $(df -h /dev/shm | awk 'NR==2{print $2}') | free on $W: $(df -h "$W" | awk 'NR==2{print $4}') (the dev image and the build need ~60G)"
  echo "os: $(. /etc/os-release 2>/dev/null; echo "$PRETTY_NAME") | kernel $(uname -r) | bazel: $(command -v bazel || echo absent)"
  # without docker the image is fetched by the registry API and run by chroot: what that needs
  for reg in registry-1.docker.io registry.baidubce.com; do
    code=$(curl -s -o /dev/null -w '%{http_code}' --max-time 15 "https://$reg/v2/"); code=${code:-000}
    echo "registry $reg: $code (401/200 = reachable, 000 = not)"
  done
  img_tag=$(img_tag)
  img_tag=${img_tag:-dev-x86_64-18.04-20240620_1444}
  wwa=""; for _ in 1 2 3; do
    wwa=$(curl -s -D - -o /dev/null --max-time 20 https://registry.baidubce.com/v2/ | tr -d '\r' | grep -i '^www-authenticate:' | head -1)
    [ -n "$wwa" ] && break
  done
  echo "  WWW-Authenticate: ${wwa:-(none received)}"
  r_realm=$(echo "$wwa" | sed -n 's/.*realm="\([^"]*\)".*/\1/p'); r_svc=$(echo "$wwa" | sed -n 's/.*service="\([^"]*\)".*/\1/p')
  realm=""; [ -n "$r_realm" ] && realm="$r_realm?service=${r_svc}"
  # 12/15 091c4f44: the token endpoint answered 200 with "token" and "access_token", and sed read none: JSON, read as JSON
  tok=""; [ -n "$realm" ] && tok=$(curl -s --max-time 15 "$realm&scope=repository:apolloauto/apollo:pull" | python3 -c 'import json,sys
try: d=json.load(sys.stdin); print(d.get("token") or d.get("access_token") or "")
except Exception: pass')
  mcode=$(curl -s -o /dev/null -w '%{http_code}' --max-time 20 ${tok:+-H "Authorization: Bearer $tok"} \
    -H 'Accept: application/vnd.docker.distribution.manifest.v2+json' -H 'Accept: application/vnd.oci.image.manifest.v1+json' \
    "https://registry.baidubce.com/v2/apolloauto/apollo/manifests/$img_tag"); mcode=${mcode:-000}
  echo "image apolloauto/apollo:$img_tag on registry.baidubce.com: manifest $mcode (200 = can be fetched) | auth realm: ${realm:-none}"
  if [ "$mcode" != 200 ] && [ -n "$realm" ]; then  # why not: the token, the registry's own error, the tags it has
    tresp=$(curl -s -w ' HTTP%{http_code}' --max-time 15 "$realm&scope=repository:apolloauto/apollo:pull")
    echo "  token endpoint: ${tresp##* } | keys: $(echo "$tresp" | grep -o '"[a-z_]*" *:' | tr -d '": ' | tr '\n' ' ')| token length ${#tok}"
    echo "  manifest error: $(curl -s --max-time 20 ${tok:+-H "Authorization: Bearer $tok"} -H 'Accept: application/vnd.docker.distribution.manifest.v2+json' "https://registry.baidubce.com/v2/apolloauto/apollo/manifests/$img_tag" | head -c 300)"
    tags=$(curl -s --max-time 20 ${tok:+-H "Authorization: Bearer $tok"} "https://registry.baidubce.com/v2/apolloauto/apollo/tags/list")
    echo "  tags/list: $(echo "$tags" | head -c 200) ..."
    echo "  dev-x86_64 tags listed: $(echo "$tags" | grep -o 'dev-x86_64-[^"]*' | sort | tail -5 | tr '\n' ' ')"
  fi
  cap=$(awk '/^CapEff/{print $2}' /proc/self/status)
  bit() { [ $(( 0x$cap >> $1 & 1 )) = 1 ] && echo yes || echo no; }
  echo "caps: chroot $(bit 18) | sys_admin (mount) $(bit 21) | mknod $(bit 27)"
  d=$(mktemp -d); if mount -t tmpfs -o size=1m tmpfs "$d" 2>/dev/null; then echo "mount tmpfs: works"; umount "$d"; else echo "mount tmpfs: denied"; fi; rmdir "$d"
  shm=$(df -k /dev/shm | awk 'NR==2{print $2}')  # remounted at its own size: permission measured, nothing changed
  if mount -o remount,size=${shm}k /dev/shm 2>/dev/null; then echo "/dev/shm can be resized (now $(df -h /dev/shm | awk 'NR==2{print $2}'))"; else echo "/dev/shm cannot be resized"; fi
  unshare -U -r true 2>/dev/null && echo "user namespaces: yes (bazel linux-sandbox can run)" || echo "user namespaces: no (bazel must run --spawn_strategy=local)"
  # without sys_admin here, a user namespace has its own: what a chroot of the image needs, inside one
  echo "seccomp: $(awk '/^Seccomp:/{print ($2==0?"off":$2==2?"filter":"strict")}' /proc/self/status) | apparmor: $(cat /proc/self/attr/current 2>/dev/null || echo none) | no_new_privs: $(awk '/^NoNewPrivs:/{print $2}' /proc/self/status)"
  if command -v python3 >/dev/null; then  # can a process be traced (what proot needs)
    echo "ptrace: $(python3 -c '
import ctypes,os,signal
libc=ctypes.CDLL(None,use_errno=True)
pid=os.fork()
if pid==0:
    r=libc.ptrace(0,0,None,None); os._exit(0 if r==0 else 1)
_,st=os.waitpid(pid,0); print("works" if os.WEXITSTATUS(st)==0 else "denied")' 2>&1)"
  fi
  r=$(unshare -U -r -m --propagation unchanged -p --fork sh -c '
    d=$(mktemp -d); mkdir -p "$d/shm" "$d/proc"
    mount -t tmpfs -o size=2g tmpfs "$d/shm" 2>/dev/null && echo "tmpfs 2G: works ($(df -h "$d/shm" | awk "NR==2{print \$2}"))" || echo "tmpfs 2G: denied"
    mount -t proc proc "$d/proc" 2>/dev/null && echo "proc (new pid ns): works" || echo "proc: denied"
    mkdir -p "$d/b" && mount --bind /etc "$d/b" 2>/dev/null && echo "bind mount: works" || echo "bind mount: denied"
    mkdir -p "$d/dev" && mount --rbind /dev "$d/dev" 2>/dev/null && echo "rbind /dev: works" || echo "rbind /dev: denied"
    chroot / /bin/true 2>/dev/null && echo "chroot: works" || echo "chroot: denied"
  ' 2>&1 | tr '\n' ';')
  echo "inside a user namespace: ${r:-could not enter one}"
  ;;
fetch)
  # 12/11 08:41 measured on the pod: gitee has the commit (its API, direct: 200; through the proxy:
  # 000); git there (GnuTLS) fails its handshake with gitee and github alike, direct or not;
  # github's archive comes only through the proxy (0.35 MB/s; direct 0.02). Tried in turn, each
  # checked (gzip -t, one top directory holding WORKSPACE and docker/scripts/dev_start.sh, git's
  # sha for git): gitee's archive direct, gitee by git direct over TLS 1.2, github's archive.
  say "fetch apollo $APOLLO_SHA (sources: ${APOLLO_SRC:-gitee github})"
  if [ "$(cat "$A/.apollo_sha" 2>/dev/null)" = "$APOLLO_SHA" ]; then echo "already fetched: $A"; exit 0; fi
  tgz=$W/apollo-$APOLLO_SHA.tar.gz
  is_apollo() {  # an archive of Apollo's tree: one top directory with its WORKSPACE and dev_start.sh
    local tops; gzip -t "$1" 2>/dev/null || return 1
    tops=$(tar tzf "$1" | cut -d/ -f1 | sort -u)
    [ "$(echo "$tops" | wc -l)" = 1 ] && tar tzf "$1" "$tops/WORKSPACE" "$tops/docker/scripts/dev_start.sh" >/dev/null 2>&1
  }
  archive() {  # name tries curl-args... : the archive into $tgz
    local name=$1 tries=$2 i; shift 2
    for i in $(seq "$tries"); do
      rm -f "$tgz.part"
      if curl -fsSL --connect-timeout 30 -o "$tgz.part" -w "  $name: http %{http_code}, %{size_download} bytes at %{speed_download} B/s from %{url_effective}\n" "$@" && is_apollo "$tgz.part"; then
        mv "$tgz.part" "$tgz"; echo "  $name: Apollo's tree"; return 0
      fi
      echo "  $name try $i/$tries: not Apollo's tree ($(gzip -t "$tgz.part" 2>&1 | head -1 | cut -c1-60), $(du -m "$tgz.part" 2>/dev/null | cut -f1) MB)"
    done
    return 1
  }
  # 12/11 08:58 gitee's archive, direct, anonymously: a 302 to a signed blazearchive URL (Expires,
  # Signature), 2.5 MB/s, its length announced — and the connection closed at 298 MB, then at 5 MB
  # (curl: (18) transfer closed with outstanding read data remaining). Each try resolves a fresh
  # signed URL and goes on from the bytes it has (curl -C -); a server that answers a range with the
  # whole file (200, not 206) starts the file again rather than doubling it.
  gitee_archive() {
    # 12/11 09:20 the archive came whole in one try, 200 with no length ("985 of 0 MB"), and was
    # thrown away: done was "the length reached or 416". A transfer curl ends without error is
    # checked as it is; one cut short is resumed, or started again where ranges are not honoured
    local i signed code rc have now total="" gpart=$tgz.gitee.part  # its own partial file: the github tries write theirs
    for i in $(seq "${GITEE_TRIES:-30}"); do
      signed=$(curl -s --noproxy '*' -o /dev/null --connect-timeout 30 -w '%{redirect_url}' "$1")
      [ -n "$signed" ] || { echo "  gitee archive try $i: no redirect"; continue; }
      have=$(stat -c %s "$gpart" 2>/dev/null || echo 0)
      code=$(curl -s --noproxy '*' --connect-timeout 30 -C - -o "$gpart" -D "$gpart.hdr" -w '%{http_code}' "$signed"); rc=$?
      [ -z "$total" ] && total=$(tr -d '\r' < "$gpart.hdr" 2>/dev/null | awk 'tolower($1)=="content-range:"{split($3,a,"/"); t=a[2]} tolower($1)=="content-length:"{l=$2} END{print (t!="" ? t : l)}')
      now=$(stat -c %s "$gpart" 2>/dev/null || echo 0)
      echo "  gitee archive try $i: http $code, curl exit $rc, $((now / 1048576)) MB$([ -n "$total" ] && echo " of $((total / 1048576)) MB")"
      if { [ "$rc" = 0 ] || [ "$code" = 416 ] || { [ -n "$total" ] && [ "$now" -ge "$total" ]; }; } && [ "$now" -gt 0 ]; then
        if is_apollo "$gpart"; then mv "$gpart" "$tgz"; rm -f "$gpart.hdr"; echo "  gitee archive: Apollo's tree"; return 0; fi
        echo "  gitee archive: ended but not Apollo's tree ($(gzip -t "$gpart" 2>&1 | head -1 | cut -c1-60)): starting again"
        rm -f "$gpart"; total=""; continue
      fi
      if [ "$have" -gt 0 ] && [ "$code" = 200 ]; then  # cut short, and a range answered with the whole file
        echo "  gitee archive: range not honoured, starting the file again"; rm -f "$gpart"; total=""
      fi
    done
    rm -f "$gpart.hdr"; return 1
  }
  unpack() {
    rm -rf "$A" && mkdir -p "$A" && tar xzf "$tgz" --strip-components=1 -C "$A" 2>"$W/unpack.err" || { cat "$W/unpack.err"; return 1; }
    # its links are the tree's: third_party/grpc -> /opt/apollo/neo/packages/3rd-grpc/latest/src
    # resolves in the image. A tar that keeps links leading outside as plain files gets them back
    local path target n=0
    while IFS=$'\t' read -r path target; do
      [ -L "$A/$path" ] && continue
      rm -f "$A/$path" && ln -s "$target" "$A/$path" && n=$((n+1))
    done < <(tar tvzf "$tgz" | awk '/^l/{p=$6; sub("^[^/]*/","",p); print p "\t" $8}')
    [ "$n" -gt 0 ] && echo "  $n link(s) the unpacking left as files made links again"
    echo "$APOLLO_SHA" > "$A/.apollo_sha"
  }
  got=""
  for src in ${APOLLO_SRC:-gitee github}; do
    case $src in
    gitee)
      c=$(curl -s --noproxy '*' -o /dev/null -w '%{http_code}' --connect-timeout 15 "https://gitee.com/api/v5/repos/ApolloAuto/apollo/commits/$APOLLO_SHA")
      [ "$c" = 200 ] || { echo "  gitee: commit not there (api $c)"; continue; }
      if is_apollo "$tgz" || gitee_archive "https://gitee.com/ApolloAuto/apollo/repository/archive/$APOLLO_SHA.tar.gz"; then
        unpack && got="gitee archive (direct)" && break
      fi
      G=$W/apollo.git-tmp; rm -rf "$G"; git init -q "$G"
      for i in 1 2; do  # GnuTLS's handshake failed at its defaults (12/11 08:41): TLS 1.2
        "${NOPROXY[@]}" git -c http.sslVersion=tlsv1.2 -c http.version=HTTP/1.1 -c http.lowSpeedLimit=1024 -c http.lowSpeedTime=60 \
          -C "$G" fetch -q --depth 1 https://gitee.com/ApolloAuto/apollo.git "$APOLLO_SHA" 2>"$G.err" && break
        echo "  gitee git (TLS 1.2) try $i/2: $(tail -1 "$G.err" | cut -c1-120)"
      done
      if [ "$(git -C "$G" rev-parse FETCH_HEAD 2>/dev/null)" = "$APOLLO_SHA" ]; then
        rm -rf "$A" && mkdir -p "$A" && git -C "$G" archive FETCH_HEAD | tar x -C "$A" && echo "$APOLLO_SHA" > "$A/.apollo_sha" && got="gitee git (direct, TLS 1.2, sha checked)"
        rm -rf "$G" "$G.err"; [ -n "$got" ] && break
      fi
      rm -rf "$G" "$G.err" ;;
    github)
      if is_apollo "$tgz" || archive "github archive" 8 "https://codeload.github.com/ApolloAuto/apollo/tar.gz/$APOLLO_SHA"; then
        unpack && got="github archive (the pod's proxy)" && break
      fi ;;
    esac
  done
  [ -n "$got" ] || { echo "apollo not fetched from: ${APOLLO_SRC:-gitee github}"; exit 1; }
  echo "apollo $APOLLO_SHA from $got: $(find "$A" -type f | wc -l) files at $A"
  echo "$got" > "$A/.apollo_source"
  [ -L "$A/third_party/grpc" ] && echo "third_party links kept (third_party/grpc -> $(readlink "$A/third_party/grpc"))" \
    || echo "WARNING: third_party/grpc is not a link: bazel will not find the image's grpc"
  t=$(sed -n 's/^VERSION_X86_64="\(.*\)"/\1/p' "$A/docker/scripts/dev_start.sh")
  [ "$t" = "$IMG_TAG" ] || { echo "the tree's dev image is $t, not $IMG_TAG fetched with it: IMG_TAG=$t"; exit 1; }
  ;;
start)
  say "start $C"
  command -v docker >/dev/null || { echo "no docker on this pod: its dev image is pulled and run without it"; exec bash "$0" rootfs; }
  (cd "$A" && bash docker/scripts/dev_start.sh -y) 2>&1 | tee "$R/$H-start.log" | grep -E 'ERROR|error|Pull|Start|Finished|image' | tail -15
  docker ps --filter "name=$C" --format '{{.Names}} {{.Image}} {{.Status}}'
  echo "fast-rtps in the image: $(docker exec "$C" bash -c 'ls /usr/local/fast-rtps/lib 2>/dev/null | head -3 | tr "\n" " "')"
  ;;
test)
  say "test cyber in $C (Apollo's own entry: ./apollo.sh test cyber)"
  if [ -f "$W/image/rootfs.done" ] && ! command -v docker >/dev/null && [ "${RUNNER:-fakechroot}" = fakechroot ]; then
    fc_prepare || { say "fakechroot could not be prepared: RUNNER=proot runs it under proot"; exit 1; }
    # 12/15 091c4f44 (jobs mode, //cyber/common:file_test from clean): at --jobs=128 process-wrapper and
    # build-runfiles could not be run now and then, at 16 a repository's unlinkat failed while fetching,
    # at 1 all 979 actions ran. Apollo's own CUSTOM_JOB_ARGS replaces its job arguments: the same, its
    # concurrency CYBER_JOBS (1)
    export CUSTOM_JOB_ARGS="--copt=-mavx2 --host_copt=-mavx2 --jobs=${CYBER_JOBS:-1} --loading_phase_threads=${CYBER_JOBS:-1} --local_ram_resources=HOST_RAM*0.7"
    cat >> "$R/$H-environment.txt" <<'FCENVTXT'
- runner: fakechroot 2.19 (LD_PRELOAD, the image's own libfakechroot), not proot: under proot its one tracer
  ran at 100 % and bazel loaded nothing in 27 min. For it: the image's absolute links are relative, a
  self-link maps the rootfs's host path onto its root, a shim answers /proc/self/exe with the program
  (not the loader), /dev/shm is a directory of the rootfs, /proc /sys and the basic /dev nodes are the pod's;
  ldconfig.real (static, which fakechroot cannot run) is run by a static stand-in under a real chroot;
  the libraries' search is the image's ld.so.conf directories, given to its loader
FCENVTXT
    echo "- concurrency: $CUSTOM_JOB_ARGS (Apollo's CUSTOM_JOB_ARGS; Apollo's own is --jobs=\$(nproc), $(nproc) here):" >> "$R/$H-environment.txt"
    echo "  under fakechroot many threads at once sometimes could not run bazel's own tools" >> "$R/$H-environment.txt"
  fi
  if [ -f "$W/image/rootfs.done" ] && ! command -v docker >/dev/null; then  # no mount, no linux-sandbox
    printf '%s\n' '# cyber_baseline.sh: no mount on this pod (AppArmor docker-default), so no linux-sandbox' \
      'build --spawn_strategy=local' > "$A/.custom.bazelrc"
  fi
  in_container "./apollo.sh test cyber" > "$R/$H-test.log" 2>&1; rc=$?
  grep -E '^\+ bazel test|PASSED|FAILED|TIMEOUT|FLAKY|NO STATUS|Executed|ERROR' "$R/$H-test.log" | tail -40
  echo "TEST_DONE: ./apollo.sh exit $rc (log: $R/$H-test.log)"
  if grep -q 'Build did NOT complete successfully' "$R/$H-test.log"; then  # 12/15 02:31 it ended in ALL_DONE
    echo "BUILD FAILED: these first errors:"; grep -E 'ERROR:' "$R/$H-test.log" | sed 's/^([0-9:]*) //' | awk '!seen[$0]++' | head -5 | cut -c1-250 | sed 's/^/  | /'
  fi
  if ! grep -q '^+ bazel test' "$R/$H-test.log"; then  # 12/11 09:45 it ended before bazel, its reason only in the log
    echo "apollo.sh stopped before bazel; the end of its output:"; tail -40 "$R/$H-test.log" | sed 's/^/  | /'; exit 1
  fi
  ;;
recheck)
  log=$R/$H-test.log
  cmd=$(plain "$log" | grep -m1 '^+ bazel test' | sed 's/^+ //; s/ -- .*$//')
  [ -n "$cmd" ] || { echo "no '+ bazel test' line in $log: run '$0 test' first"; exit 1; }
  echo "Apollo's options: ${cmd#bazel test }"
  : > "$R/$H-recheck.txt"
  failed=$(plain "$log" | grep -E '^//[^ ]+ +(\(cached\) )?(FAILED|TIMEOUT|FLAKY|NO STATUS)' | awk '{print $1}' | sort -u)
  n=$(echo "$failed" | grep -c . || true); i=0
  for t in $failed; do
    i=$((i+1))
    if in_container "$cmd --cache_test_results=no -- $t" > "$R/one.log" 2>&1; then
      echo "PASSES_ALONE $t" | tee -a "$R/$H-recheck.txt"; echo "[$i/$n] passes alone: $t"
    else
      echo "FAILS_ALONE $t" | tee -a "$R/$H-recheck.txt" >/dev/null; echo "[$i/$n] FAILS ALONE: $t"
      grep -E '^\[  FAILED  \]|Failure|Expected|error:' "$R/one.log" | head -5 | sed 's/^/    /'
    fi
  done
  echo "RECHECK_DONE"
  ;;
speed)  # each source for 20 s, through the pod's proxy and directly
  say "speed: 20 s each, through the proxy and direct"
  echo "proxy settings: $(env | grep -iE '^(all|https?|no)_proxy=' | sed 's#//[^@]*@#//#' | tr '\n' ' ')$(git config --global --get-regexp 'https?\.proxy' | tr '\n' ' ')"
  rate() {  # name url: http code, MB in 20 s, MB/s — both ways
    local via r
    for via in proxy direct; do
      if [ $via = direct ]; then r=$(curl -sL --noproxy '*' -o /dev/null --connect-timeout 10 --max-time 20 -w '%{http_code} %{size_download} %{speed_download} %{url_effective}' "$2")
      else r=$(curl -sL -o /dev/null --connect-timeout 10 --max-time 20 -w '%{http_code} %{size_download} %{speed_download} %{url_effective}' "$2"); fi
      echo "${r:-000 0 0 -}" | awk -v n="$1" -v v=$via '{split($4,u,"/"); printf "  %-30s %-6s http %s  %8.1f MB  %7.2f MB/s  from %s\n", n, v, $1, $2/1e6, $3/1e6, u[3]}'
    done
  }
  echo "gitee has $APOLLO_SHA: proxy $(curl -s -o /dev/null -w '%{http_code}' --connect-timeout 15 "https://gitee.com/api/v5/repos/ApolloAuto/apollo/commits/$APOLLO_SHA"), direct $(curl -s --noproxy '*' -o /dev/null -w '%{http_code}' --connect-timeout 15 "https://gitee.com/api/v5/repos/ApolloAuto/apollo/commits/$APOLLO_SHA") (200 = yes)"
  for tls in default tlsv1.2; do  # git over HTTPS, anonymous, direct: a public repository needs no SSH key
    t0=$(date +%s.%N)
    if [ $tls = default ]; then refs=$("${NOPROXY[@]}" git -c http.lowSpeedLimit=1 -c http.lowSpeedTime=20 ls-remote https://gitee.com/ApolloAuto/apollo.git HEAD 2>&1)
    else refs=$("${NOPROXY[@]}" git -c http.sslVersion=tlsv1.2 -c http.lowSpeedLimit=1 -c http.lowSpeedTime=20 ls-remote https://gitee.com/ApolloAuto/apollo.git HEAD 2>&1); fi
    head=$(echo "$refs" | awk '$2=="HEAD"{print $1}')
    echo "  gitee git ls-remote, direct, TLS $tls: $(awk -v a="$t0" -v b="$(date +%s.%N)" 'BEGIN{printf "%.1fs", b-a}') | HEAD ${head:-none ($(echo "$refs" | tail -1 | cut -c1-100))}$([ "$head" = "$APOLLO_SHA" ] && echo ' = the pinned commit')"
  done
  rate "gitee archive" "https://gitee.com/ApolloAuto/apollo/repository/archive/$APOLLO_SHA.tar.gz"
  rate "github codeload" "https://codeload.github.com/ApolloAuto/apollo/tar.gz/$APOLLO_SHA"
  write_fetcher
  tag=$(img_tag); tag=${tag:-dev-x86_64-18.04-20240620_1444}
  for via in proxy direct; do
    echo "  $IMG_REG image $tag, $via:"
    if [ $via = direct ]; then
      "${NOPROXY[@]}" FETCH_PROBE=20 FETCH_TRIES=3 python3 "$W/fetch_image.py" "$IMG_REG" apolloauto/apollo "$tag" "$W/image" "$IMG_REALM_FALLBACK" 2>&1 | sed 's/^/    /'
    else
      FETCH_PROBE=20 FETCH_TRIES=3 python3 "$W/fetch_image.py" "$IMG_REG" apolloauto/apollo "$tag" "$W/image" "$IMG_REALM_FALLBACK" 2>&1 | sed 's/^/    /'
    fi
  done
  ;;
rootfs)
  tag=$(img_tag)
  say "rootfs: $IMG_REG/apolloauto/apollo:$tag, run without docker"
  command -v proot >/dev/null || { apt-get install -y -q proot >/dev/null 2>&1 || { apt-get update -q >/dev/null 2>&1 && apt-get install -y -q proot >/dev/null 2>&1; }; }
  command -v proot >/dev/null || { echo "proot could not be installed by apt: send me 'apt-get install -y proot' output"; exit 1; }
  echo "proot: $(proot --version 2>/dev/null | grep -oE '[0-9]+\.[0-9]+\.[0-9]+' | head -1)"
  mkdir -p "$W/image"
  write_fetcher
  python3 "$W/fetch_image.py" "$IMG_REG" apolloauto/apollo "$tag" "$W/image" "$IMG_REALM_FALLBACK" 2>&1 | tee "$R/$H-rootfs.log" || exit 1
  [ -f "$W/image/rootfs.done" ] || exit 1
  touch "$W/image/rootfs/.dockerenv"  # scripts/apollo.bashrc and env.sh: "in docker" is /.dockerenv
  # 12/11 09:45 apollo.sh's first sudo (scripts/apollo_base.sh: the ld.so.conf.d/apollo.conf it writes
  # on every run) failed under proot: "sudoers.so: Bad address". Inside, all is uid 0 already
  rs=$W/image/rootfs/usr/bin/sudo
  if [ ! -e "$rs.proot-orig" ] && [ -e "$rs" ]; then mv "$rs" "$rs.proot-orig"; fi
  cat > "$rs" <<'SUDO_SHIM'
#!/bin/bash
# cyber_baseline.sh: under proot, sudo cannot load its plugins (ptrace(PEEKDATA): Input/output
# error; sudoers.so: Bad address). Everything here already runs as uid 0, so sudo's options are
# dropped and the command run as it is; the real sudo is /usr/bin/sudo.proot-orig
while [ $# -gt 0 ]; do
  case "$1" in
    -u|-g|-C|-D|-h|-p|-r|-t|-U|-T) shift 2 ;;
    --) shift; break ;;
    -*) shift ;;
    *) break ;;
  esac
done
[ $# -eq 0 ] && exit 0
exec env "$@"
SUDO_SHIM
  chmod 755 "$rs"
  mkdir -p "$W/image/rootfs/apollo"
  # bazel's linux-sandbox mounts; AppArmor denies it here. Apollo's .bazelrc imports this file
  cat > "$R/$H-environment.txt" <<ENVTXT
measured without docker (cyber_baseline.sh rootfs), differences from Apollo's dev container:
- image $(cat "$W/image/rootfs.done") unpacked and run without docker (the runner: below)
- /dev/shm: a directory on disk ($W/shm), not dev_start.sh's 2G tmpfs (pod /dev/shm is 64M and cannot be resized)
- bazel --spawn_strategy=local (written to /apollo/.custom.bazelrc by test): linux-sandbox needs mount
- sudo: runs its command as it is (all is uid 0 here); the image's sudo cannot load its plugins under proot
- network: the pod's own (dev_start.sh uses --net host too)
ENVTXT
  cat "$R/$H-environment.txt"
  echo "inside: $(in_proot 'echo "$(. /etc/os-release; echo $PRETTY_NAME) | bazel $(bazel --version 2>/dev/null | head -1) | fast-rtps $(ls /usr/local/fast-rtps/lib 2>/dev/null | grep -m1 libfastrtps) | in docker: $(test -f /.dockerenv && echo yes)"')"
  ;;
summary)
  log=$R/$H-test.log
  awk -v recheck="$R/$H-recheck.txt" '
    BEGIN { while ((getline l < recheck) > 0) { split(l, f, " "); alone[f[2]] = f[1] } }
    /^\/\/[^ ]+ +(\(cached\) )?(PASSED|FAILED|TIMEOUT|FLAKY|NO STATUS|SKIPPED|FAILED TO BUILD)/ {
      t = $1; s = $0; sub(/^[^ ]+ +(\(cached\) )?/, "", s); sub(/ in [0-9].*$/, "", s)
      if (s != "PASSED" && alone[t] == "PASSES_ALONE") s = "PASSED (alone; failed side by side)"
      st[t] = s
    }
    END {
      for (t in st) { all++; c[st[t]]++; if (t ~ /^\/\/cyber\/(transport|service_discovery)/) { dds++; dc[st[t]]++ } }
      print "cyber tests: " all; for (s in c) printf "  %-40s %d\n", s, c[s]
      print "of which DDS-touching (cyber/transport, cyber/service_discovery): " dds; for (s in dc) printf "  %-40s %d\n", s, dc[s]
      print "--- not passing:"; for (t in st) if (st[t] !~ /^PASSED/) print "  " st[t] "  " t
    }' <(plain "$log") | tee "$R/$H-summary.txt"
  echo "fast-rtps measured against: $(in_container 'ls /usr/local/fast-rtps/lib | grep -m1 libfastrtps' 2>/dev/null), apollo $(cut -c1-8 "$A/.apollo_sha" 2>/dev/null)"
  [ -f "$R/$H-environment.txt" ] && cat "$R/$H-environment.txt" | tee -a "$R/$H-summary.txt"
  ;;
all)
  if command -v docker >/dev/null; then
    for m in fetch start test recheck summary; do bash "$0" "$m" || { say "stopped at $m"; exit 1; }; done
  else  # no docker: the image (8.68 GB) and the source (986 MB) come side by side
    bash "$0" fetch > "$R/$H-fetch.log" 2>&1 & fp=$!
    bash "$0" rootfs || { say "stopped at rootfs"; kill "$fp" 2>/dev/null; exit 1; }
    wait "$fp" || { say "stopped at fetch:"; tail -5 "$R/$H-fetch.log"; exit 1; }
    cat "$R/$H-fetch.log"
    for m in test recheck summary; do bash "$0" "$m" || { say "stopped at $m"; exit 1; }; done
  fi
  say "ALL_DONE"
  ;;
bg)  # all, detached from this ssh session
  if bg_running; then echo "already running: process group $(cat "$W/all.pid")"; ps -o pid,stat,etime,args -g "$(cat "$W/all.pid")" | cut -c1-120; exit 0; fi
  setsid nohup bash "$0" all > "$W/all.log" 2>&1 < /dev/null &
  echo $! > "$W/all.pid"; echo "started: pid $! | progress: bash $0 log"
  ;;
stop)  # bg, and everything it started (it is its own process group)
  if bg_running; then
    g=$(cat "$W/all.pid"); kill -TERM -- "-$g" 2>/dev/null
    for _ in 1 2 3 4 5 6 7 8 9 10; do group_alive "$g" || break; read -r -t 1 _ < /dev/zero 2>/dev/null || true; done
    if group_alive "$g"; then kill -KILL -- "-$g" 2>/dev/null; echo "stopped: process group $g (KILL after TERM)"; else echo "stopped: process group $g"; fi
  else echo "not running$([ -f "$W/all.pid" ] && echo " (process group $(cat "$W/all.pid") has only zombies or nothing left)")"; fi
  ;;
diag)  # 12/15 091c4f44: every action of the test run failed, bazel's server unable to run its
  # process-wrapper (error=2); 02:40 a plain build of protobuf_lite under fakechroot built (34 actions),
  # and the runs that started a server printed nothing the filter knew. What differs, one fact at a time,
  # each with its exit code and the end of its own output
  fc_env; T=${DIAG_TARGET:-//cyber/common:file_test}
  say "diag: process-wrapper, the server's JDK, and $T four ways"
  pw=$(ls "$FCR"/apollo/.cache/bazel/install/*/process-wrapper "$FCR"/root/.cache/bazel/_bazel_root/install/*/process-wrapper 2>/dev/null | head -1)
  echo "--- process-wrapper on the host: ${pw:-none} $( [ -n "$pw" ] && stat -c '%s bytes, mode %a' "$pw")"
  echo "--- run under fakechroot: $(in_container "${pw#"$FCR"} /bin/true && echo ran" 2>&1 | grep -v mesg | tail -1)"
  jr=$(ls "$FCR"/apollo/.cache/bazel/install/*/embedded_tools/jdk/release "$FCR"/root/.cache/bazel/_bazel_root/install/*/embedded_tools/jdk/release 2>/dev/null | head -1)
  echo "--- the server's JDK: $(grep -h JAVA_VERSION= "$jr" 2>/dev/null) $(ls "$(dirname "${jr:-/x}")"/lib/jspawnhelper 2>/dev/null | sed 's#.*/#has #')"
  tl=$(ls -t "$R"/*-test.log 2>/dev/null | head -1)
  ac=$(grep -m1 '^+ bazel test' "$tl" 2>/dev/null | sed 's/^+ //; s/ -- .*$//')  # Apollo's own options
  echo "--- Apollo's command (from ${tl##*/}): ${ac:-none}"
  one() {  # label command: its exit code, its first distinct ERROR lines and its last line; all of it in $R
    # (12/15 03:00 the last lines were only the summary, every cause above them)
    local out rc f="$R/$H-diag-${1%% *}.log"
    out=$(in_container "$2; echo \"rc=\$?\"; bazel shutdown >/dev/null 2>&1" 2>&1 | grep -v mesg | sed 's/\x1b\[[0-9;]*m//g')
    printf '%s\n' "$out" > "$f"
    rc=$(echo "$out" | sed -n 's/^rc=//p' | tail -1)
    echo "--- $1: exit ${rc:-?} (all of it: ${f##*/})"
    echo "$out" | grep -E 'ERROR:|error:|Cannot run program|No such file' | sed 's/^([0-9:]*) //' | awk '!seen[$0]++' | head -4 | cut -c1-260 | sed 's/^/    /'
    echo "$out" | grep -v '^rc=' | grep -v '^\s*$' | tail -1 | cut -c1-200 | sed 's/^/    /'
  }
  one "A plain build, --jobs=128" "bazel build --jobs=128 $T"
  one "B the same, a server started with launchMechanism=VFORK" "bazel --host_jvm_args=-Djdk.lang.Process.launchMechanism=VFORK build --jobs=128 $T"
  [ -n "$ac" ] && one "C Apollo's own test command, on $T only" "$ac -- $T"
  [ -n "$ac" ] && one "D the same inside Apollo's environment (scripts/apollo.bashrc)" "source scripts/apollo.bashrc >/dev/null 2>&1; $ac -- $T"
  ;;
jobs)  # 12/15 03:12 diag: the same commands failed at different places run to run (a repository's
  # unlinkat while fetching, process-wrapper's exec while building), where many threads do it at once;
  # fakechroot 2.19 rewrites paths in each process, and a vfork'd child shares its parent's memory. Apollo's
  # command on one target, its concurrency alone changed (Apollo's own CUSTOM_JOB_ARGS will carry it),
  # each from a clean output and a new server
  fc_env; T=${DIAG_TARGET:-//cyber/common:file_test}
  tl=$(ls -t "$R"/*-test.log 2>/dev/null | head -1)
  ac=$(grep -m1 '^+ bazel test' "$tl" 2>/dev/null | sed 's/^+ //; s/ -- .*$//')
  [ -n "$ac" ] || { echo "no Apollo command in a test log: run '$0 test' once first"; exit 1; }
  say "jobs: $T by Apollo's command, at ${DIAG_JOBS:-128 16 1} concurrent"
  for n in ${DIAG_JOBS:-128 16 1}; do
    f="$R/$H-jobs-$n.log"; s0=$(date +%s)
    in_container "bazel clean >/dev/null 2>&1; $ac --jobs=$n --loading_phase_threads=$n -- $T; echo \"rc=\$?\"; bazel shutdown >/dev/null 2>&1" 2>&1 \
      | grep -v mesg | sed 's/\x1b\[[0-9;]*m//g' > "$f"
    rc=$(sed -n 's/^rc=//p' "$f" | tail -1)
    echo "--- --jobs=$n: exit ${rc:-?} in $(( $(date +%s) - s0 ))s, $(grep -c 'Cannot run program' "$f") process-wrapper failure(s), $(grep -c 'unlinkat' "$f") unlinkat failure(s) (${f##*/})"
    grep -E 'ERROR:|Cannot run program' "$f" | sed 's/^([0-9:]*) //' | awk '!seen[$0]++' | head -2 | cut -c1-220 | sed 's/^/    /'
    grep -E 'PASSED|FAILED TO BUILD|Executed|Build completed' "$f" | tail -2 | cut -c1-160 | sed 's/^/    /'
  done
  ;;
why)  # each test recheck found failing alone, run again with Cyber's own log on its output: the
  # reason it gave. 12/15 the shm tests' "create shm failed, error code: ..." was in no file looked in:
  # bazel's test environment carries no GLOG_log_dir, so Cyber logged into the test's runfiles directory
  log=$R/$H-test.log
  cmd=$(plain "$log" | grep -m1 '^+ bazel test' | sed 's/^+ //; s/ -- .*$//')
  [ -n "$cmd" ] || { echo "no '+ bazel test' line in $log: run '$0 test' first"; exit 1; }
  targets=${WHY_TARGETS:-$(awk '$1=="FAILS_ALONE"{print $2}' "$R/$H-recheck.txt" 2>/dev/null)}
  [ -n "$targets" ] || { echo "nothing failed alone in $R/$H-recheck.txt"; exit 0; }
  for t in $targets; do
    f="$R/$H-why-$(echo "${t#//}" | tr '/:' '__').log"
    in_container "$cmd --cache_test_results=no --test_output=all --test_env=GLOG_alsologtostderr=1 --test_env=GLOG_minloglevel=0 -- $t" 2>&1 \
      | grep -v mesg | sed 's/\x1b\[[0-9;]*[A-Za-z]//g' > "$f"
    echo "=== $t (all of it: ${f##*/})"
    echo "--- Cyber's errors and warnings:"
    grep -E '^[EWF][0-9]{4} ' "$f" | sed -E 's/^([EWF])[0-9]{4} [0-9:.]+ +[0-9]+ /\1 /' | awk '!seen[$0]++' | head -8 | cut -c1-220 | sed 's/^/    /'
    echo "--- shared memory:"
    grep -iE 'shm|segment|notifier|arena' "$f" | grep -vE '^\[|Executing|PASSED|FAILED|^//' | sed -E 's/^[IEWF][0-9]{4} [0-9:.]+ +[0-9]+ //' | awk '!seen[$0]++' | head -8 | cut -c1-220 | sed 's/^/    /'
    echo "--- what the assertions got:"
    grep -A1 -E 'Which is:|Actual:|Value of:' "$f" | grep -E 'Which is:|Actual:|Value of:' | head -6 | cut -c1-200 | sed 's/^/    /'
  done
  echo WHY_DONE
  ;;
accept)  # moonds' completion standard: Cyber's own tests, by Apollo's own entry, with a candidate in
  # place of the image's Fast-RTPS; then compare. The candidate is an install tree giving the 1.x API Cyber
  # is written against (include/fastrtps/Domain.h, lib/libfastrtps.so*), built for the image (glibc 2.27)
  cand=${2:?give the candidate install directory (include/fastrtps/..., lib/libfastrtps.so*)}
  cand=$(readlink -f "$cand")
  { [ -f "$cand/include/fastrtps/Domain.h" ] && ls "$cand"/lib/libfastrtps.so* >/dev/null 2>&1; } \
    || { echo "not a Fast-RTPS 1.x install: $cand/include/fastrtps/Domain.h or $cand/lib/libfastrtps.so* missing"; exit 1; }
  [ -f "$W/image/rootfs.done" ] || { echo "no image: run '$0 start' first"; exit 1; }
  [ -f "$R/$HB-test.log" ] || { echo "no baseline ($R/$HB-test.log): run '$0 test' with Apollo's own Fast-RTPS first"; exit 1; }
  fr=$FCR/usr/local/fast-rtps
  stock=$(find "$fr/lib/" "$fr.stock/lib/" -maxdepth 1 -name 'libfastrtps.so.*' -printf '%f\n' 2>/dev/null | head -1)
  say "accept: $cand in place of Apollo's ${stock:-Fast-RTPS}"
  [ -e "$fr.stock" ] || mv "$fr" "$fr.stock" || exit 1   # Apollo's own, kept
  restore() { rm -rf "$fr" && mv "$fr.stock" "$fr" && echo "Apollo's own Fast-RTPS is back at /usr/local/fast-rtps"; }
  trap restore EXIT
  rm -rf "$fr" && cp -a "$cand" "$fr" && echo "$cand" > "$fr/.candidate" || exit 1
  # a clean output: Cyber is built against the candidate, not against what the baseline built
  [ "${ACCEPT_DRY:-0}" = 1 ] || in_container "bazel clean --expunge >/dev/null 2>&1"
  if [ "${ACCEPT_DRY:-0}" != 1 ]; then CYBER_TAG=cand bash "$0" test; CYBER_TAG=cand bash "$0" recheck; fi
  restore; trap - EXIT
  [ "${ACCEPT_DRY:-0}" = 1 ] || in_container "bazel clean --expunge >/dev/null 2>&1"
  bash "$0" compare
  ;;
accept-src)  # accept, from a source tree built inside the image: a library built on this pod (Ubuntu
  # 20.04, glibc 2.31) wants symbols the image's glibc 2.27 has not, and would fail as the environment's
  src=$(readlink -f "${2:?give the candidate source tree (a CMake project installing include/fastrtps, lib/libfastrtps.so*)}")
  [ -f "$src/CMakeLists.txt" ] || { echo "no CMakeLists.txt in $src"; exit 1; }
  [ -f "$W/image/rootfs.done" ] || { echo "no image: run '$0 start' first"; exit 1; }
  say "accept-src: $src, built by the image's own cmake and gcc"
  rm -rf "$FCR/opt/accept-src" "$FCR/opt/accept-build" "$FCR/opt/accept-install" && mkdir -p "$FCR/opt/accept-src"
  tar -C "$src" --exclude=.git --exclude=build --exclude='bazel-*' -cf - . | tar -C "$FCR/opt/accept-src" -xf - || exit 1
  # (no -S/-B: Ubuntu 18.04's cmake is 3.10, and they came in 3.13)
  in_container "mkdir -p /opt/accept-build && cd /opt/accept-build && cmake /opt/accept-src -DCMAKE_BUILD_TYPE=Release -DCMAKE_INSTALL_PREFIX=/opt/accept-install \
    && make -j$(nproc) && make install" > "$R/$H-accept-build.log" 2>&1 \
    || { echo "the candidate did not build in the image ($R/$H-accept-build.log):"; tail -15 "$R/$H-accept-build.log"; exit 1; }
  echo "built and installed in the image: $(find "$FCR/opt/accept-install" -name 'libfastrtps.so*' -printf '%f ' 2>/dev/null)"
  exec bash "$0" accept "$FCR/opt/accept-install"
  ;;
compare)  # every test passing with Apollo's own Fast-RTPS (side by side, or alone in recheck) must pass with
  # the candidate; what fails with both is the baseline's, not the candidate's
  python3 - "$R/$HB-test.log" "$R/$HB-recheck.txt" "$R/$HB-cand-test.log" "$R/$HB-cand-recheck.txt" <<'COMPARE_PY' | tee "$R/$HB-compare.txt"
import re, sys, os
def results(log, recheck):
    st = {}
    if not os.path.exists(log): return None
    for line in open(log, errors="replace"):
        line = re.sub(r"\x1b\[[0-9;]*[A-Za-z]", "", line)
        m = re.match(r"^(//\S+)\s+(?:\(cached\) )?(PASSED|FAILED TO BUILD|FAILED|TIMEOUT|FLAKY|NO STATUS|SKIPPED)", line)
        if m: st[m.group(1)] = m.group(2)
    if os.path.exists(recheck):
        for line in open(recheck):
            p = line.split()
            if len(p) == 2 and p[0] == "PASSES_ALONE": st[p[1]] = "PASSED (alone)"
    return st
base = results(sys.argv[1], sys.argv[2]); cand = results(sys.argv[3], sys.argv[4])
if base is None or cand is None:
    print("missing:", sys.argv[1] if base is None else sys.argv[3]); sys.exit(1)
ok = lambda s: s is not None and s.startswith("PASSED")
required = sorted(t for t, s in base.items() if ok(s))
regress = [t for t in required if not ok(cand.get(t))]
better = sorted(t for t, s in base.items() if not ok(s) and ok(cand.get(t)))
both = sorted(t for t, s in base.items() if not ok(s) and not ok(cand.get(t)))
dds = lambda t: t.startswith(("//cyber/transport", "//cyber/service_discovery"))
print(f"baseline: {len(required)} of {len(base)} pass with Apollo's own Fast-RTPS ({sum(map(dds, required))} DDS-touching)")
print(f"candidate: {sum(ok(cand.get(t)) for t in required)} of those {len(required)} pass")
for t in regress: print(f"  REGRESSION {cand.get(t, 'not run')}  {t}{'  (DDS)' if dds(t) else ''}")
for t in better: print(f"  now passes  {t}")
for t in both: print(f"  fails with both (the baseline's)  {t}")
print("ACCEPTED" if not regress else f"NOT ACCEPTED: {len(regress)} test(s) passing with Apollo's own Fast-RTPS fail with the candidate")
COMPARE_PY
  ;;
status)  # is the test run working or stuck: the time, the log's end, compilers, bazel's server, fetched repos
  echo "now $(date -u +%T) UTC | bg: $(bg_running && echo running || echo 'not running')"
  echo "--- test log, last lines:"; tail -4 "$(ls -t "$R"/*-test.log 2>/dev/null | head -1)" 2>/dev/null | cut -c1-160
  # 12/15 04:20 under fakechroot every process is named after the image's loader (ld-linux-x86-64):
  # compilers and the JVM are found by their command lines
  echo "--- compilers running: $(ps -eo stat=,args= | awk '$1 !~ /^Z/ && /\/(cc1plus|cc1|collect2|ld\.gold|ld) /' | wc -l) (zombies left out: this pod's pid 1 does not reap)"
  # 12/11 10:13 bazel took 16 min from its invocation to its first line: proot traces every syscall
  # of every process in the image through one tracer. A tracer near 100 % is the bottleneck
  echo "--- proot (the one tracer every process in the image goes through): $(ps -eo stat=,pcpu=,nlwp=,etime=,comm= | awk '$1 !~ /^Z/ && $5=="proot" {n++; c+=$2; if ($2>m) m=$2} END {printf "%d process(es), busiest %.0f %% cpu, all %.0f %%", n, m, c}')"
  echo "--- the JVM: $(ps -eo stat=,nlwp=,args= | awk '$1 !~ /^Z/ && /jdk\/bin\/java|bazel\(/ {print $2 " threads"}' | head -1)"
  echo "--- busiest bazel/java processes (elapsed, %cpu, rss KB):"
  ps -eo stat=,etime=,pcpu=,rss=,args= --sort=-pcpu | awk '$1 !~ /^Z/ && /jdk\/bin\/java|bazel\(|bazel-real/' | cut -d' ' -f2- | head -3 | cut -c1-140
  # 12/11 10:09 not under the image's /root/.cache/bazel/_bazel_root: wherever bazel's server log is,
  # the output base is the directory holding it
  jl=$(find "$W/image/rootfs/root/.cache" "$A/.cache" -maxdepth 6 -name 'java.log' 2>/dev/null | head -1)
  if [ -n "$jl" ]; then
    ob=$(dirname "$jl")
    echo "--- bazel output base ${ob#"$W"/image/rootfs}: $(ls "$ob/external" 2>/dev/null | wc -l) external repos, log $(du -h "$(readlink -f "$jl")" | cut -f1)"
    echo "--- its server log, last lines:"; tail -6 "$(readlink -f "$jl")" | cut -c1-170
    echo "--- downloads it logged: $(grep -cE 'Download|download' "$(readlink -f "$jl")") (last:)"; grep -hE 'Download|download' "$(readlink -f "$jl")" | tail -2 | cut -c1-170
  else echo "--- no java.log under the image's /root/.cache or /apollo/.cache"; fi
  ;;
log)
  if bg_running; then st="running (process group $(cat "$W/all.pid"))"; else st="not running"; fi
  echo "== all: $st | $W/all.log, last 25 lines:"; tail -n 25 "$W/all.log" 2>/dev/null
  ;;
*)
  sed -n '2,29p' "$0"
  ;;
esac
