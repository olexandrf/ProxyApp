"""The job queue: a Redis stream read by one consumer group that all workers share.

An entry stays pending until its result is handed over, so a job outlives the worker that took
it. While a job runs, its worker keeps renewing the claim. An entry nobody has renewed for
CLAIM_IDLE_MS belonged to a worker that died, and the next free worker takes it over. That limit
does not depend on the search timeout: a slow search is renewed for as long as it runs.
"""

import contextlib
from dataclasses import dataclass

from redis.exceptions import ResponseError

RENEW_SEC = 3.0
CLAIM_IDLE_MS = 10_000  # several missed renewals, not one late one
BLOCK_MS = 2_000

# A job that has brought down this many workers is not given to another one.
MAX_DELIVERIES = 3


@dataclass(frozen=True)
class Entry:
    id: str
    payload: str
    deliveries: int = 1


class JobQueue:
    def __init__(self, redis, stream: str, group: str, consumer: str):
        self.redis, self.stream, self.group, self.consumer = redis, stream, group, consumer
        self.running: set[str] = set()

    async def take(self) -> Entry | None:
        """A job left by a dead worker, else a new one, else None after BLOCK_MS."""
        try:
            entry = await self._take_abandoned() or await self._take_new()
        except ResponseError as e:
            # The first start, or Redis came back empty.
            if not str(e).startswith("NOGROUP"):
                raise
            await self._create_group()
            return None
        if entry:
            self.running.add(entry.id)
        return entry

    async def _create_group(self) -> None:
        with contextlib.suppress(ResponseError):  # BUSYGROUP: another worker was first
            # From 0, not $: jobs queued before the first worker started count too.
            await self.redis.xgroup_create(self.stream, self.group, id="0", mkstream=True)

    async def _take_new(self) -> Entry | None:
        streams = await self.redis.xreadgroup(self.group, self.consumer, {self.stream: ">"}, count=1, block=BLOCK_MS)
        if not streams:
            return None
        entry_id, fields = streams[0][1][0]
        return Entry(entry_id, fields.get("job", ""))

    async def _take_abandoned(self) -> Entry | None:
        idle = await self.redis.xpending_range(self.stream, self.group, min="-", max="+", count=10, idle=CLAIM_IDLE_MS)
        for pending in idle:
            entry_id = pending["message_id"]
            if entry_id in self.running:
                continue  # ours: renewals were held up by a Redis outage
            # Only one worker wins: the claim resets the idle time the others ask for.
            claimed = await self.redis.xclaim(self.stream, self.group, self.consumer, CLAIM_IDLE_MS, [entry_id])
            if claimed:
                return Entry(entry_id, claimed[0][1].get("job", ""), pending["times_delivered"] + 1)
        return None

    async def renew(self) -> None:
        """Resets the idle time of the running jobs. `justid` leaves the delivery count alone."""
        if self.running:
            await self.redis.xclaim(self.stream, self.group, self.consumer, 0, list(self.running), justid=True)

    def confirm(self, pipe, entry_id: str) -> None:
        """Adds to `pipe` what removes a finished job, so it happens together with its result."""
        pipe.xack(self.stream, self.group, entry_id)
        pipe.xdel(self.stream, entry_id)

    def release(self, entry_id: str) -> None:
        """Stops the renewals. An entry that was not confirmed is taken over later."""
        self.running.discard(entry_id)

    async def leave(self) -> None:
        """Removes this consumer on a clean stop, unless it still has unconfirmed jobs."""
        if not await self.redis.xpending_range(
            self.stream, self.group, min="-", max="+", count=1, consumername=self.consumer
        ):
            await self.redis.xgroup_delconsumer(self.stream, self.group, self.consumer)
