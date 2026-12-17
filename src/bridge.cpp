// fiddler_bridge: Fiddler -> DDS.  Listens on 127.0.0.1:PORT for Fiddler's records (wire.hpp)
// and writes each to fiddler/session or fiddler/ws, acking each sender's seq as it is written.
// A sender that connects again (a tunnel broke) is told where to resume; a record sent twice is
// passed over by seq.  It stays up when Fiddler disconnects or restarts: its writers hold the
// history that readers starting late are sent.
//
//   fiddler_bridge [--port 8855] [--keep-all | --depth N]
#include <arpa/inet.h>
#include <netinet/in.h>
#include <sys/socket.h>
#include <unistd.h>

#include <atomic>
#include <chrono>
#include <csignal>
#include <cstdio>
#include <cstring>
#include <map>
#include <mutex>
#include <string>
#include <thread>

#include "fiddler_dds/endpoint.hpp"
#include "fiddler_dds/wire.hpp"

using namespace fiddler_dds;
using clk = std::chrono::steady_clock;

static std::atomic<bool> g_stop{false};
static int g_listen = -1;

struct Stats {
    std::mutex mu;
    std::map<std::string, uint64_t> last_seq;   // sender -> highest seq written
    long sessions = 0, ws = 0, bad = 0, write_failed = 0, resent = 0;
    double bytes = 0, write_total = 0, write_max = 0;
    void print(const char* when) {
        std::lock_guard<std::mutex> l(mu);
        long n = sessions + ws;
        std::fprintf(stderr,
                     "bridge: %s: %ld sessions, %ld ws messages, %ld sent again and passed over, %ld bad records, "
                     "%ld writes failed, %.1f MB in; write() avg %.2f ms, max %.1f ms\n",
                     when, sessions, ws, resent, bad, write_failed, bytes / 1e6, n ? write_total / n * 1000 : 0.0,
                     write_max * 1000);
    }
};

static bool send_u64(int fd, uint64_t v) {
    uint8_t b[8];
    for (int i = 0; i < 8; ++i) b[i] = uint8_t(v >> (8 * i));
    return ::send(fd, b, 8, MSG_NOSIGNAL) == 8;
}

static bool read_all(int fd, uint8_t* p, size_t n) {
    while (n) {
        ssize_t k = ::recv(fd, p, n, 0);
        if (k <= 0) return false;
        p += k;
        n -= size_t(k);
    }
    return true;
}

int main(int argc, char** argv) {
    int port = 8855;
    WriterHistory h;
    for (int i = 1; i < argc; ++i) {
        std::string a = argv[i];
        if (a == "--port" && i + 1 < argc) port = std::atoi(argv[++i]);
        else if (a == "--keep-all") h.keep_all = true;
        else if (a == "--depth" && i + 1 < argc) h.depth = std::atoi(argv[++i]);
        else { std::fprintf(stderr, "usage: fiddler_bridge [--port N] [--keep-all | --depth N]\n"); return 2; }
    }
    Endpoint ep("fiddler_bridge");
    auto [w_session, w_ws] = ep.writers(h);
    Stats st;

    g_listen = ::socket(AF_INET, SOCK_STREAM, 0);
    int one = 1;
    ::setsockopt(g_listen, SOL_SOCKET, SO_REUSEADDR, &one, sizeof one);
    sockaddr_in addr{};
    addr.sin_family = AF_INET;
    addr.sin_port = htons(uint16_t(port));
    addr.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    if (::bind(g_listen, reinterpret_cast<sockaddr*>(&addr), sizeof addr) || ::listen(g_listen, 8)) {
        std::perror("bridge: bind/listen");
        return 1;
    }
    std::signal(SIGTERM, [](int) { g_stop = true; ::shutdown(g_listen, SHUT_RDWR); });
    std::signal(SIGINT, [](int) { g_stop = true; ::shutdown(g_listen, SHUT_RDWR); });
    std::fprintf(stderr, "bridge: listening on 127.0.0.1:%d, writer history %s\n", port,
                 h.keep_all ? "KEEP_ALL" : ("KEEP_LAST(" + std::to_string(h.depth) + ")").c_str());

    while (!g_stop) {
        int fd = ::accept(g_listen, nullptr, nullptr);
        if (fd < 0) break;
        std::thread([fd, &st, w_session = w_session, w_ws = w_ws] {
            std::fprintf(stderr, "bridge: fiddler connected\n");
            std::vector<uint8_t> buf;
            std::string sender;
            for (;;) {
                uint8_t len4[4];
                if (!read_all(fd, len4, 4)) break;
                uint32_t n = uint32_t(len4[0]) | uint32_t(len4[1]) << 8 | uint32_t(len4[2]) << 16 | uint32_t(len4[3]) << 24;
                if (n == 0 || n > (256u << 20)) {
                    std::fprintf(stderr, "bridge: a record of %u bytes: the stream is out of step, dropping the connection\n", n);
                    break;
                }
                buf.resize(n);
                if (!read_all(fd, buf.data(), n)) break;
                Record r;
                uint64_t seq = 0;
                try {
                    r = parse_record(buf.data(), n, seq);
                } catch (const std::exception& e) {
                    std::lock_guard<std::mutex> l(st.mu);
                    ++st.bad;
                    std::fprintf(stderr, "bridge: bad record (%s), dropping the connection: the sender resends from its last ack\n", e.what());
                    break;
                }
                if (auto* h = std::get_if<Hello>(&r)) {
                    sender = h->sender;
                    uint64_t resume;
                    {
                        std::lock_guard<std::mutex> l(st.mu);
                        resume = st.last_seq[sender];
                    }
                    std::fprintf(stderr, "bridge: sender %s, resuming after seq %llu\n", sender.c_str(), (unsigned long long)resume);
                    if (!send_u64(fd, resume)) break;
                    continue;
                }
                if (sender.empty()) {
                    std::fprintf(stderr, "bridge: a record before the sender said who it is, dropping the connection\n");
                    break;
                }
                {
                    std::lock_guard<std::mutex> l(st.mu);
                    if (seq <= st.last_seq[sender]) {   // written before the tunnel broke, its ack lost
                        ++st.resent;
                        uint64_t a = st.last_seq[sender];
                        if (!send_u64(fd, a)) break;
                        continue;
                    }
                }
                auto t = clk::now();
                bool ok = std::holds_alternative<HttpSession>(r) ? w_session->write(&std::get<HttpSession>(r))
                                                                 : w_ws->write(&std::get<WsMessage>(r));
                double dt = std::chrono::duration<double>(clk::now() - t).count();
                {
                    std::lock_guard<std::mutex> l(st.mu);
                    (std::holds_alternative<HttpSession>(r) ? st.sessions : st.ws) += 1;
                    st.write_failed += !ok;
                    st.bytes += 4 + n;
                    st.write_total += dt;
                    if (dt > st.write_max) st.write_max = dt;
                    if (dt > 0.1) std::fprintf(stderr, "bridge: a write() took %.0f ms\n", dt * 1000);
                    if (ok) st.last_seq[sender] = seq;
                }
                if (!ok) {
                    std::fprintf(stderr, "bridge: write() failed for seq %llu, dropping the connection: the sender resends it\n",
                                 (unsigned long long)seq);
                    break;
                }
                if (!send_u64(fd, seq)) break;
            }
            ::close(fd);
            st.print("fiddler disconnected");
        }).detach();
    }
    st.print("stopping");
    return 0;
}
