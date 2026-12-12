"""Test 1, counter: each user adds 1 to a random counter out of OBJECTS, back
to back. test1_counter.sh runs it on 1 counter (every request on one hot
object), then on 1,000.

To add this load to a side by hand:
  locust -f loadtest/test1_counter.py --host <http_url>
"""

from common import OBJECTS, PREFIX, Base


class CounterUser(Base):
    """Adds 1 to a random counter. The warm-up uses the same counters, so the
    measured part finds them awake."""

    def request(self, phase):
        """Add 1 to one counter."""
        obj = f"{PREFIX}-c{self.rng.randrange(OBJECTS)}"
        self.call(phase, f"/counters/{obj}/add", obj)
