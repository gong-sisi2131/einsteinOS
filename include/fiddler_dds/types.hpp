// What travels between Fiddler and whoever reads it: two keyed topics.
//
//   fiddler/session  one sample per finished HTTP session: the bytes Fiddler writes to a .saz
//                    (_c.txt, _s.txt, _m.xml).  Instance = (capture, sid).
//   fiddler/ws       one sample per WebSocket message: the frame as on the wire, with Fiddler's
//                    headers for it.  Instance = (capture, sid): a connection is one instance and
//                    its messages that instance's samples, in order.
//
// capture names one run of Fiddler (its sids start from 1 again after a restart).
//
// The type support is written by hand against TopicDataType, as Apollo Cyber does for its
// messages (no fastddsgen): what moonds ports of Fast-DDS's API is what these use.
#pragma once

#include <cstdint>
#include <cstring>
#include <string>
#include <utility>
#include <vector>

#include <fastcdr/Cdr.h>
#include <fastcdr/FastBuffer.h>
#include <fastdds/dds/topic/TopicDataType.hpp>
#include <fastrtps/utils/md5.h>

namespace fiddler_dds {

using Bytes = std::vector<uint8_t>;

struct HttpSession {
    std::string capture;  // key
    int32_t sid = 0;      // key
    Bytes request;        // raw/NNN_c.txt
    Bytes response;       // raw/NNN_s.txt
    Bytes meta;           // raw/NNN_m.xml
    bool websocket = false;  // an upgrade: its messages come on fiddler/ws under the same sid
};

struct WsMessage {
    std::string capture;  // key
    int32_t sid = 0;      // key
    int32_t id = 0;       // Fiddler's message ID within the connection
    bool outbound = false;  // client -> server
    std::vector<std::string> header_names;   // Fiddler's headers for the message, in order
    std::vector<std::string> header_values;
    Bytes raw;            // the frame as on the wire: header, mask, payload
};

inline const char* SESSION_TOPIC = "fiddler/session";
inline const char* WS_TOPIC = "fiddler/ws";

namespace detail {

inline void put(eprosima::fastcdr::Cdr& c, const HttpSession& s) {
    c << s.capture << s.sid << s.request << s.response << s.meta << s.websocket;
}
inline void get(eprosima::fastcdr::Cdr& c, HttpSession& s) {
    c >> s.capture >> s.sid >> s.request >> s.response >> s.meta >> s.websocket;
}
inline void put(eprosima::fastcdr::Cdr& c, const WsMessage& m) {
    c << m.capture << m.sid << m.id << m.outbound << m.header_names << m.header_values << m.raw;
}
inline void get(eprosima::fastcdr::Cdr& c, WsMessage& m) {
    c >> m.capture >> m.sid >> m.id >> m.outbound >> m.header_names >> m.header_values >> m.raw;
}

// an upper bound of the CDR size: every field aligned to 4, a string's NUL, the encapsulation
inline size_t bound(const std::string& s) { return 8 + s.size() + 1; }
inline size_t bound(const Bytes& b) { return 8 + b.size(); }
inline size_t bound(const std::vector<std::string>& v) {
    size_t n = 8;
    for (auto& s : v) n += bound(s);
    return n;
}
inline uint32_t size_of(const HttpSession& s) {
    return uint32_t(4 + bound(s.capture) + 8 + bound(s.request) + bound(s.response) + bound(s.meta) + 8);
}
inline uint32_t size_of(const WsMessage& m) {
    return uint32_t(4 + bound(m.capture) + 8 + 8 + 8 + bound(m.header_names) + bound(m.header_values) + bound(m.raw));
}

}  // namespace detail

// The key hash: MD5 of the key members in big-endian CDR (the RTPS rule for keys over 16 bytes;
// applied to every key here, so equal keys give equal handles whatever the capture's length).
inline void key_hash(const std::string& capture, int32_t sid, eprosima::fastrtps::rtps::InstanceHandle_t* h) {
    std::vector<char> buf(capture.size() + 16);
    eprosima::fastcdr::FastBuffer fb(buf.data(), buf.size());
    eprosima::fastcdr::Cdr c(fb, eprosima::fastcdr::Cdr::BIG_ENDIANNESS, eprosima::fastcdr::XCDRv1);
    c << capture << sid;
    MD5 md5;
    md5.update(buf.data(), static_cast<unsigned int>(c.get_serialized_data_length()));
    md5.finalize();
    for (int i = 0; i < 16; ++i) h->value[i] = md5.digest[i];
}

template <typename T>
class TypeSupport : public eprosima::fastdds::dds::TopicDataType {
public:
    explicit TypeSupport(const char* name) {
        setName(name);
        m_typeSize = 4096;          // a first guess for the payload pool; samples grow past it
        m_isGetKeyDefined = true;
        auto_fill_type_object(false);
        auto_fill_type_information(false);
    }

    bool serialize(void* data, eprosima::fastrtps::rtps::SerializedPayload_t* payload) override {
        auto& d = *static_cast<T*>(data);
        uint32_t need = detail::size_of(d);
        if (payload->max_size < need) payload->reserve(need);
        eprosima::fastcdr::FastBuffer fb(reinterpret_cast<char*>(payload->data), payload->max_size);
        eprosima::fastcdr::Cdr c(fb, eprosima::fastcdr::Cdr::DEFAULT_ENDIAN, eprosima::fastcdr::XCDRv1);
        payload->encapsulation = c.endianness() == eprosima::fastcdr::Cdr::BIG_ENDIANNESS ? CDR_BE : CDR_LE;
        try {
            c.serialize_encapsulation();
            detail::put(c, d);
        } catch (const std::exception&) {
            return false;
        }
        payload->length = static_cast<uint32_t>(c.get_serialized_data_length());
        return true;
    }

    bool deserialize(eprosima::fastrtps::rtps::SerializedPayload_t* payload, void* data) override {
        eprosima::fastcdr::FastBuffer fb(reinterpret_cast<char*>(payload->data), payload->length);
        eprosima::fastcdr::Cdr c(fb, eprosima::fastcdr::Cdr::DEFAULT_ENDIAN, eprosima::fastcdr::XCDRv1);
        try {
            c.read_encapsulation();
            detail::get(c, *static_cast<T*>(data));
        } catch (const std::exception&) {
            return false;
        }
        return true;
    }

    std::function<uint32_t()> getSerializedSizeProvider(void* data) override {
        return [data]() { return detail::size_of(*static_cast<T*>(data)); };
    }

    void* createData() override { return new T(); }
    void deleteData(void* data) override { delete static_cast<T*>(data); }

    bool getKey(void* data, eprosima::fastrtps::rtps::InstanceHandle_t* h, bool) override {
        auto& d = *static_cast<T*>(data);
        key_hash(d.capture, d.sid, h);
        return true;
    }
};

using HttpSessionType = TypeSupport<HttpSession>;
using WsMessageType = TypeSupport<WsMessage>;

}  // namespace fiddler_dds
