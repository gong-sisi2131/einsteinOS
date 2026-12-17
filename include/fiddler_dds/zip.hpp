// A .saz that grows while it is read: each entry is written over the old central directory,
// then the directory is written again after it, so the file is a whole zip between appends.
// A crash inside an append can leave this one segment damaged; the store's own files are
// written first and the whole capture can be exported again from them (recorder --export).
#pragma once

#include <zlib.h>

#include <cstdint>
#include <cstdio>
#include <ctime>
#include <stdexcept>
#include <string>
#include <vector>

#include <fcntl.h>
#include <unistd.h>

namespace fiddler_dds {

class ZipAppender {
public:
    ZipAppender(const std::string& path, const std::string& comment, bool fsync_each)
        : path_(path), comment_(comment), fsync_(fsync_each) {
        fd_ = ::open(path.c_str(), O_RDWR | O_CREAT | O_TRUNC, 0644);
        if (fd_ < 0) throw std::runtime_error("cannot create " + path);
        write_directory();
    }
    ~ZipAppender() {
        if (fd_ >= 0) ::close(fd_);
    }
    ZipAppender(const ZipAppender&) = delete;
    ZipAppender& operator=(const ZipAppender&) = delete;

    void add(const std::string& name, const std::string& data) { add_many({{name, data}}); }

    void add_many(const std::vector<std::pair<std::string, std::string>>& entries) {
        if (::lseek(fd_, static_cast<off_t>(dir_offset_), SEEK_SET) < 0) throw std::runtime_error("seek");
        for (auto& [name, data] : entries) {
            Entry e;
            e.name = name;
            e.offset = dir_offset_;
            e.crc = crc32(0L, reinterpret_cast<const Bytef*>(data.data()), static_cast<uInt>(data.size()));
            e.size = static_cast<uint32_t>(data.size());
            std::string body = deflate_raw(data);
            if (body.size() < data.size()) {
                e.method = 8;
            } else {
                e.method = 0;
                body = data;
            }
            e.csize = static_cast<uint32_t>(body.size());
            dos_time(e.time, e.date);
            std::string h;
            u32(h, 0x04034b50); u16(h, 20); u16(h, 0x0800); u16(h, e.method); u16(h, e.time); u16(h, e.date);
            u32(h, e.crc); u32(h, e.csize); u32(h, e.size); u16(h, uint16_t(name.size())); u16(h, 0);
            h += name;
            put(h);
            put(body);
            dir_offset_ += h.size() + body.size();
            entries_.push_back(e);
        }
        write_directory();
    }

    const std::string& path() const { return path_; }
    size_t entries() const { return entries_.size(); }

private:
    struct Entry {
        std::string name;
        uint64_t offset = 0;
        uint32_t crc = 0, size = 0, csize = 0;
        uint16_t method = 0, time = 0, date = 0;
    };

    void write_directory() {
        std::string d;
        for (auto& e : entries_) {
            u32(d, 0x02014b50); u16(d, 20); u16(d, 20); u16(d, 0x0800); u16(d, e.method); u16(d, e.time);
            u16(d, e.date); u32(d, e.crc); u32(d, e.csize); u32(d, e.size); u16(d, uint16_t(e.name.size()));
            u16(d, 0); u16(d, 0); u16(d, 0); u16(d, 0); u32(d, 0); u32(d, uint32_t(e.offset));
            d += e.name;
        }
        std::string end;
        u32(end, 0x06054b50); u16(end, 0); u16(end, 0); u16(end, uint16_t(entries_.size()));
        u16(end, uint16_t(entries_.size())); u32(end, uint32_t(d.size())); u32(end, uint32_t(dir_offset_));
        u16(end, uint16_t(comment_.size()));
        end += comment_;
        if (::lseek(fd_, static_cast<off_t>(dir_offset_), SEEK_SET) < 0) throw std::runtime_error("seek");
        put(d);
        put(end);
        if (::ftruncate(fd_, static_cast<off_t>(dir_offset_ + d.size() + end.size())) != 0)
            throw std::runtime_error("truncate " + path_);
        if (fsync_) ::fsync(fd_);
    }

    void put(const std::string& s) {
        size_t done = 0;
        while (done < s.size()) {
            ssize_t k = ::write(fd_, s.data() + done, s.size() - done);
            if (k <= 0) throw std::runtime_error("write " + path_);
            done += size_t(k);
        }
    }

    static std::string deflate_raw(const std::string& in) {
        z_stream z{};
        if (deflateInit2(&z, Z_DEFAULT_COMPRESSION, Z_DEFLATED, -15, 8, Z_DEFAULT_STRATEGY) != Z_OK)
            throw std::runtime_error("deflateInit2");
        std::string out(deflateBound(&z, uLong(in.size())), '\0');
        z.next_in = reinterpret_cast<Bytef*>(const_cast<char*>(in.data()));
        z.avail_in = uInt(in.size());
        z.next_out = reinterpret_cast<Bytef*>(&out[0]);
        z.avail_out = uInt(out.size());
        int rc = deflate(&z, Z_FINISH);
        out.resize(z.total_out);
        deflateEnd(&z);
        if (rc != Z_STREAM_END) throw std::runtime_error("deflate");
        return out;
    }

    static void dos_time(uint16_t& t, uint16_t& d) {
        std::time_t now = std::time(nullptr);
        std::tm tm{};
        localtime_r(&now, &tm);
        t = uint16_t(tm.tm_hour << 11 | tm.tm_min << 5 | tm.tm_sec / 2);
        d = uint16_t((tm.tm_year - 80) << 9 | (tm.tm_mon + 1) << 5 | tm.tm_mday);
    }
    static void u16(std::string& s, uint16_t v) { s += char(v & 0xff); s += char(v >> 8); }
    static void u32(std::string& s, uint32_t v) { u16(s, uint16_t(v & 0xffff)); u16(s, uint16_t(v >> 16)); }

    std::string path_, comment_;
    bool fsync_;
    int fd_ = -1;
    uint64_t dir_offset_ = 0;
    std::vector<Entry> entries_;
};

}  // namespace fiddler_dds
