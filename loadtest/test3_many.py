"""Test 3, many objects: the same request as test 1 (add 1 to a random
counter), spread over 10,000 and then 100,000 counters. test3_many.sh uses the
same counters for every run of a size, like long-lived objects.

To add this load to a side by hand:
  locust -f loadtest/test3_many.py --host <http_url>
"""

from common import OBJECTS, PREFIX, Base


class ManyUser(Base):
    """Adds 1 to a random counter out of OBJECTS."""

    def request(self, phase):
        """Add 1 to one counter."""
        obj = f"{PREFIX}-c{self.rng.randrange(OBJECTS)}"
        self.call(phase, f"/counters/{obj}/add", obj)
