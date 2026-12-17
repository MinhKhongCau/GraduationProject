from selenium.webdriver.common.by import By

from seed.seeders.base import Seeder
from seed.ui import SeedUI

ROLE_BUTTON = "//div[@role='group']//button[contains(., '{label}')]"


class AccountSeeder(Seeder):
    """Registers accounts through /auth/register (UC-02)."""

    api_cost = 2

    def __init__(self, name: str, role_label: str):
        self.name = name
        self.role_label = role_label

    def key(self, row):
        return row["email"]

    def login_key(self, row):
        return None

    def seed_batch(self, ui: SeedUI, rows):
        row = rows[0]
        ui.open("/auth/register")
        role_button = (By.XPATH, ROLE_BUTTON.format(label=self.role_label))
        ui.click(role_button)
        ui.wait().until(lambda _: ui.find(role_button).get_attribute("aria-pressed") == "true")

        ui.set_value((By.CSS_SELECTOR, "input[name='fullName']"), row["full_name"])
        ui.set_value((By.CSS_SELECTOR, "input[name='email']"), row["email"])
        ui.set_value((By.CSS_SELECTOR, "input[name='dateOfBirth']"), row["date_of_birth"])
        ui.set_value((By.CSS_SELECTOR, "input[name='password']"), row["password"])
        ui.set_value((By.CSS_SELECTOR, "input[name='confirmPassword']"), row["password"])
        ui.click((By.CSS_SELECTOR, "form button[type='submit']"))

        # Success redirects to the login page.
        if not ui.url_contains("/auth/login"):
            ui.raise_page_errors("register did not redirect to /auth/login")
        return None
