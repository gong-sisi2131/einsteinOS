#!/bin/bash
# env/acceptance/eProsima__Fast-DDS.sh — moonds' completion standard as a communication layer.
#
# The kernel runs this last in the integration unit, at eProsima/Fast-DDS's last commit only
# (kernel/integration_acceptance.go), from the unit's workspace, the build directory as $1. That
# build is not used: moonds is built again inside Apollo's own dev image, whose glibc 2.27 does not
# load a library built on the pod (Ubuntu 20.04). Accepted: every Cyber test passing with Apollo's own
# Fast-RTPS 1.5.0 — 81 of 83 measured on 091c4f44 on 12/15, every RTPS test among them — passes with
# moonds in its place (cyber_baseline.sh accept-src, then compare). The two failing with Apollo's own
# are Cyber's shared-memory transport and do not go through Fast-RTPS.
set -u
CB=${CYBER_BASELINE:-/root/cyber_baseline.sh}
[ -f "$CB" ] || { echo "no $CB on this machine: the acceptance runs where the Cyber baseline was measured (cyber_baseline.sh test)"; exit 1; }
src=$(git rev-parse --show-toplevel 2>/dev/null || pwd)
out=$(bash "$CB" accept-src "$src" 2>&1); rc=$?
printf '%s\n' "$out" | tail -25
[ "$rc" -eq 0 ] && printf '%s\n' "$out" | grep -qx ACCEPTED
