from typing import List, Optional

from seed.generate_data import PASSWORD
from seed.ui import SeedUI

ADMIN = "__admin__"


class Seeder:
    """One feature = one CSV file in seed/data/ seeded through one UI flow.

    The runner groups rows into batches (``batch_key``), batches into logins
    (``login_key``) and records every finished batch in ``seed/state/<env>/``
    so a re-run only seeds what is still missing.
    """

    name: str = ""
    depends_on: List[str] = []
    # Rough number of gateway API calls one batch makes (page loads + mutation + refetch).
    api_cost: int = 3

    def key(self, row: dict) -> str:
        raise NotImplementedError

    def batch_key(self, row: dict) -> str:
        return self.key(row)

    def login_key(self, row: dict) -> Optional[str]:
        """ADMIN, a seeded account email, or None for anonymous flows."""
        return ADMIN

    def login(self, ui: SeedUI, login_key: Optional[str], row: dict):
        if login_key is None:
            if ui.current_user is not None:
                ui.logout()
        elif login_key == ADMIN:
            ui.login_admin()
        else:
            ui.login(login_key, PASSWORD)

    def prepare(self, state):
        """Called once before seeding; lets a seeder read other features' state."""

    def seed_batch(self, ui: SeedUI, rows: List[dict]) -> Optional[str]:
        """Creates the rows through the UI. Returns optional info saved in the state file."""
        raise NotImplementedError
