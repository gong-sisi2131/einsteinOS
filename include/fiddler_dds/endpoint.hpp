// The participant and the two topics, the same in every process.
//
// QoS:
//   RELIABLE            every sample reaches every live reader, resent until acked.
//   reader KEEP_ALL     a reader slow to take loses nothing: samples wait in its own history.
//   writer history      KEEP_LAST(depth) per instance, or KEEP_ALL (--keep-all): which one keeps
//                       Fiddler's side from waiting on a reader that died is measured, not assumed
//                       (bench: tests/stall.sh).
//   TRANSIENT_LOCAL     a reader that starts late, or again after a crash, is sent what the writer
//                       still holds, then the live stream.
//   resources           unlimited (<= 0), payloads grow as needed (a response can be ~1 MB).
#pragma once

#include <cstdlib>
#include <stdexcept>
#include <string>

#include <fastdds/dds/domain/DomainParticipant.hpp>
#include <fastdds/dds/domain/DomainParticipantFactory.hpp>
#include <fastdds/dds/publisher/DataWriter.hpp>
#include <fastdds/dds/publisher/Publisher.hpp>
#include <fastdds/dds/publisher/qos/DataWriterQos.hpp>
#include <fastdds/dds/subscriber/DataReader.hpp>
#include <fastdds/dds/subscriber/Subscriber.hpp>
#include <fastdds/dds/subscriber/qos/DataReaderQos.hpp>
#include <fastdds/dds/topic/Topic.hpp>
#include <fastdds/dds/topic/TypeSupport.hpp>

#include "types.hpp"

namespace fiddler_dds {

namespace dds = eprosima::fastdds::dds;

struct WriterHistory {
    bool keep_all = false;
    int32_t depth = 1000000;   // KEEP_LAST: samples kept per instance (per connection)
};

class Endpoint {
public:
    explicit Endpoint(const std::string& name) {
        int domain = 0;
        if (const char* d = std::getenv("FIDDLER_DDS_DOMAIN")) domain = std::atoi(d);
        dds::DomainParticipantQos pq = dds::PARTICIPANT_QOS_DEFAULT;
        pq.name(name);
        dp_ = dds::DomainParticipantFactory::get_instance()->create_participant(domain, pq);
        if (!dp_) throw std::runtime_error("create_participant failed");
        session_type_ = dds::TypeSupport(new HttpSessionType("fiddler::HttpSession"));
        ws_type_ = dds::TypeSupport(new WsMessageType("fiddler::WsMessage"));
        session_type_.register_type(dp_);
        ws_type_.register_type(dp_);
        t_session_ = dp_->create_topic(SESSION_TOPIC, "fiddler::HttpSession", dds::TOPIC_QOS_DEFAULT);
        t_ws_ = dp_->create_topic(WS_TOPIC, "fiddler::WsMessage", dds::TOPIC_QOS_DEFAULT);
        if (!t_session_ || !t_ws_) throw std::runtime_error("create_topic failed");
    }

    ~Endpoint() {
        dp_->delete_contained_entities();
        dds::DomainParticipantFactory::get_instance()->delete_participant(dp_);
    }

    static dds::DataWriterQos writer_qos(const WriterHistory& h) {
        dds::DataWriterQos q = dds::DATAWRITER_QOS_DEFAULT;
        q.reliability().kind = dds::RELIABLE_RELIABILITY_QOS;
        q.reliability().max_blocking_time = {10, 0};
        q.durability().kind = dds::TRANSIENT_LOCAL_DURABILITY_QOS;
        if (h.keep_all) {
            q.history().kind = dds::KEEP_ALL_HISTORY_QOS;
        } else {
            q.history().kind = dds::KEEP_LAST_HISTORY_QOS;
            q.history().depth = h.depth;
        }
        q.resource_limits().max_samples = 0;
        q.resource_limits().max_instances = 0;
        q.resource_limits().max_samples_per_instance = 0;
        q.endpoint().history_memory_policy = eprosima::fastrtps::rtps::DYNAMIC_REUSABLE_MEMORY_MODE;
        q.publish_mode().kind = dds::ASYNCHRONOUS_PUBLISH_MODE;  // write() hands off, a thread sends
        return q;
    }

    static dds::DataReaderQos reader_qos() {
        dds::DataReaderQos q = dds::DATAREADER_QOS_DEFAULT;
        q.reliability().kind = dds::RELIABLE_RELIABILITY_QOS;
        q.durability().kind = dds::TRANSIENT_LOCAL_DURABILITY_QOS;
        q.history().kind = dds::KEEP_ALL_HISTORY_QOS;
        q.resource_limits().max_samples = 0;
        q.resource_limits().max_instances = 0;
        q.resource_limits().max_samples_per_instance = 0;
        q.endpoint().history_memory_policy = eprosima::fastrtps::rtps::DYNAMIC_REUSABLE_MEMORY_MODE;
        return q;
    }

    std::pair<dds::DataWriter*, dds::DataWriter*> writers(const WriterHistory& h) {
        auto* pub = dp_->create_publisher(dds::PUBLISHER_QOS_DEFAULT);
        auto q = writer_qos(h);
        auto* a = pub->create_datawriter(t_session_, q);
        auto* b = pub->create_datawriter(t_ws_, q);
        if (!a || !b) throw std::runtime_error("create_datawriter failed (QoS rejected?)");
        return {a, b};
    }

    std::pair<dds::DataReader*, dds::DataReader*> readers() {
        auto* sub = dp_->create_subscriber(dds::SUBSCRIBER_QOS_DEFAULT);
        auto q = reader_qos();
        auto* a = sub->create_datareader(t_session_, q);
        auto* b = sub->create_datareader(t_ws_, q);
        if (!a || !b) throw std::runtime_error("create_datareader failed (QoS rejected?)");
        return {a, b};
    }

    dds::DomainParticipant* participant() { return dp_; }

private:
    dds::DomainParticipant* dp_ = nullptr;
    dds::TypeSupport session_type_, ws_type_;
    dds::Topic* t_session_ = nullptr;
    dds::Topic* t_ws_ = nullptr;
};

}  // namespace fiddler_dds
