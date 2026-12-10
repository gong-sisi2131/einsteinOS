// launch_probe.c — preloaded into the processes of a unit's build.sh and test.sh (LD_PRELOAD),
// it records which executables it was loaded into and, with EINSTEINOS_PROBE_FILES=1, the files
// they read and wrote and the directories they listed: what a build's result depends on, so the
// kernel can reuse a build whose inputs did not change (verify_build_memo.go).
//
// Log lines (tab separated, appended to $EINSTEINOS_LAUNCH_LOG, one write each):
//   load    <pid> <exe>
//   rd      <pid> <path>   (with EINSTEINOS_PROBE_FILES=1: a file the process opened to read)
//   wr      <pid> <path>   (with EINSTEINOS_PROBE_FILES=1: a file the process opened to write)
//   dir     <pid> <path>   (with EINSTEINOS_PROBE_FILES=1: a directory the process listed)
//
// It recorded GPU kernel launches, the device nodes open after them and a model run's token
// lines too; those went with the model and GPU layer (e585b5d2), and with them every write()
// and printf() of a probed process passing through it.
#define _GNU_SOURCE
#include <dirent.h>
#include <dlfcn.h>
#include <link.h>
#include <fcntl.h>
#include <pthread.h>
#include <stdarg.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/syscall.h>
#include <time.h>
#include <unistd.h>

static int probe_fd = -1;

// the probe's own writes go to the kernel directly: write() below is the probe's
static void probe_write(const char *s) {
  if (probe_fd >= 0) {
    long r = syscall(SYS_write, probe_fd, s, strlen(s));
    (void)r;
  }
}

__attribute__((constructor)) static void probe_init(void) {
  const char *p = getenv("EINSTEINOS_LAUNCH_LOG");
  if (!p || !*p) return;
  probe_fd = open(p, O_WRONLY | O_APPEND | O_CREAT | O_CLOEXEC, 0644);
  char exe[1024];
  ssize_t n = readlink("/proc/self/exe", exe, sizeof exe - 1);
  if (n < 0) n = 0;
  exe[n] = 0;
  char line[1200];
  snprintf(line, sizeof line, "load\t%d\t%s\n", (int)getpid(), exe);
  probe_write(line);
}

#define PROBE_REAL(name, type)                     \
  static type real_##name;                         \
  if (!real_##name) real_##name = (type)dlsym(RTLD_NEXT, #name)


// what a build read and wrote: the kernel reuses a build whose inputs did not change
// (verify_build_memo.go)
static int probe_files = -1;
static int probe_files_on(void) {
  if (probe_files < 0) {
    const char *v = getenv("EINSTEINOS_PROBE_FILES");
    probe_files = v && v[0] == '1';
  }
  return probe_files;
}

static void probe_path_line(const char *kind, const char *path) {
  if (probe_fd < 0 || !path) return;
  char abs[4096];
  const char *p = path;
  if (path[0] != '/') {
    char cwd[2048];
    if (getcwd(cwd, sizeof cwd)) {
      snprintf(abs, sizeof abs, "%s/%s", cwd, path);
      p = abs;
    }
  }
  size_t n = strlen(p) + 64;
  char *line = malloc(n);
  if (!line) return;
  snprintf(line, n, "%s\t%d\t%s\n", kind, (int)getpid(), p);
  probe_write(line);
  free(line);
}

static void probe_file(const char *path, int flags) {
  if (!probe_files_on()) return;
  if ((flags & O_ACCMODE) == O_RDONLY && !(flags & O_CREAT)) probe_path_line("rd", path);
  else probe_path_line("wr", path);
}

typedef int (*open_fn)(const char *, int, ...);
#define PROBE_OPEN(name)                                              \
  int name(const char *path, int flags, ...) {                        \
    PROBE_REAL(name, open_fn);                                        \
    mode_t mode = 0;                                                  \
    if (flags & (O_CREAT | O_TMPFILE)) {                              \
      va_list ap;                                                     \
      va_start(ap, flags);                                            \
      mode = va_arg(ap, mode_t);                                      \
      va_end(ap);                                                     \
    }                                                                 \
    int fd = real_##name(path, flags, mode);                          \
    if (fd >= 0) probe_file(path, flags);                             \
    return fd;                                                        \
  }
PROBE_OPEN(open)
PROBE_OPEN(open64)
typedef int (*openat_fn)(int, const char *, int, ...);
#define PROBE_OPENAT(name)                                            \
  int name(int dirfd, const char *path, int flags, ...) {             \
    PROBE_REAL(name, openat_fn);                                      \
    mode_t mode = 0;                                                  \
    if (flags & (O_CREAT | O_TMPFILE)) {                              \
      va_list ap;                                                     \
      va_start(ap, flags);                                            \
      mode = va_arg(ap, mode_t);                                      \
      va_end(ap);                                                     \
    }                                                                 \
    int fd = real_##name(dirfd, path, flags, mode);                   \
    if (fd >= 0 && (dirfd == AT_FDCWD || path[0] == '/')) probe_file(path, flags); \
    return fd;                                                        \
  }
PROBE_OPENAT(openat)
PROBE_OPENAT(openat64)
typedef void *(*dlopen_fn)(const char *, int);
void *dlopen(const char *path, int mode) {
  PROBE_REAL(dlopen, dlopen_fn);
  void *h = real_dlopen(path, mode);
  struct link_map *lm = NULL;
  // the library's own path: a bare name ("libm.so.6") is found on the search path
  if (h && path && dlinfo(h, RTLD_DI_LINKMAP, &lm) == 0 && lm && lm->l_name && lm->l_name[0] == '/')
    probe_file(lm->l_name, O_RDONLY);
  return h;
}

// fopen: glibc opens the file with its own __open, not open() above (sed, awk read so)
static int probe_fopen_flags(const char *mode) {
  if (!mode) return O_RDONLY;
  if (mode[0] == 'r' && !strchr(mode, '+')) return O_RDONLY;
  return O_WRONLY | O_CREAT;
}
typedef FILE *(*fopen_fn)(const char *, const char *);
#define PROBE_FOPEN(name)                                   \
  FILE *name(const char *path, const char *mode) {          \
    PROBE_REAL(name, fopen_fn);                             \
    FILE *f = real_##name(path, mode);                      \
    if (f) probe_file(path, probe_fopen_flags(mode));       \
    return f;                                               \
  }
PROBE_FOPEN(fopen)
PROBE_FOPEN(fopen64)
typedef FILE *(*freopen_fn)(const char *, const char *, FILE *);
FILE *freopen(const char *path, const char *mode, FILE *s) {
  PROBE_REAL(freopen, freopen_fn);
  FILE *f = real_freopen(path, mode, s);
  if (f && path) probe_file(path, probe_fopen_flags(mode));
  return f;
}
typedef int (*creat_fn)(const char *, mode_t);
int creat(const char *path, mode_t mode) {
  PROBE_REAL(creat, creat_fn);
  int fd = real_creat(path, mode);
  if (fd >= 0) probe_file(path, O_WRONLY | O_CREAT);
  return fd;
}
// a glob or ls lists a directory: a file added to it changes what the build does
typedef DIR *(*opendir_fn)(const char *);
DIR *opendir(const char *path) {
  PROBE_REAL(opendir, opendir_fn);
  DIR *d = real_opendir(path);
  if (d && probe_files_on()) probe_path_line("dir", path);
  return d;
}
