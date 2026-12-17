// Reading a whole .saz from memory: the entries listed in its central directory, stored or
// deflated (what Fiddler and ZipAppender write).  A segment that is not a whole zip throws.
#pragma once

#include <zlib.h>

#include <cstdint>
#include <map>
#include <stdexcept>
#include <string>
#include <vector>

namespace fiddler_dds {

inline std::map<std::string, std::string> unzip(const std::vector<uint8_t>& z) {
    auto u16 = [&](size_t i) -> uint32_t {
        if (i + 2 > z.size()) throw std::runtime_error("zip cut short");
        return uint32_t(z[i]) | uint32_t(z[i + 1]) << 8;
    };
    auto u32 = [&](size_t i) -> uint32_t { return u16(i) | u16(i + 2) << 16; };
    if (z.size() < 22) throw std::runtime_error("zip shorter than its end record");
    size_t eocd = std::string::npos;
    for (size_t i = z.size() - 22 + 1; i-- > 0 && z.size() - i <= 22 + 65535;)
        if (u32(i) == 0x06054b50) { eocd = i; break; }
    if (eocd == std::string::npos) throw std::runtime_error("zip has no end record (not sealed)");
    uint32_t count = u16(eocd + 10), dsize = u32(eocd + 12), doff = u32(eocd + 16);
    if (size_t(doff) + dsize > eocd) throw std::runtime_error("zip directory out of range");
    std::map<std::string, std::string> out;
    size_t p = doff;
    for (uint32_t k = 0; k < count; ++k) {
        if (u32(p) != 0x02014b50) throw std::runtime_error("zip directory entry damaged");
        uint32_t flags = u16(p + 8), method = u16(p + 10), crc = u32(p + 16), csize = u32(p + 20), size = u32(p + 24);
        uint32_t nlen = u16(p + 28), xlen = u16(p + 30), clen = u16(p + 32), loff = u32(p + 42);
        if (p + 46 + nlen > z.size()) throw std::runtime_error("zip name out of range");
        std::string name(z.begin() + p + 46, z.begin() + p + 46 + nlen);
        p += 46 + nlen + xlen + clen;
        if (flags & 1) throw std::runtime_error("zip entry " + name + " is encrypted");
        if (u32(loff) != 0x04034b50) throw std::runtime_error("zip local header damaged: " + name);
        size_t data = size_t(loff) + 30 + u16(loff + 26) + u16(loff + 28);
        if (data + csize > z.size()) throw std::runtime_error("zip entry out of range: " + name);
        std::string body;
        if (method == 0) {
            body.assign(z.begin() + data, z.begin() + data + csize);
        } else if (method == 8) {
            body.assign(size, '\0');
            char none = 0;                 // an empty entry: zlib wants an output pointer all the same
            z_stream s{};
            if (inflateInit2(&s, -15) != Z_OK) throw std::runtime_error("inflateInit2");
            s.next_in = const_cast<Bytef*>(&z[data]);
            s.avail_in = csize;
            s.next_out = reinterpret_cast<Bytef*>(body.empty() ? &none : &body[0]);
            s.avail_out = size;
            int rc = inflate(&s, Z_FINISH);
            inflateEnd(&s);
            if (rc != Z_STREAM_END || s.total_out != size) throw std::runtime_error("zip entry does not inflate: " + name);
        } else {
            throw std::runtime_error("zip method " + std::to_string(method) + ": " + name);
        }
        if (crc32(0L, reinterpret_cast<const Bytef*>(body.data()), uInt(body.size())) != crc)
            throw std::runtime_error("zip crc mismatch: " + name);
        out[name] = std::move(body);
    }
    return out;
}

}  // namespace fiddler_dds
