// One writer per output: a second recorder on the same store, or a second analyzer on the same
// file, would write every frame twice.  The lock is the kernel's (flock): it goes with the process,
// kill -9 included, so a crash leaves nothing to clean.
#pragma once

#include <sys/file.h>
#include <fcntl.h>
#include <unistd.h>

#include <cstdio>
#include <cstdlib>
#include <string>

namespace fiddler_dds {

// holds path.lock for the life of the process; exits (code 3) when another process holds it
inline void hold_lock_or_exit(const std::string& what, const std::string& path) {
    std::string lp = path + ".lock";
    int fd = ::open(lp.c_str(), O_RDWR | O_CREAT, 0644);
    if (fd < 0) { std::perror(("cannot open " + lp).c_str()); std::exit(1); }
    if (::flock(fd, LOCK_EX | LOCK_NB) != 0) {
        char pid[32] = {0};
        ssize_t n = ::pread(fd, pid, sizeof pid - 1, 0);
        for (ssize_t i = 0; i < n; ++i)
            if (pid[i] == '\n') pid[i] = 0;
        std::fprintf(stderr, "%s: %s is already in use by pid %s; not starting a second one\n", what.c_str(),
                     path.c_str(), n > 0 ? pid : "?");
        std::exit(3);
    }
    std::string me = std::to_string(::getpid()) + "\n";
    if (::ftruncate(fd, 0) != 0 || ::pwrite(fd, me.data(), me.size(), 0) < 0) { /* the lock is what matters */ }
    // fd is left open on purpose: closing it would release the lock
}

}  // namespace fiddler_dds
