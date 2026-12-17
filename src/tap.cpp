// fiddler_tap: DDS -> stdout, for a process that does not speak DDS (einsteinOS, in Go).  One more
// reader of fiddler/session and fiddler/ws beside the recorder and the analyzer: it joins late and is
// sent the history (TRANSIENT_LOCAL), then the live stream, and holds up nobody.
//
// stdout carries the records of include/fiddler_dds/wire.hpp, seq 0: 'S' for each session (the
// response body left out unless --bodies: what a reader needs is which socket is which), 'W' for
// each WebSocket message.  A sample sent twice (a writer that restarted) is passed on as it came;
// the reader keys on (capture, sid) and (capture, sid, id).
//
//   fiddler_tap [--bodies]
#include <csignal>
#include <cstdio>
#include <string>

#include <fastdds/dds/core/condition/WaitSet.hpp>
#include <fastdds/dds/subscriber/SampleInfo.hpp>

#include "fiddler_dds/endpoint.hpp"
#include "fiddler_dds/wire.hpp"

using namespace fiddler_dds;
using eprosima::fastrtps::types::ReturnCode_t;
static volatile std::sig_atomic_t g_stop = 0;

static void u32(std::string& s, uint32_t v) { for (int i = 0; i < 4; ++i) s += char(v >> (8 * i)); }
static void u64(std::string& s, uint64_t v) { u32(s, uint32_t(v)); u32(s, uint32_t(v >> 32)); }
static void bytes(std::string& s, const void* p, size_t n) { u32(s, uint32_t(n)); s.append(static_cast<const char*>(p), n); }
static void str(std::string& s, const std::string& v) { bytes(s, v.data(), v.size()); }

static bool emit(char kind, const std::string& fields) {
    std::string r;
    u32(r, uint32_t(1 + fields.size()));
    r += kind;
    r += fields;
    return std::fwrite(r.data(), 1, r.size(), stdout) == r.size() && std::fflush(stdout) == 0;
}

int main(int argc, char** argv) {
    bool bodies = argc > 1 && std::string(argv[1]) == "--bodies";
    std::signal(SIGTERM, [](int) { g_stop = 1; });
    std::signal(SIGINT, [](int) { g_stop = 1; });
    std::signal(SIGPIPE, [](int) { g_stop = 1; });   // the reader went away
    Endpoint ep("fiddler_tap");
    auto [r_s, r_w] = ep.readers();
    eprosima::fastdds::dds::WaitSet ws;
    for (auto* r : {r_s, r_w}) {
        auto& c = r->get_statuscondition();
        c.set_enabled_statuses(eprosima::fastdds::dds::StatusMask::data_available());
        ws.attach_condition(c);
    }
    long ns = 0, nw = 0;
    std::fprintf(stderr, "tap: reading fiddler/session and fiddler/ws to stdout\n");
    while (!g_stop) {
        eprosima::fastdds::dds::ConditionSeq active;
        ws.wait(active, {0, 200000000});
        eprosima::fastdds::dds::SampleInfo si;
        HttpSession s;
        while (!g_stop && r_s->take_next_sample(&s, &si) == ReturnCode_t::RETCODE_OK) {
            if (!si.valid_data) continue;
            std::string f;
            u64(f, 0);
            str(f, s.capture);
            u32(f, uint32_t(s.sid));
            f += char(s.websocket ? 1 : 0);
            bytes(f, s.request.data(), s.request.size());
            if (bodies) bytes(f, s.response.data(), s.response.size());
            else {   // the status line and headers only
                std::string r(s.response.begin(), s.response.end());
                size_t e = r.find("\r\n\r\n");
                r = r.substr(0, e == std::string::npos ? r.size() : e + 4);
                bytes(f, r.data(), r.size());
            }
            bytes(f, s.meta.data(), s.meta.size());
            if (!emit('S', f)) g_stop = 1;
            ++ns;
        }
        WsMessage m;
        while (!g_stop && r_w->take_next_sample(&m, &si) == ReturnCode_t::RETCODE_OK) {
            if (!si.valid_data) continue;
            std::string f;
            u64(f, 0);
            str(f, m.capture);
            u32(f, uint32_t(m.sid));
            u32(f, uint32_t(m.id));
            f += char(m.outbound ? 1 : 0);
            u32(f, uint32_t(m.header_names.size()));
            for (size_t i = 0; i < m.header_names.size(); ++i) { str(f, m.header_names[i]); str(f, m.header_values[i]); }
            bytes(f, m.raw.data(), m.raw.size());
            if (!emit('W', f)) g_stop = 1;
            ++nw;
        }
    }
    std::fprintf(stderr, "tap: stopped; %ld sessions, %ld ws messages passed on\n", ns, nw);
    return 0;
}
