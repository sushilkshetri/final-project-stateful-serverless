"""Test 2, booking: a flash sale. test2_booking.sh sends 2,000 bookings per
run, first on 1 event (high contention), then on 100 events (low). Each buyer
tries 3 times on one event, so the third try meets the 2-ticket limit unless
the event is sold out.

To add this load to a side by hand:
  locust -f loadtest/test2_booking.py --host <http_url>
"""

from common import OBJECTS, PREFIX, Base


class BookingUser(Base):
    """Every 3 requests a new buyer arrives and picks one of OBJECTS events.
    The warm-up books on a separate event, so the measured events start with
    every seat free."""

    def request(self, phase):
        """Book one seat for the current buyer."""
        count = self.done if phase == "run" else self.warm
        if count % 3 == 0:
            self.buyer = f"{self.uid}-{phase[0]}{count // 3}"
            if phase == "run":
                self.event = f"{PREFIX}-e{self.rng.randrange(OBJECTS)}"
            else:
                self.event = f"{PREFIX}-warm"
        self.call(phase, f"/events/{self.event}/book", self.event, {"userId": self.buyer}, self.buyer)
