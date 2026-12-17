// fiddler_recorder: DDS -> disk while Fiddler goes on capturing.  Nothing in Fiddler is cleared,
// so a WebSocket is never cut.
//
//   fiddler_recorder STORE [--seg-sessions 1000] [--fsync]
//   fiddler_recorder STORE --export CAPTURE OUT.saz        one .saz of all that is stored
//
// STORE/<capture>/sessions/<sid>_c.txt _s.txt _m.xml   written when the session arrives (_m.xml
//                                                      last: its presence says the session is whole);
//                                                      a later sample of it (a WebSocket at its handshake,
//                                                      then finished) is written over it
// STORE/<capture>/sessions/<sid>_w.txt                 a WebSocket, each message appended on arrival
// STORE/<capture>/saz/<capture>-NNNN.saz               live archives Fiddler opens: each session is
//     appended when it arrives.  A WebSocket's _w.txt goes in when the connection is closed (a close
//     frame each way), or, still open, as it stands when the segment is sealed (every --seg-sessions
//     sessions, and on exit); an open one goes on in the next segment.
//
// Started again, it reads STORE and passes over what the bridge sends again (TRANSIENT_LOCAL).
#include <atomic>
#include <csignal>
#include <cstdio>
#include <filesystem>
#include <fstream>
#include <map>
#include <memory>
#include <regex>
#include <set>
#include <sstream>
#include <string>

#include <fastdds/dds/core/condition/WaitSet.hpp>
#include <fastdds/dds/subscriber/SampleInfo.hpp>

#include "fiddler_dds/endpoint.hpp"
#include "fiddler_dds/lock.hpp"
#include "fiddler_dds/wire.hpp"
#include "fiddler_dds/zip.hpp"

namespace fs = std::filesystem;
using namespace fiddler_dds;
using eprosima::fastrtps::types::ReturnCode_t;

static const std::string CONTENT_TYPES =
    "<?xml version=\"1.0\" encoding=\"utf-8\" ?>\r\n<Types xmlns=\"http://schemas.openxmlformats.org/package/2006/"
    "content-types\">\r\n<Default Extension=\"htm\" ContentType=\"text/html\" />\r\n<Default Extension=\"xml\" "
    "ContentType=\"application/xml\" />\r\n<Default Extension=\"txt\" ContentType=\"text/plain\" />\r\n</Types>";
static const std::string COMMENT = "Fiddler Session Archive, written live by fiddler_recorder from the fiddler/* DDS topics";
static std::atomic<bool> g_stop{false};

static std::string slurp(const fs::path& p) {
    std::ifstream f(p, std::ios::binary);
    std::ostringstream s;
    s << f.rdbuf();
    return s.str();
}
static void write_file(const fs::path& p, const Bytes& b) {
    fs::path tmp = p;
    tmp += ".tmp";
    {
        std::ofstream f(tmp, std::ios::binary | std::ios::trunc);
        f.write(reinterpret_cast<const char*>(b.data()), std::streamsize(b.size()));
        if (!f) throw std::runtime_error("write " + tmp.string());
    }
    fs::rename(tmp, p);
}
static std::string safe(const std::string& cap) { return std::regex_replace(cap, std::regex("[^A-Za-z0-9_.\\-]"), "_"); }

struct Conn {
    fs::path path;
    std::set<int32_t> ids;
    bool closed_out = false, closed_in = false;

    explicit Conn(fs::path p) : path(std::move(p)) {
        if (fs::exists(path))
            for (auto& e : parse_ws_file(slurp(path))) {
                ids.insert(e.id);
                see(e.outbound, e.raw);
            }
    }
    void see(bool outbound, const Bytes& raw) {
        try {
            if (decode_frame(raw).opcode == 0x8) (outbound ? closed_out : closed_in) = true;
        } catch (const std::exception&) {
        }
    }
    bool append(const WsMessage& m) {
        if (ids.count(m.id)) return false;
        bool fresh = !fs::exists(path);
        std::ofstream f(path, std::ios::binary | std::ios::app);
        if (fresh) f << WS_FILE_START;
        f << ws_entry(m);
        f.flush();
        if (!f) throw std::runtime_error("append " + path.string());
        ids.insert(m.id);
        see(m.outbound, m.raw);
        return true;
    }
    bool closed() const { return closed_out && closed_in; }
};

class Capture {
public:
    Capture(const fs::path& root, const std::string& cap, int seg_sessions, bool fsync)
        : cap_(cap), seg_sessions_(seg_sessions), fsync_(fsync) {
        dir_ = root / safe(cap);
        sdir_ = dir_ / "sessions";
        zdir_ = dir_ / "saz";
        fs::create_directories(sdir_);
        fs::create_directories(zdir_);
        for (auto& e : fs::directory_iterator(sdir_)) {
            std::string n = e.path().filename().string();
            int32_t sid = std::atoi(n.c_str());
            if (n.size() > 6 && n.compare(n.size() - 6, 6, "_m.xml") == 0) done_.insert(sid);
            if (n.size() > 6 && n.compare(n.size() - 6, 6, "_w.txt") == 0) conns_.emplace(sid, std::make_unique<Conn>(e.path()));
        }
        width_ = std::max<size_t>(3, std::to_string(seg_sessions).size());
        for (auto& e : fs::directory_iterator(zdir_)) {
            std::string n = e.path().filename().string();
            if (n.size() > 9 && n.compare(n.size() - 4, 4, ".saz") == 0)
                seg_no_ = std::max(seg_no_, std::atoi(n.substr(n.size() - 8, 4).c_str()));
        }
        new_segment();
        for (auto& [sid, c] : conns_)       // started again: open WebSockets go on in this segment
            if (done_.count(sid) && !c->closed()) seg_session(sid);
    }

    bool on_session(const HttpSession& s) {
        if (done_.count(s.sid)) {
            // the same instance again: a WebSocket written at its handshake, now finished.  The store
            // holds the latest sample; a live segment holds the session as it stood when it went in
            fs::path m = sdir_ / (std::to_string(s.sid) + "_m.xml");
            if (Bytes(s.meta) == [&] { auto t = slurp(m); return Bytes(t.begin(), t.end()); }()) return false;
            write_file(sdir_ / (std::to_string(s.sid) + "_s.txt"), s.response);
            write_file(m, s.meta);
            return true;
        }
        write_file(sdir_ / (std::to_string(s.sid) + "_c.txt"), s.request);
        write_file(sdir_ / (std::to_string(s.sid) + "_s.txt"), s.response);
        write_file(sdir_ / (std::to_string(s.sid) + "_m.xml"), s.meta);
        done_.insert(s.sid);
        if (s.websocket) conn(s.sid);
        if (int(seg_num_.size()) >= seg_sessions_) seal(true);
        seg_session(s.sid);
        auto it = conns_.find(s.sid);
        if (it != conns_.end() && it->second->closed()) seg_ws(s.sid);
        return true;
    }

    bool on_ws(const WsMessage& m) {
        Conn& c = conn(m.sid);
        if (!c.append(m)) return false;
        if (c.closed() && seg_num_.count(m.sid)) seg_ws(m.sid);
        return true;
    }

    void seal(bool rotate) {
        for (auto& [sid, num] : seg_num_)
            if (conns_.count(sid)) seg_ws(sid);
        if (!rotate) return;
        std::vector<int32_t> open;
        for (auto& [sid, num] : seg_num_)
            if (conns_.count(sid) && !conns_[sid]->closed()) open.push_back(sid);
        new_segment();
        for (auto sid : open) seg_session(sid);
    }

    std::string segment_path() const { return seg_->path(); }

private:
    Conn& conn(int32_t sid) {
        auto& p = conns_[sid];
        if (!p) p = std::make_unique<Conn>(sdir_ / (std::to_string(sid) + "_w.txt"));
        return *p;
    }
    void new_segment() {
        ++seg_no_;
        char name[32];
        std::snprintf(name, sizeof name, "-%04d.saz", seg_no_);
        seg_ = std::make_unique<ZipAppender>((zdir_ / (safe(cap_) + name)).string(), COMMENT, fsync_);
        seg_->add("[Content_Types].xml", CONTENT_TYPES);
        seg_num_.clear();
        seg_ws_written_.clear();
    }
    void seg_session(int32_t sid) {
        std::string num = std::to_string(seg_num_.size() + 1);
        num = std::string(width_ > num.size() ? width_ - num.size() : 0, '0') + num;
        seg_num_[sid] = num;
        auto rd = [&](const char* k) { return slurp(sdir_ / (std::to_string(sid) + k)); };
        seg_->add_many({{"raw/" + num + "_c.txt", rd("_c.txt")},
                        {"raw/" + num + "_s.txt", rd("_s.txt")},
                        {"raw/" + num + "_m.xml", rd("_m.xml")}});
    }
    void seg_ws(int32_t sid) {   // the connection as it stands, into this segment (once per segment)
        if (seg_ws_written_.count(sid) || !seg_num_.count(sid) || !conns_.count(sid)) return;
        if (!fs::exists(conns_[sid]->path)) return;
        seg_->add("raw/" + seg_num_[sid] + "_w.txt", slurp(conns_[sid]->path));
        seg_ws_written_.insert(sid);
    }

    std::string cap_;
    int seg_sessions_;
    bool fsync_;
    fs::path dir_, sdir_, zdir_;
    std::set<int32_t> done_;
    std::map<int32_t, std::unique_ptr<Conn>> conns_;
    size_t width_ = 3;
    int seg_no_ = 0;
    std::unique_ptr<ZipAppender> seg_;
    std::map<int32_t, std::string> seg_num_;
    std::set<int32_t> seg_ws_written_;
};

static int do_export(const fs::path& root, const std::string& cap, const std::string& out) {
    fs::path sdir = root / safe(cap) / "sessions";
    if (!fs::is_directory(sdir)) {
        std::fprintf(stderr, "export: no capture %s in %s\n", cap.c_str(), root.c_str());
        return 1;
    }
    std::set<int32_t> sids;
    for (auto& e : fs::directory_iterator(sdir)) {
        std::string n = e.path().filename().string();
        if (n.size() > 6 && n.compare(n.size() - 6, 6, "_m.xml") == 0) sids.insert(std::atoi(n.c_str()));
    }
    size_t width = std::max<size_t>(3, std::to_string(sids.size()).size());
    ZipAppender z(out, COMMENT, false);
    std::vector<std::pair<std::string, std::string>> all{{"[Content_Types].xml", CONTENT_TYPES}};
    size_t i = 0;
    for (auto sid : sids) {
        std::string num = std::to_string(++i);
        num = std::string(width - std::min(width, num.size()), '0') + num;
        for (const char* k : {"_c.txt", "_s.txt", "_m.xml", "_w.txt"}) {
            fs::path p = sdir / (std::to_string(sid) + k);
            if (fs::exists(p)) all.emplace_back("raw/" + num + k, slurp(p));
        }
    }
    z.add_many(all);
    std::fprintf(stderr, "export: %zu sessions of %s -> %s\n", sids.size(), cap.c_str(), out.c_str());
    return 0;
}

int main(int argc, char** argv) {
    if (argc < 2) {
        std::fprintf(stderr, "usage: fiddler_recorder STORE [--seg-sessions N] [--fsync] | STORE --export CAPTURE OUT.saz\n");
        return 2;
    }
    fs::path root = argv[1];
    int seg_sessions = 1000;
    bool fsync = false;
    for (int i = 2; i < argc; ++i) {
        std::string a = argv[i];
        if (a == "--export" && i + 2 < argc) return do_export(root, argv[i + 1], argv[i + 2]);
        if (a == "--seg-sessions" && i + 1 < argc) seg_sessions = std::atoi(argv[++i]);
        else if (a == "--fsync") fsync = true;
        else { std::fprintf(stderr, "recorder: unknown argument %s\n", a.c_str()); return 2; }
    }
    fs::create_directories(root);
    fs::path store_id = fs::weakly_canonical(fs::absolute(root));   // one name per directory: "s", "./s/", a link to it
    if (!store_id.has_filename()) store_id = store_id.parent_path();
    hold_lock_or_exit("recorder", store_id.string());   // STORE.lock, beside STORE
    Endpoint ep("fiddler_recorder");
    auto [r_session, r_ws] = ep.readers();
    eprosima::fastdds::dds::WaitSet waitset;
    for (auto* r : {r_session, r_ws}) {
        auto& c = r->get_statuscondition();
        c.set_enabled_statuses(eprosima::fastdds::dds::StatusMask::data_available());
        waitset.attach_condition(c);
    }
    std::signal(SIGTERM, [](int) { g_stop = true; });
    std::signal(SIGINT, [](int) { g_stop = true; });
    std::map<std::string, std::unique_ptr<Capture>> caps;
    auto cap = [&](const std::string& name) -> Capture& {
        auto& p = caps[name];
        if (!p) p = std::make_unique<Capture>(root, name, seg_sessions, fsync);
        return *p;
    };
    long n_s = 0, n_w = 0, dup = 0;
    std::fprintf(stderr, "recorder: storing into %s\n", root.c_str());
    auto last = std::chrono::steady_clock::now();
    while (!g_stop) {
        eprosima::fastdds::dds::ConditionSeq active;
        waitset.wait(active, {0, 200000000});
        eprosima::fastdds::dds::SampleInfo si;
        // sessions first: a session taken in the same pass as its frames gets its entry first
        HttpSession s;
        while (!g_stop && r_session->take_next_sample(&s, &si) == ReturnCode_t::RETCODE_OK)
            if (si.valid_data) (cap(s.capture).on_session(s) ? n_s : dup) += 1;
        WsMessage m;
        while (!g_stop && r_ws->take_next_sample(&m, &si) == ReturnCode_t::RETCODE_OK)
            if (si.valid_data) (cap(m.capture).on_ws(m) ? n_w : dup) += 1;
        if (std::chrono::steady_clock::now() - last > std::chrono::seconds(5)) {
            last = std::chrono::steady_clock::now();
            std::fprintf(stderr, "recorder: %ld sessions, %ld ws messages stored, %ld already held\n", n_s, n_w, dup);
        }
    }
    for (auto& [name, c] : caps) c->seal(false);
    std::fprintf(stderr, "recorder: stopped; %ld sessions, %ld ws messages stored, %ld already held\n", n_s, n_w, dup);
    return 0;
}
