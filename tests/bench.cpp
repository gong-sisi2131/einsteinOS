// Measures on Fast-DDS what the Fiddler pipeline relies on.
//
//   bench writer [--keep-all] --size BYTES --count N --interval-ms M [--linger-s S]
//       writes N WsMessage samples on one connection (instance), M ms apart; prints the slowest
//       write() and when it happened.
//   bench reader --expect N [--wait-s S]
//       takes samples until N have come (or S seconds pass); checks ids 1..N each once and each
//       payload whole; prints what it got.
#include <chrono>
#include <cstdio>
#include <cstring>
#include <set>
#include <string>
#include <thread>

#include "fiddler_dds/endpoint.hpp"

using namespace fiddler_dds;
using clk = std::chrono::steady_clock;

static const char* arg(int argc, char** argv, const char* name, const char* dflt) {
    for (int i = 1; i + 1 < argc; ++i)
        if (!std::strcmp(argv[i], name)) return argv[i + 1];
    return dflt;
}
static bool flag(int argc, char** argv, const char* name) {
    for (int i = 1; i < argc; ++i)
        if (!std::strcmp(argv[i], name)) return true;
    return false;
}

int main(int argc, char** argv) {
    if (argc < 2) return 2;
    std::string mode = argv[1];
    if (mode == "writer") {
        WriterHistory h;
        h.keep_all = flag(argc, argv, "--keep-all");
        size_t size = std::stoul(arg(argc, argv, "--size", "1000"));
        int count = std::stoi(arg(argc, argv, "--count", "100"));
        int interval = std::stoi(arg(argc, argv, "--interval-ms", "20"));
        double linger = std::stod(arg(argc, argv, "--linger-s", "0"));
        Endpoint ep("bench-writer");
        auto w = ep.writers(h).second;
        auto t0 = clk::now();
        double worst = 0, worst_at = 0;
        int failed = 0;
        for (int i = 1; i <= count; ++i) {
            WsMessage m;
            m.capture = "bench";
            m.sid = 1;
            m.id = i;
            m.header_names = {"ID"};
            m.header_values = {std::to_string(i)};
            m.raw.assign(size, uint8_t(i & 0xff));
            auto a = clk::now();
            if (!w->write(&m)) ++failed;
            double dt = std::chrono::duration<double>(clk::now() - a).count();
            if (dt > worst) {
                worst = dt;
                worst_at = std::chrono::duration<double>(a - t0).count();
            }
            std::this_thread::sleep_for(std::chrono::milliseconds(interval));
        }
        std::printf("writer %s: %d writes of %zu B, %d failed; slowest write %.0f ms, begun at %.2f s\n",
                    h.keep_all ? "KEEP_ALL" : "KEEP_LAST", count, size, failed, worst * 1000, worst_at);
        std::fflush(stdout);
        std::this_thread::sleep_for(std::chrono::duration<double>(linger));
        return 0;
    }
    if (mode == "reader") {
        int expect = std::stoi(arg(argc, argv, "--expect", "100"));
        double wait_s = std::stod(arg(argc, argv, "--wait-s", "10"));
        Endpoint ep("bench-reader");
        auto r = ep.readers().second;
        std::set<int> ids;
        int dups = 0, damaged = 0;
        auto end = clk::now() + std::chrono::duration<double>(wait_s);
        while ((int)ids.size() < expect && clk::now() < end) {
            r->wait_for_unread_message({0, 200000000});
            WsMessage m;
            eprosima::fastdds::dds::SampleInfo si;
            while (r->take_next_sample(&m, &si) == eprosima::fastrtps::types::ReturnCode_t::RETCODE_OK) {
                if (!si.valid_data) continue;
                if (!ids.insert(m.id).second) ++dups;
                for (auto b : m.raw)
                    if (b != uint8_t(m.id & 0xff)) { ++damaged; break; }
            }
        }
        int missing = 0;
        for (int i = 1; i <= expect; ++i) missing += !ids.count(i);
        std::printf("reader: %zu of %d ids, %d missing, %d duplicate, %d damaged\n", ids.size(), expect, missing,
                    dups, damaged);
        return missing || dups || damaged;
    }
    return 2;
}
