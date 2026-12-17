// Fiddler -> bridge, over TCP (through ssh -L when the bridge is on another machine).
// Little-endian, what .NET's BinaryWriter writes:
//
//   record   = u32 length of the rest, u8 kind, fields
//   kind 'H' = str sender                       first record of a connection: who is sending
//   kind 'S' = u64 seq, str capture, i32 sid, u8 websocket, bytes request(_c), bytes response(_s), bytes meta(_m)
//   kind 'W' = u64 seq, str capture, i32 sid, i32 id, u8 outbound, u32 n, n x (str name, str value), bytes raw frame
//   kind 'Z' = u64 seq, str capture, str name, bytes saz      one sealed .saz segment as Fiddler wrote it
//              (5 Hz, nothing cleared): sessions new or changed since the last one, each open WebSocket
//              as it stands.  Segments overlap; the bridge passes over what it already wrote.
//   str / bytes = u32 length, then that many bytes (UTF-8 for str)
//
// bridge -> sender: u64, the highest seq of this sender that is written to DDS -- once in answer
// to 'H' (where to resume: the sender sends again everything after it) and then as records are
// written.  The sender keeps each record until it is acked, so a tunnel that breaks loses nothing;
// a record the bridge already wrote is passed over by seq.
#pragma once

#include <cstdint>
#include <cstring>
#include <stdexcept>
#include <string>
#include <variant>
#include <vector>

#include "types.hpp"

namespace fiddler_dds {

class Reader {
public:
    Reader(const uint8_t* p, size_t n) : p_(p), n_(n) {}
    uint8_t u8() { need(1); return p_[i_++]; }
    uint32_t u32() {
        need(4);
        uint32_t v = uint32_t(p_[i_]) | uint32_t(p_[i_ + 1]) << 8 | uint32_t(p_[i_ + 2]) << 16 | uint32_t(p_[i_ + 3]) << 24;
        i_ += 4;
        return v;
    }
    int32_t i32() { return static_cast<int32_t>(u32()); }
    uint64_t u64() { uint64_t lo = u32(); return lo | uint64_t(u32()) << 32; }
    Bytes bytes() {
        uint32_t n = u32();
        need(n);
        Bytes b(p_ + i_, p_ + i_ + n);
        i_ += n;
        return b;
    }
    std::string str() {
        Bytes b = bytes();
        return std::string(b.begin(), b.end());
    }
    bool done() const { return i_ == n_; }

private:
    void need(size_t k) {
        if (i_ + k > n_) throw std::runtime_error("record cut short");
    }
    const uint8_t* p_;
    size_t n_, i_ = 0;
};

struct Hello {
    std::string sender;
};
struct SazSegment {
    std::string capture, name;
    Bytes saz;
};
using Record = std::variant<Hello, HttpSession, WsMessage, SazSegment>;

// seq: the record's sequence number ('S' and 'W'; 0 for 'H')
inline Record parse_record(const uint8_t* p, size_t n, uint64_t& seq) {
    Reader r(p, n);
    uint8_t kind = r.u8();
    seq = 0;
    if (kind == 'H') {
        Hello h{r.str()};
        if (!r.done()) throw std::runtime_error("hello record has bytes past its fields");
        return h;
    }
    if (kind == 'S' || kind == 'W' || kind == 'Z') seq = r.u64();
    if (kind == 'Z') {
        SazSegment z;
        z.capture = r.str();
        z.name = r.str();
        z.saz = r.bytes();
        if (!r.done()) throw std::runtime_error("segment record has bytes past its fields");
        return z;
    }
    if (kind == 'S') {
        HttpSession s;
        s.capture = r.str();
        s.sid = r.i32();
        s.websocket = r.u8() != 0;
        s.request = r.bytes();
        s.response = r.bytes();
        s.meta = r.bytes();
        if (!r.done()) throw std::runtime_error("session record has bytes past its fields");
        return s;
    }
    if (kind == 'W') {
        WsMessage m;
        m.capture = r.str();
        m.sid = r.i32();
        m.id = r.i32();
        m.outbound = r.u8() != 0;
        uint32_t k = r.u32();
        if (k > 64) throw std::runtime_error("ws record claims too many headers");
        for (uint32_t i = 0; i < k; ++i) {
            m.header_names.push_back(r.str());
            m.header_values.push_back(r.str());
        }
        m.raw = r.bytes();
        if (!r.done()) throw std::runtime_error("ws record has bytes past its fields");
        return m;
    }
    throw std::runtime_error(std::string("unknown record kind ") + std::to_string(kind));
}

// ---- Fiddler's _w.txt: "\r\n", then per message:
//      {Request|Response}-Length: N\r\n{Name: value\r\n}...\r\n<N bytes>\r\n
//      so a file messages are appended to is whole after each one.
inline const std::string WS_FILE_START = "\r\n";

inline std::string ws_entry(const WsMessage& m) {
    std::string s = std::string(m.outbound ? "Request-Length: " : "Response-Length: ") + std::to_string(m.raw.size()) + "\r\n";
    for (size_t i = 0; i < m.header_names.size(); ++i) s += m.header_names[i] + ": " + m.header_values[i] + "\r\n";
    s += "\r\n";
    s.append(reinterpret_cast<const char*>(m.raw.data()), m.raw.size());
    s += "\r\n";
    return s;
}

struct WsEntry {
    int32_t id;
    bool outbound;
    Bytes raw;
    std::vector<std::pair<std::string, std::string>> headers;   // after the -Length line, in order
};

// the ids (and frames) already in a _w.txt; throws on a file that is not whole
inline std::vector<WsEntry> parse_ws_file(const std::string& d) {
    std::vector<WsEntry> out;
    if (d.empty()) return out;
    if (d.compare(0, 2, "\r\n")) throw std::runtime_error("_w.txt does not start with CRLF");
    size_t i = 2;
    while (i < d.size()) {
        size_t end = d.find("\r\n\r\n", i);
        if (end == std::string::npos) throw std::runtime_error("_w.txt: headers not ended");
        std::string head = d.substr(i, end - i);
        bool out_ = head.rfind("Request-Length: ", 0) == 0;
        if (!out_ && head.rfind("Response-Length: ", 0) != 0) throw std::runtime_error("_w.txt: unknown message kind");
        size_t len = std::stoul(head.substr(head.find(": ") + 2));
        int32_t id = int32_t(out.size()) + 1;
        std::vector<std::pair<std::string, std::string>> hs;
        size_t q = head.find("\r\n");
        while (q != std::string::npos) {
            size_t e = head.find("\r\n", q + 2);
            std::string line = head.substr(q + 2, e == std::string::npos ? std::string::npos : e - q - 2);
            size_t c = line.find(": ");
            if (c == std::string::npos) throw std::runtime_error("_w.txt: a header without ': '");
            hs.emplace_back(line.substr(0, c), line.substr(c + 2));
            if (hs.back().first == "ID") id = std::stoi(hs.back().second);
            q = e;
        }
        i = end + 4;
        if (i + len + 2 > d.size() || d.compare(i + len, 2, "\r\n")) throw std::runtime_error("_w.txt: message cut short");
        out.push_back({id, out_, Bytes(d.begin() + i, d.begin() + i + len), std::move(hs)});
        i += len + 2;
    }
    return out;
}

// ---- RFC 6455 frames, as Fiddler records them (one whole frame, mask included)
struct Frame {
    bool fin;
    uint8_t opcode;
    Bytes payload;  // unmasked
};

inline Frame decode_frame(const Bytes& raw) {
    if (raw.size() < 2) throw std::runtime_error("frame shorter than its header");
    uint64_t n = raw[1] & 0x7f;
    size_t i = 2;
    if (n == 126) {
        if (raw.size() < 4) throw std::runtime_error("frame header cut short");
        n = uint64_t(raw[2]) << 8 | raw[3];
        i = 4;
    } else if (n == 127) {
        if (raw.size() < 10) throw std::runtime_error("frame header cut short");
        n = 0;
        for (int k = 2; k < 10; ++k) n = n << 8 | raw[k];
        i = 10;
    }
    bool masked = raw[1] & 0x80;
    uint8_t key[4] = {0, 0, 0, 0};
    if (masked) {
        if (raw.size() < i + 4) throw std::runtime_error("frame mask cut short");
        std::memcpy(key, &raw[i], 4);
        i += 4;
    }
    if (raw.size() < i + n) throw std::runtime_error("frame payload cut short");
    Frame f{bool(raw[0] & 0x80), uint8_t(raw[0] & 0x0f), Bytes(raw.begin() + i, raw.begin() + i + n)};
    if (masked)
        for (size_t j = 0; j < f.payload.size(); ++j) f.payload[j] ^= key[j & 3];
    return f;
}

}  // namespace fiddler_dds
