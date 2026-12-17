"""Expert onboarding as the expert: profile bio, one specialization, weekly schedule, slots (UC-04, UC-05)."""
from selenium.common.exceptions import TimeoutException
from selenium.webdriver.common.by import By

from seed.seeders.base import Seeder
from seed.ui import SeedUI

DAYS = ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"]
PROFILE_SUBMIT = (By.XPATH, "//form[.//*[@id='expert-bio']]//button[@type='submit']")
SPEC_SELECT = (By.CSS_SELECTOR, "select[aria-label='Specialization to add']")
DAY_CHECKBOX = "//label[normalize-space(.)='{day}']/input[@type='checkbox']"


def button_with_text(text: str):
    return (By.XPATH, f"//button[contains(normalize-space(.), '{text}')]")


class ExpertProfileSeeder(Seeder):
    name = "expert_profiles"
    depends_on = ["experts", "specializations"]
    api_cost = 15

    def key(self, row):
        return row["email"]

    def login_key(self, row):
        return row["email"]

    def seed_batch(self, ui: SeedUI, rows):
        row = rows[0]
        self.update_profile(ui, row)
        added = self.add_specialization(ui, row["specialization"])
        self.save_schedule(ui, row)
        self.generate_slots(ui, row["generate_days"])
        return f"specialization={'added' if added else 'skipped'}"

    def update_profile(self, ui: SeedUI, row):
        ui.open("/expert/settings")
        bio = ui.find((By.ID, "expert-bio"))
        # The form is reset from the profile query once it loads; wait for that before typing.
        ui.wait().until(lambda _: ui.find((By.ID, "expert-fullName")).get_attribute("value"))
        ui.set_value(bio, row["bio"])
        ui.set_value((By.ID, "expert-introductionVideoUrl"), row["intro_video_url"])
        ui.click(PROFILE_SUBMIT)
        ui.expect_success_toast()

    def add_specialization(self, ui: SeedUI, name: str) -> bool:
        try:
            ui.select_by_text(SPEC_SELECT, name, timeout=5)
        except Exception:
            return False  # already added on a previous run, or the specialization is missing
        ui.click(button_with_text("Add specialization"))
        ui.expect_success_toast()
        return True

    def save_schedule(self, ui: SeedUI, row):
        ui.open("/expert/schedule")
        ui.find(button_with_text("Save weekly template"))
        enabled_days = {int(d) for d in row["schedule_days"].split()}
        for number, day in enumerate(DAYS, start=1):
            checkbox = ui.find((By.XPATH, DAY_CHECKBOX.format(day=day)))
            if checkbox.is_selected() != (number in enabled_days):
                ui.driver.execute_script("arguments[0].click();", checkbox)
            if number in enabled_days:
                ui.select_by_text((By.CSS_SELECTOR, f"select[aria-label='{day} shift template']"), row["shift_name"])
                ui.set_value((By.CSS_SELECTOR, f"input[aria-label='{day} price (VND)']"), row["price"])
        ui.click(button_with_text("Save weekly template"))
        ui.expect_success_toast()

    def generate_slots(self, ui: SeedUI, days):
        try:
            days_input = ui.find((By.XPATH, "//label[contains(., 'Days ahead')]//input"), timeout=5)
        except TimeoutException:
            return
        ui.set_value(days_input, days)
        ui.click(button_with_text("Generate slots"))
        ui.expect_success_toast()
