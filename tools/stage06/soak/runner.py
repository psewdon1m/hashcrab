"""Request scheduling and draining. Transport, clock and workers are injectable."""

from collections import deque
import time

from checkpoint import PROBE_ROLES
from operations import OperationError

MAX_PENDING = 96


class Batches:
    def __init__(self, journal, executor, request):
        self.journal = journal
        self.executor = executor
        self.request = request
        self.batches = deque()

    @property
    def outstanding(self):
        return sum(len(requests) + len(probes) for _, requests, probes in self.batches)

    def submit(self, second):
        state = self.journal.state
        first = state.submitted
        roles = state.allocation(second)
        probes = list(PROBE_ROLES) if second % 60 == 0 else []
        # This fsync precedes the first call that could send a request.
        self.journal.append("dispatch", {"second": second, "roles": roles, "probes": probes})
        requests = [self.executor.submit(self.request, role, first + index, False)
                    for index, role in enumerate(roles)]
        availability = [self.executor.submit(self.request, role, second, True) for role in probes]
        self.batches.append((second, requests, availability))

    def collect(self, *, wait=False):
        while self.batches:
            second, requests, probes = self.batches[0]
            if not wait and not all(future.done() for future in (*requests, *probes)):
                break
            # A worker exception leaves the reservation pending. It must never be replayed.
            self.journal.append("complete", {
                "second": second, "requests": [list(future.result()) for future in requests],
                "probes": [list(future.result()) for future in probes],
            })
            self.batches.popleft()


def run(journal, traffic_pool, observer_pool, request, intake, guard, sample, stopping, clock=time):
    """Return a safe pause reason, or persist the completed load before finalization."""
    state = journal.state
    journal.append("segment")
    traffic = Batches(journal, traffic_pool, request)
    origin = clock.monotonic() - state.next_second
    observer = None
    reason = None

    while state.next_second < state.plan["durationSeconds"]:
        if stopping():
            reason = "operator_stop"
            break
        second = state.next_second
        delay = origin + second - clock.monotonic()
        if delay > 0:
            clock.sleep(delay)
        if stopping():
            reason = "operator_stop"
            break
        traffic.collect()
        if observer is not None and observer.done():
            try:
                observer.result()
            except OperationError:
                reason = "observer_failure"
                break
            observer = None
        reason = guard(check_memory=(second % 60 == 0))
        if reason:
            break
        if second % 60 == 0:
            journal.append("sample", sample())
            if observer is None:
                observer = observer_pool.submit(intake)
            journal.publish_status()
        probe_count = len(PROBE_ROLES) if second % 60 == 0 else 0
        if traffic.outstanding + len(state.allocation(second)) + probe_count > MAX_PENDING:
            traffic.collect(wait=True)
            reason = guard(check_memory=True)
            if reason or stopping():
                reason = reason or "operator_stop"
                break
        late = clock.monotonic() - (origin + second)
        if late >= 1:
            origin += late
            journal.append("delay", {"reason": "missed_dispatch_interval", "activeSecond": second,
                                     "wallSeconds": round(late, 3)})
        if stopping():
            reason = "operator_stop"
            break
        traffic.submit(second)

    # A normal stop waits even for results which had not arrived when the signal was set.
    traffic.collect(wait=True)
    if state.completed_seconds == state.plan["durationSeconds"]:
        remaining = origin + state.completed_seconds - clock.monotonic()
        if remaining > 0:
            clock.sleep(remaining)
        journal.complete_traffic()
        journal.publish_status()
    if observer is not None:
        try:
            observer.result()
        except OperationError:
            reason = reason or "observer_failure"
    return reason
