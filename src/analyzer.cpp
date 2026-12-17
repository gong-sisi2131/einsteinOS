// fiddler_analyzer: DDS -> decoded messages, at whatever pace the work takes, while Fiddler and
// the recorder go on.
//
//   fiddler_analyzer OUT.jsonl [--state FILE] [--work-ms N]
//
// Each WebSocket's frames are joined into messages (RFC 6455: unmasked, fragments joined); a
// binary message in the game's envelope is opened:
//   [0:2] total length (LE)  [2:4] command (LE)  [5] flags: 0x08 zlib, 0x80 24-byte header
//   [7] header length (8 or 24)  [8:hlen] rest of the header  [hlen:] body, inflated when 0x08
// One JSON line per message.  --state keeps, per connection, the last frame whose message is
// done: started again, the frames sent again (TRANSIENT_LOCAL) up to there are passed over, and
// a message cut by the restart is joined again from its first frame.  --work-ms: time spent on
// each message, to see that a slow reader holds up nobody else.
#include <zlib.h>

#include <atomic>
#include <chrono>
#include <csignal>
#include <cstdio>
#include <filesystem>
#include <fstream>
#include <map>
#include <sstream>
#include <string>
#include <thread>

#include <fastdds/dds/core/condition/WaitSet.hpp>
#include <fastdds/dds/subscriber/SampleInfo.hpp>

#include "fiddler_dds/endpoint.hpp"
#include "fiddler_dds/lock.hpp"
#include "fiddler_dds/wire.hpp"

using namespace fiddler_dds;
using eprosima::fastrtps::types::ReturnCode_t;
static std::atomic<bool> g_stop{false};

static std::string hex(const uint8_t* p, size_t n) {
    static const char* d = "0123456789abcdef";
    std::string s;
    s.reserve(n * 2);
    for (size_t i = 0; i < n; ++i) { s += d[p[i] >> 4]; s += d[p[i] & 15]; }
    return s;
}
static std::string jstr(const std::string& s) {
    std::string o = "\"";
    for (unsigned char c : s) {
        if (c == '"' || c == '\\') { o += '\\'; o += char(c); }
        else if (c < 0x20) { char b[8]; std::snprintf(b, sizeof b, "\\u%04x", c); o += b; }
        else o += char(c);
    }
    return o + "\"";
}
static bool inflate_zlib(const uint8_t* p, size_t n, Bytes& out) {
    z_stream z{};
    if (inflateInit(&z) != Z_OK) return false;
    z.next_in = const_cast<Bytef*>(p);
    z.avail_in = uInt(n);
    uint8_t buf[16384];
    int rc;
    do {
        z.next_out = buf;
        z.avail_out = sizeof buf;
        rc = inflate(&z, Z_NO_FLUSH);
        if (rc != Z_OK && rc != Z_STREAM_END) { inflateEnd(&z); return false; }
        out.insert(out.end(), buf, buf + (sizeof buf - z.avail_out));
    } while (rc != Z_STREAM_END && z.avail_in > 0);
    inflateEnd(&z);
    return rc == Z_STREAM_END;
}

// the game's envelope, or "" when the message is not in it
static std::string envelope(const Bytes& p) {
    if (p.size() < 8 || (size_t(p[0]) | size_t(p[1]) << 8) != p.size() || (p[7] != 8 && p[7] != 24) || p.size() < p[7])
        return "";
    size_t hlen = p[7];
    uint8_t flags = p[5];
    std::ostringstream o;
    o << "{\"cmd\":" << (unsigned(p[2]) | unsigned(p[3]) << 8) << ",\"flags\":" << unsigned(flags) << ",\"hlen\":" << hlen
      << ",\"hdr\":\"" << hex(&p[8], hlen - 8) << "\"";
    Bytes body(p.begin() + long(hlen), p.end());
    if (flags & 0x08) {
        Bytes inflated;
        if (inflate_zlib(body.data(), body.size(), inflated)) {
            body.swap(inflated);
            o << ",\"zlib\":true";
        } else {
            o << ",\"zlib_error\":true";
        }
    }
    o << ",\"body_len\":" << body.size() << ",\"body\":\"" << hex(body.data(), body.size()) << "\"}";
    return o.str();
}

struct Assembler {   // a data frame and its continuations, per direction; control frames stand alone
    std::map<bool, std::pair<uint8_t, Bytes>> open;
    bool feed(bool outbound, const Frame& f, uint8_t& op, Bytes& msg) {
        if (f.opcode >= 0x8) { op = f.opcode; msg = f.payload; return true; }
        if (f.opcode != 0) {
            if (open.count(outbound)) throw std::runtime_error("a new data frame before the last message was finished");
            open[outbound] = {f.opcode, f.payload};
        } else {
            auto it = open.find(outbound);
            if (it == open.end()) throw std::runtime_error("a continuation frame with nothing to continue");
            it->second.second.insert(it->second.second.end(), f.payload.begin(), f.payload.end());
        }
        if (!f.fin) return false;
        op = open[outbound].first;
        msg.swap(open[outbound].second);
        open.erase(outbound);
        return true;
    }
};

int main(int argc, char** argv) {
    if (argc < 2) { std::fprintf(stderr, "usage: fiddler_analyzer OUT.jsonl [--state FILE] [--work-ms N]\n"); return 2; }
    std::string out_path = argv[1], state_path = out_path + ".state";
    double work_ms = 0;
    for (int i = 2; i + 1 < argc; ++i) {
        std::string a = argv[i];
        if (a == "--state") state_path = argv[++i];
        else if (a == "--work-ms") work_ms = std::atof(argv[++i]);
    }
    hold_lock_or_exit("analyzer", std::filesystem::weakly_canonical(std::filesystem::absolute(out_path)).string());   // OUT.jsonl.lock
    std::map<std::string, int32_t> state;   // "capture\tsid" -> last frame id whose message is done
    {
        std::ifstream f(state_path);
        std::string cap, line;
        while (std::getline(f, line)) {
            auto a = line.find('\t'), b = line.rfind('\t');
            if (a != std::string::npos && b > a) state[line.substr(0, b)] = std::stoi(line.substr(b + 1));
        }
    }
    auto save_state = [&] {
        std::string tmp = state_path + ".tmp";
        {
            std::ofstream f(tmp, std::ios::trunc);
            for (auto& [k, v] : state) f << k << '\t' << v << '\n';
        }
        std::filesystem::rename(tmp, state_path);
    };
    std::map<std::string, Assembler> asm_;
    std::map<std::string, int32_t> first_frame;
    std::map<std::string, int32_t> fed;   // per connection: the last frame fed to its assembler

    Endpoint ep("fiddler_analyzer");
    auto r_ws = ep.readers().second;
    eprosima::fastdds::dds::WaitSet waitset;
    auto& cond = r_ws->get_statuscondition();
    cond.set_enabled_statuses(eprosima::fastdds::dds::StatusMask::data_available());
    waitset.attach_condition(cond);
    std::signal(SIGTERM, [](int) { g_stop = true; });
    std::signal(SIGINT, [](int) { g_stop = true; });
    std::ofstream out(out_path, std::ios::app);
    long frames = 0, skipped = 0, messages = 0;
    double behind_max = 0;
    std::fprintf(stderr, "analyzer: writing %s, state %s (%zu connections known), %.0f ms per message\n",
                 out_path.c_str(), state_path.c_str(), state.size(), work_ms);
    auto last = std::chrono::steady_clock::now();
    while (!g_stop) {
        eprosima::fastdds::dds::ConditionSeq active;
        waitset.wait(active, {0, 200000000});
        WsMessage m;
        eprosima::fastdds::dds::SampleInfo si;
        while (!g_stop && r_ws->take_next_sample(&m, &si) == ReturnCode_t::RETCODE_OK) {
            if (!si.valid_data) continue;
            std::string conn = m.capture + "\t" + std::to_string(m.sid);
            if (m.id <= state[conn] || m.id <= fed[conn]) { ++skipped; continue; }   // done, or sent twice
            fed[conn] = m.id;
            ++frames;
            double sent = si.source_timestamp.seconds() + si.source_timestamp.nanosec() / 1e9;
            double now = std::chrono::duration<double>(std::chrono::system_clock::now().time_since_epoch()).count();
            if (now - sent > behind_max) behind_max = now - sent;
            if (!first_frame.count(conn)) first_frame[conn] = m.id;
            uint8_t op;
            Bytes msg;
            if (!asm_[conn].feed(m.outbound, decode_frame(m.raw), op, msg)) continue;
            std::string done_read;
            for (size_t i = 0; i < m.header_names.size(); ++i)
                if (m.header_names[i] == "DoneRead") done_read = m.header_values[i];
            std::ostringstream o;
            o << "{\"cap\":" << jstr(m.capture) << ",\"sid\":" << m.sid << ",\"id\":" << m.id << ",\"first_id\":"
              << first_frame[conn] << ",\"dir\":\"" << (m.outbound ? "out" : "in") << "\",\"t\":" << jstr(done_read)
              << ",\"op\":" << unsigned(op) << ",\"len\":" << msg.size();
            first_frame.erase(conn);
            if (op == 1) o << ",\"text\":" << jstr(std::string(msg.begin(), msg.end()));
            else if (op == 2) {
                std::string env = envelope(msg);
                if (!env.empty()) o << ",\"game\":" << env;
                else o << ",\"hex\":\"" << hex(msg.data(), msg.size()) << "\"";
            }
            o << "}\n";
            if (work_ms > 0) std::this_thread::sleep_for(std::chrono::duration<double, std::milli>(work_ms));
            out << o.str();
            out.flush();
            state[conn] = m.id;
            save_state();
            ++messages;
        }
        if (std::chrono::steady_clock::now() - last > std::chrono::seconds(5)) {
            last = std::chrono::steady_clock::now();
            std::fprintf(stderr, "analyzer: %ld frames, %ld messages, %ld passed over; behind by up to %.1f s\n", frames,
                         messages, skipped, behind_max);
        }
    }
    std::fprintf(stderr, "analyzer: stopped; %ld frames, %ld messages, %ld passed over; behind by up to %.1f s\n", frames,
                 messages, skipped, behind_max);
    return 0;
}
