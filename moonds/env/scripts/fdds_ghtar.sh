#!/bin/bash
# fdds_ghtar.sh: what setup_fastdds.sh could not clone (12/14 on 091c4f44: "gnutls_handshake() failed"
# for foonathan_memory_vendor and Fast-CDR), as GitHub's archives by curl (OpenSSL), into the same
# directories; each gets an empty git repository, which is what setup_fastdds.sh's clone() checks.
# foonathan_memory_vendor clones eProsima/memory (vendor-1.4.1) from GitHub while it builds, unless
# foonathan_memory is found already: it is built here from its archive and installed into $P.
# Fast-DDS (2.14.x) and asio (asio-1-21-0) too: the first run exited at the first failed clone.
# Stop setup_fastdds.sh first: its clone() deletes the directory after each failed try.
R=${R:-/root/fastdds-trial}; P=$R/install; J=$(nproc)
[ -r /etc/profile.d/proxy.sh ] && . /etc/profile.d/proxy.sh
mkdir -p "$R"
command -v cmake >/dev/null && command -v g++ >/dev/null || apt-get install -y cmake g++ >/dev/null 2>&1 || { apt-get update >/dev/null && apt-get install -y cmake g++ >/dev/null; }
get() {  # owner/repo ref dir — a directory with .git (cloned, or put here before) is kept
  local u="https://codeload.github.com/$1/tar.gz/$2" t="$R/$3.tgz" i
  [ -d "$R/$3/.git" ] && { echo "[OK] $R/$3 already there"; return 0; }
  for i in 1 2 3 4 5; do
    curl -fsSL --connect-timeout 20 -o "$t" "$u" && gzip -t "$t" 2>/dev/null && break
    curl -fsSL --noproxy '*' --connect-timeout 20 -o "$t" "$u" && gzip -t "$t" 2>/dev/null && break
    rm -f "$t"; echo "  $1@$2: try $i failed"
  done
  [ -f "$t" ] || { echo "[FAIL] $1@$2"; return 1; }
  rm -rf "${R:?}/$3" && mkdir -p "$R/$3" && tar xzf "$t" --strip-components=1 -C "$R/$3" && rm -f "$t" \
    && git -C "$R/$3" init -q && echo "[OK] $1@$2 -> $R/$3 ($(find "$R/$3" -type f -not -path '*/.git/*' | wc -l) files)"
}
get eProsima/foonathan_memory_vendor master foonathan_memory_vendor || exit 1
get eProsima/Fast-CDR 2.2.x Fast-CDR || exit 1
get eProsima/Fast-DDS 2.14.x Fast-DDS || exit 1        # the first run stopped at Fast-CDR, before these two
get chriskohlhoff/asio asio-1-21-0 asio || exit 1
get eProsima/memory vendor-1.4.1 memory || exit 1
log=$R/build_memory.log
cmake -S "$R/memory" -B "$R/build/memory" -DCMAKE_INSTALL_PREFIX="$P" -DBUILD_SHARED_LIBS=ON \
  -DFOONATHAN_MEMORY_BUILD_TESTS=OFF -DFOONATHAN_MEMORY_BUILD_EXAMPLES=OFF > "$log" 2>&1 \
  && cmake --build "$R/build/memory" -j"$J" --target install >> "$log" 2>&1 \
  || { echo "[FAIL] build memory:"; tail -15 "$log"; exit 1; }
echo "[OK] foonathan_memory installed: $(ls "$P"/lib*/libfoonathan_memory* 2>/dev/null | head -1)"
if (cd "$R/build" && CMAKE_PREFIX_PATH="$P" cmake --find-package -DNAME=foonathan_memory -DCOMPILER_ID=GNU -DLANGUAGE=CXX -DMODE=EXIST >/dev/null 2>&1); then  # it writes CMakeFiles/ where it runs
  echo "[OK] foonathan_memory_vendor will find it (no GitHub during its build) when run with CMAKE_PREFIX_PATH=$P"
else echo "[WARN] cmake --find-package does not find it under $P"; fi
echo "next: export CMAKE_PREFIX_PATH=$P; bash /root/setup_fastdds.sh"
echo GHTAR_DONE
