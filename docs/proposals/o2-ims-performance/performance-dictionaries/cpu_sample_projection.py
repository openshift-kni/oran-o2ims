# SPDX-FileCopyrightText: Red Hat
# SPDX-License-Identifier: Apache-2.0

"""Executable reference for the draft CPU projection; no storage client.

The caller must verify complete, marker-preserving history from one consistent
read view of one physical series, including replica labels. Stream completion
alone is not that proof. Events contain millisecond timestamps and original
IEEE 754 value bits, before non-finite filtering.
"""

import math
import struct


STALE_NAN_BITS = 0x7FF0000000000002


def project_cpu_sample(
    events,
    evaluation_ms,
    *,
    read_start_ms,
    read_end_ms,
    valid_from_ms,
    valid_until_ms,
    lookback_ms,
    history_complete,
    retained_sample=None,
):
    """Return the selected (timestamp, value) pair, or None when unavailable.

    retained_sample, when supplied, must be an unchanged (timestamp, value_bits)
    event in this read. A later sample never validates an earlier retained pair.
    The inclusive read bounds cover the entire request, not just this tick.
    Conflicts anywhere within those bounds invalidate every evaluation.
    """
    if (
        not history_complete
        or lookback_ms <= 0
        or not read_start_ms <= evaluation_ms <= read_end_ms
        or not valid_from_ms <= evaluation_ms < valid_until_ms
    ):
        return None

    by_timestamp = {}
    for timestamp, bits in events:
        if not read_start_ms <= timestamp <= read_end_ms:
            continue
        if timestamp in by_timestamp and by_timestamp[timestamp] != bits:
            return None
        by_timestamp[timestamp] = bits

    # Validate the full read before limiting selection to this evaluation.
    by_timestamp = {
        timestamp: bits
        for timestamp, bits in by_timestamp.items()
        if timestamp <= evaluation_ms
    }
    if not by_timestamp:
        return None

    latest = max(by_timestamp)
    timestamp, bits = retained_sample or (latest, by_timestamp[latest])
    if by_timestamp.get(timestamp) != bits or bits == STALE_NAN_BITS:
        return None
    if any(
        timestamp < boundary <= evaluation_ms and value_bits == STALE_NAN_BITS
        for boundary, value_bits in by_timestamp.items()
    ):
        return None
    if timestamp != latest:
        return None
    if (
        not valid_from_ms <= timestamp < valid_until_ms
        or not 0 <= evaluation_ms - timestamp < lookback_ms
    ):
        return None

    value = struct.unpack(">d", bits.to_bytes(8, "big"))[0]
    return (timestamp, value) if math.isfinite(value) else None
