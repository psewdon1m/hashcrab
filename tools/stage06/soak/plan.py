"""Approved 12-hour profile and deterministic assignment."""

from collections import Counter
import json
import math

DURATION = 43_200
DAY = 86_400
HOUR = 3_600
SITES = ("climate-a", "climate-b", "web", "models")
ROLES = (*SITES, "agent-web", "agent-models", "api")
LOGGED = (*SITES, "v1-machine", "mcp")
MIX = ("climate-a", "climate-b", "web", "climate-a", "climate-b",
       "models", "v1-machine", "mcp", "api", "api")
ZONE = "hashcrab-soak12.test"


class ValidationError(ValueError):
    """A validation failure with a fixed, safe operator message."""


def require(condition, message):
    if not condition:
        raise ValidationError(message)


def read_plan(path):
    data = json.loads(path.read_text())
    for key in (
        "expectedRequestsPerSecond", "peakRequestsPerSecond", "peakSecondsPerHour",
        "minimumFreeGiB", "minimumFreePercent", "minimumAvailableMemoryMiB",
        "maximumIngestionLagP95Seconds", "maximumCatchupSeconds",
        "maximumEdgeP99Ms", "maximumApiP99Ms",
    ):
        value = data[key]
        require(type(value) in (float, int) and math.isfinite(value) and value > 0, key)
    target = 10 * data["expectedRequestsPerSecond"]
    peak = data["peakRequestsPerSecond"]
    duration = data["peakSecondsPerHour"]
    require(type(peak) is int and target < peak <= 24, "peak must exceed the mean and be at most 24 requests/second")
    require(type(duration) is int and duration <= 600, "peaks must last at most ten minutes each hour")
    ordinary = (target * HOUR - peak * duration) / (HOUR - duration)
    require(ordinary > 0, "peaks exceed the daily request budget")
    require(4 <= data["minimumFreeGiB"] and 20 <= data["minimumFreePercent"] < 100,
            "minimum disk reserve is 4 GiB and 20 percent")
    require(data["minimumAvailableMemoryMiB"] >= 256, "memory reserve must be at least 256 MiB")
    require(type(data.get("durationSeconds")) is int and
            (data["durationSeconds"], data["expectedRequestsPerSecond"], peak, duration) ==
            (DURATION, 0.5, 12, 120), "plan differs from the approved 12-hour profile")
    return data, ordinary


def schedule(plan, ordinary, second):
    offset = second % HOUR
    peak_length = plan["peakSecondsPerHour"]
    if offset < peak_length:
        return plan["peakRequestsPerSecond"]
    start = (second // HOUR) * (HOUR - peak_length) + offset - peak_length
    return math.floor((start + 1) * ordinary + 1e-9) - math.floor(start * ordinary + 1e-9)


def plan_summary(plan, ordinary):
    total = sum(schedule(plan, ordinary, second) for second in range(plan["durationSeconds"]))
    request_mix = Counter(MIX[index % len(MIX)] for index in range(total % len(MIX)))
    for role, count in Counter(MIX).items():
        request_mix[role] += count * (total // len(MIX))
    return {"seconds": plan["durationSeconds"], "expectedMeanRps": plan["expectedRequestsPerSecond"],
            "plannedMeanRps": total / plan["durationSeconds"], "ordinaryRps": ordinary,
            "peakRps": plan["peakRequestsPerSecond"], "peakSecondsPerHour": plan["peakSecondsPerHour"],
            "plannedRequests": total, "requestsByRole": dict(request_mix)}
