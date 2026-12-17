// fiddler_bridge: Fiddler -> DDS.  Listens on 127.0.0.1:PORT for Fiddler's records (wire.hpp)
// and writes each to fiddler/session or fiddler/ws, acking each sender's seq as it is written.
//
// A 'Z' record is a whole sealed .saz segment (Fiddler saving at 5 Hz without clearing).  Segments
// overlap, so the bridge keeps, per capture, which sessions and which WebSocket message ids it
// has written, and writes only what is new:
//   a session        once, when its _m.xml says it is finished (ClientDoneResponse set); until
//                    then it is still in flight and a later segment brings it again.  A WebSocket's
//                    session also once at its handshake (101): Fiddler finishes it at the close
//   a WebSocket      every message whose ID it has not written yet, in ID order
// The segment is acked only after all of it is written.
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

#include <regex>
#include <set>

#include "fiddler_dds/endpoint.hpp"
#include "fiddler_dds/unzip.hpp"
#include "fiddler_dds/wire.hpp"

using namespace fiddler_dds;
using clk = std::chrono::steady_clock;

static std::atomic<bool> g_stop{false};
static int g_listen = -1;

struct Stats {
    std::mutex mu;
    std::map<std::string, uint64_t> last_seq;   // sender -> highest seq written
    long sessions = 0, ws = 0, bad = 0, write_failed = 0, resent = 0;
    long segments = 0, in_flight = 0;           // in_flight: in the last segment, not finished yet
    double bytes = 0, write_total = 0, write_max = 0;
    void print(const char* when) {
        std::lock_guard<std::mutex> l(mu);
        long n = sessions + ws;
        std::fprintf(stderr,
                     "bridge: %s: %ld sessions, %ld ws messages (%ld saz segments, %ld sessions still in flight), "
                     "%ld sent again and passed over, %ld bad records, "
                     "%ld writes failed, %.1f MB in; write() avg %.2f ms, max %.1f ms\n",
                     when, sessions, ws, segments, in_flight, resent, bad, write_failed, bytes / 1e6,
                     n ? write_total / n * 1000 : 0.0, write_max * 1000);
    }
};

// what of each capture is already on DDS (the segments overlap)
struct Written {
    std::set<int32_t> sessions;     // written finished
    std::set<int32_t> handshakes;   // a WebSocket written at its handshake, not finished yet
    std::map<int32_t, std::set<int32_t>> ws;   // sid -> message ids
};
static std::mutex g_ingest_mu;
static std::map<std::string, Written> g_written;

static bool finished(const std::string& meta) {
    static const std::regex done("ClientDoneResponse=\"([^\"]*)\"");
    std::smatch m;
    return std::regex_search(meta, m, done) && m[1].str().rfind("0001-01-01", 0) != 0;
}
static Bytes bytes_of(const std::string& s) { return Bytes(s.begin(), s.end()); }

// one segment -> samples; false when a write failed (the segment is not acked and comes again)
static bool ingest(const SazSegment& z, Stats& st, fiddler_dds::dds::DataWriter* w_session, fiddler_dds::dds::DataWriter* w_ws) {
    auto files = unzip(z.saz);                       // throws on a segment that is not whole
    static const std::regex entry("^raw/0*(\\d+)_([csmw])\\.(txt|xml)$");
    struct Parts { const std::string *c = nullptr, *s = nullptr, *m = nullptr, *w = nullptr; };
    // the file numbers are the archive's own (Fiddler numbers each archive from 1); a session is
    // known by the SID in its _m.xml, the same in every segment
    std::map<int32_t, Parts> by_file;
    for (auto& [name, data] : files) {
        std::smatch m;
        if (!std::regex_match(name, m, entry)) continue;
        Parts& p = by_file[std::stoi(m[1].str())];
        char k = m[2].str()[0];
        (k == 'c' ? p.c : k == 's' ? p.s : k == 'm' ? p.m : p.w) = &data;
    }
    static const std::regex sid_re("<Session SID=\"(\\d+)\"");
    std::map<int32_t, Parts> by_sid;
    for (auto& [num, p] : by_file) {
        std::smatch m;
        if (!p.m || !std::regex_search(*p.m, m, sid_re))
            throw std::runtime_error("raw/" + std::to_string(num) + "_m.xml: no Session SID");
        by_sid[std::stoi(m[1].str())] = p;
    }
    std::lock_guard<std::mutex> lk(g_ingest_mu);
    Written& done = g_written[z.capture];
    long n_s = 0, n_w = 0, flight = 0;
    double wt = 0, wmax = 0;
    bool ok = true;
    auto timed = [&](auto&& f) {
        auto t = clk::now();
        bool r = f();
        double dt = std::chrono::duration<double>(clk::now() - t).count();
        wt += dt;
        if (dt > wmax) wmax = dt;
        return r;
    };
    for (auto& [sid, p] : by_sid) {
        if (!done.sessions.count(sid)) {
            // Fiddler finishes a WebSocket's session when the socket closes, minutes after its
            // handshake: the session is written at the handshake (101 in its response) and written
            // again, the same instance, once finished -- a reader knows the socket while it is open
            bool ws101 = p.c && p.s && p.m && p.s->rfind("HTTP/1.1 101", 0) == 0;
            bool fin = p.c && p.s && p.m && finished(*p.m);
            if (fin || (ws101 && !done.handshakes.count(sid))) {
                HttpSession s;
                s.capture = z.capture;
                s.sid = sid;
                s.request = bytes_of(*p.c);
                s.response = bytes_of(*p.s);
                s.meta = bytes_of(*p.m);
                s.websocket = p.w != nullptr || ws101;
                if (!timed([&] { return w_session->write(&s); })) { ok = false; break; }
                (fin ? done.sessions : done.handshakes).insert(sid);
                ++n_s;
            }
            if (!fin) ++flight;
        }
        if (p.w) {
            auto& ids = done.ws[sid];
            for (auto& e : parse_ws_file(*p.w)) {           // in the file's order: ID order
                if (ids.count(e.id)) continue;
                WsMessage m;
                m.capture = z.capture;
                m.sid = sid;
                m.id = e.id;
                m.outbound = e.outbound;
                for (auto& [k, v] : e.headers) { m.header_names.push_back(k); m.header_values.push_back(v); }
                m.raw = e.raw;
                if (!timed([&] { return w_ws->write(&m); })) { ok = false; break; }
                ids.insert(e.id);
                ++n_w;
            }
            if (!ok) break;
        }
    }
    std::lock_guard<std::mutex> l(st.mu);
    st.sessions += n_s;
    st.ws += n_w;
    st.segments += 1;
    st.in_flight = flight;
    st.write_total += wt;
    if (wmax > st.write_max) st.write_max = wmax;
    if (wmax > 0.1) std::fprintf(stderr, "bridge: a write() took %.0f ms\n", wmax * 1000);
    st.write_failed += !ok;
    return ok;
}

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
                if (auto* z = std::get_if<SazSegment>(&r)) {
                    bool ok;
                    try {
                        ok = ingest(*z, st, w_session, w_ws);
                    } catch (const std::exception& e) {   // not a whole zip, or a damaged _w.txt
                        std::lock_guard<std::mutex> l(st.mu);
                        ++st.bad;
                        std::fprintf(stderr, "bridge: segment %s seq %llu: %s; passed over\n", z->name.c_str(),
                                     (unsigned long long)seq, e.what());
                        ok = true;     // a later segment carries the same sessions again
                    }
                    {
                        std::lock_guard<std::mutex> l(st.mu);
                        st.bytes += 4 + n;
                        if (ok) st.last_seq[sender] = seq;
                    }
                    if (!ok) {
                        std::fprintf(stderr, "bridge: write() failed in segment seq %llu, dropping the connection: the sender resends it\n",
                                     (unsigned long long)seq);
                        break;
                    }
                    if (!send_u64(fd, seq)) break;
                    continue;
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
