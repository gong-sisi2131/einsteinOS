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
#   bash cyber_baseline.sh rootfs    # that image unpacked, run by proot (no docker, no mount needed)
#   bash cyber_baseline.sh test      # ./apollo.sh test cyber inside it
#   bash cyber_baseline.sh recheck   # each failed target again, alone, with Apollo's own options
#   bash cyber_baseline.sh summary   # the result, and the DDS-touching part of it
#   bash cyber_baseline.sh all       # fetch start test recheck summary
#   bash cyber_baseline.sh bg        # all, detached from the ssh session
#   bash cyber_baseline.sh log       # how far bg has got
#   bash cyber_baseline.sh stop      # stop bg and what it started
#   bash cyber_baseline.sh status    # is the test run working: compilers, bazel's server, downloads
set -u
APOLLO_SHA=${APOLLO_SHA:-d53aa3da47a06a08e6d0cd175d5623a34fa0d6aa}
W=${CYBER_BASELINE_DIR:-/root/cyber_baseline}
A=$W/apollo
R=$W/results
H=$(hostname | cut -c1-12 | sed "s/-*$//")
C=apollo_dev_${USER:-root}
mkdir -p "$R"
[ -r /etc/profile.d/proxy.sh ] && . /etc/profile.d/proxy.sh
say() { echo "== $(date -u +%FT%TZ) $*"; }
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

fc_env() {  # the environment a process inside runs with: the image's own, the pod's proxies, fakechroot's
  local v L=$FCR/lib/x86_64-linux-gnu:$FCR/usr/lib/x86_64-linux-gnu:$FCR/usr/lib/x86_64-linux-gnu/fakechroot
  FCENV=()
  while IFS= read -r v; do [ -n "$v" ] && FCENV+=("$v"); done < "$W/image/env"
  for v in http_proxy https_proxy no_proxy HTTP_PROXY HTTPS_PROXY NO_PROXY; do [ -n "${!v:-}" ] && FCENV+=("$v=${!v}"); done
  FCENV+=(HOME=/root USER=root TERM=xterm FAKECHROOT=true FAKECHROOT_BASE="$FCR" FAKECHROOT_VERSION=2.19
    FAKECHROOT_EXCLUDE_PATH="$FC_EXCLUDE" FAKECHROOT_ELFLOADER="$FCR/lib64/ld-linux-x86-64.so.2" LD_LIBRARY_PATH="$L")
  FCLP=$L
}
in_fakechroot() {
  fc_env
  env -i "${FCENV[@]}" LD_PRELOAD="$FC_SHIM:$FC_LIB" "$FCR/lib64/ld-linux-x86-64.so.2" --library-path "$FCLP" "$FCR/bin/bash" -lc "cd /apollo && $*"
}
fc_prepare() {
  [ -f "$W/image/fakechroot.done" ] && return 0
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
  cat > "$FCR/opt/cyber_baseline/selfexe.c" <<'SELFEXE_C'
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
static int real_prog(char *out, size_t n) {  // loader [--library-path X] [--preload X] [--inhibit-cache] PROG ...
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
  fc_env  # the shim is built by the image's gcc, under fakechroot without it
  env -i "${FCENV[@]}" LD_PRELOAD="$FC_LIB" "$FCR/lib64/ld-linux-x86-64.so.2" --library-path "$FCLP" "$FCR/bin/bash" -c \
    'gcc -Wall -Werror -shared -fPIC -O2 -o /opt/cyber_baseline/selfexe.so /opt/cyber_baseline/selfexe.c -ldl' || { echo "selfexe.so not built"; return 1; }
  local chk
  chk=$(in_fakechroot '. /etc/os-release; echo "$VERSION_ID $(gcc -dumpversion) $(readlink /proc/self/exe)"' 2>/dev/null | tail -1)
  echo "  inside: $chk"
  case "$chk" in 18.04*) ;; *) echo "fakechroot does not run the image"; return 1 ;; esac
  touch "$W/image/fakechroot.done"
}

in_container() {
  if command -v docker >/dev/null && docker ps -q --filter "name=$C" | grep -q .; then
    docker exec -u root "$C" bash -lc "cd /apollo && $*"
  elif [ -f "$W/image/rootfs.done" ] && [ "${RUNNER:-fakechroot}" = fakechroot ] && [ -f "$W/image/fakechroot.done" ]; then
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
  tok=""; [ -n "$realm" ] && tok=$(curl -s --max-time 15 "$realm&scope=repository:apolloauto/apollo:pull" | sed -n 's/.*"\(access_\)\{0,1\}token" *: *"\([^"]*\)".*/\2/p' | head -1)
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
  command -v docker >/dev/null || { echo "no docker on this pod: its dev image is pulled and run by proot instead"; exec bash "$0" rootfs; }
  (cd "$A" && bash docker/scripts/dev_start.sh -y) 2>&1 | tee "$R/$H-start.log" | grep -E 'ERROR|error|Pull|Start|Finished|image' | tail -15
  docker ps --filter "name=$C" --format '{{.Names}} {{.Image}} {{.Status}}'
  echo "fast-rtps in the image: $(docker exec "$C" bash -c 'ls /usr/local/fast-rtps/lib 2>/dev/null | head -3 | tr "\n" " "')"
  ;;
test)
  say "test cyber in $C (Apollo's own entry: ./apollo.sh test cyber)"
  if [ -f "$W/image/rootfs.done" ] && ! command -v docker >/dev/null && [ "${RUNNER:-fakechroot}" = fakechroot ]; then
    fc_prepare || { say "fakechroot could not be prepared: RUNNER=proot runs it under proot"; exit 1; }
    cat >> "$R/$H-environment.txt" <<'FCENVTXT'
- runner: fakechroot 2.19 (LD_PRELOAD, the image's own libfakechroot), not proot: under proot its one tracer
  ran at 100 % and bazel loaded nothing in 27 min. For it: the image's absolute links are relative, a
  self-link maps the rootfs's host path onto its root, a shim answers /proc/self/exe with the program
  (not the loader), /dev/shm is a directory of the rootfs, /proc /sys and the basic /dev nodes are the pod's
FCENVTXT
  fi
  if [ -f "$W/image/rootfs.done" ] && ! command -v docker >/dev/null; then  # no mount, no linux-sandbox
    printf '%s\n' '# cyber_baseline.sh: no mount on this pod (AppArmor docker-default), so no linux-sandbox' \
      'build --spawn_strategy=local' > "$A/.custom.bazelrc"
  fi
  in_container "./apollo.sh test cyber" > "$R/$H-test.log" 2>&1; rc=$?
  grep -E '^\+ bazel test|PASSED|FAILED|TIMEOUT|FLAKY|NO STATUS|Executed|ERROR' "$R/$H-test.log" | tail -40
  echo "TEST_DONE: ./apollo.sh exit $rc (log: $R/$H-test.log)"
  if ! grep -q '^+ bazel test' "$R/$H-test.log"; then  # 12/11 09:45 it ended before bazel, its reason only in the log
    echo "apollo.sh stopped before bazel; the end of its output:"; tail -40 "$R/$H-test.log" | sed 's/^/  | /'; exit 1
  fi
  ;;
recheck)
  log=$R/$H-test.log
  cmd=$(grep -m1 '^+ bazel test' "$log" | sed 's/^+ //; s/ -- .*$//')
  [ -n "$cmd" ] || { echo "no '+ bazel test' line in $log: run '$0 test' first"; exit 1; }
  echo "Apollo's options: ${cmd#bazel test }"
  : > "$R/$H-recheck.txt"
  failed=$(grep -E '^//[^ ]+ +(\(cached\) )?(FAILED|TIMEOUT|FLAKY|NO STATUS)' "$log" | awk '{print $1}' | sort -u)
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
  say "rootfs: $IMG_REG/apolloauto/apollo:$tag, run by proot"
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
- image $(cat "$W/image/rootfs.done") unpacked, run by proot $(proot --version 2>/dev/null | grep -oE '[0-9]+\.[0-9]+\.[0-9]+' | head -1) (ptrace), not docker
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
    }' "$log" | tee "$R/$H-summary.txt"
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
status)  # is the test run working or stuck: the time, the log's end, compilers, bazel's server, fetched repos
  echo "now $(date -u +%T) UTC | bg: $(bg_running && echo running || echo 'not running')"
  echo "--- test log, last lines:"; tail -4 "$(ls -t "$R"/*-test.log 2>/dev/null | head -1)" 2>/dev/null | cut -c1-160
  echo "--- compilers running: $(ps -eo stat=,comm= | awk '$1 !~ /^Z/ && $2 ~ /^(cc1plus|cc1|gcc|g\+\+|clang|clang\+\+|ld|ld\.gold)$/' | wc -l) (zombies left out: this pod's pid 1 does not reap)"
  # 12/11 10:13 bazel took 16 min from its invocation to its first line: proot traces every syscall
  # of every process in the image through one tracer. A tracer near 100 % is the bottleneck
  echo "--- proot (the one tracer every process in the image goes through): $(ps -eo stat=,pcpu=,nlwp=,etime=,comm= | awk '$1 !~ /^Z/ && $5=="proot" {n++; c+=$2; if ($2>m) m=$2} END {printf "%d process(es), busiest %.0f %% cpu, all %.0f %%", n, m, c}')"
  echo "--- the JVM: $(ps -eo stat=,nlwp=,comm= | awk '$1 !~ /^Z/ && $3=="java" {print $2 " threads"}' | head -1)"
  echo "--- busiest bazel/java processes (elapsed, %cpu, rss KB):"
  ps -eo stat=,etime=,pcpu=,rss=,comm=,args= --sort=-pcpu | awk '$1 !~ /^Z/ && ($5=="java" || $5 ~ /^bazel/)' | cut -d' ' -f2- | head -3 | cut -c1-120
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
  sed -n '2,23p' "$0"
  ;;
esac
