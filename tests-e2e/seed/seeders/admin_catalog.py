"""Admin-only catalog data: specializations (UC-15) and assessment data (UC-18)."""
from selenium.webdriver.common.by import By

from seed.seeders.base import Seeder
from seed.ui import SeedError, SeedUI

DIALOG = "//div[@role='dialog']"
DIALOG_SUBMIT = (By.XPATH, f"{DIALOG}//button[@type='submit']")


def button_with_text(text: str, scope: str = ""):
    return (By.XPATH, f"{scope}//button[contains(normalize-space(.), '{text}')]")


def add_rows(ui: SeedUI, row_locator, wanted: int, add_button):
    """Clicks the modal's "add row" button until it has `wanted` rows."""
    for _ in range(wanted + 5):
        if len(ui.find_all(row_locator)) >= wanted:
            return
        ui.click(add_button)
    raise SeedError(f"could not add {wanted} rows to the form")


class AdminModalSeeder(Seeder):
    """Shared flow: open the admin page, click the create button, fill the modal, submit."""

    path = ""
    open_button_text = ""

    def open_create_modal(self, ui: SeedUI):
        if not ui.driver.current_url.endswith(self.path):
            ui.open(self.path)
        ui.click(button_with_text(self.open_button_text))
        ui.find((By.XPATH, DIALOG))

    def submit_modal(self, ui: SeedUI):
        ui.click(DIALOG_SUBMIT)
        ui.expect_success_toast()


class SpecializationSeeder(AdminModalSeeder):
    name = "specializations"
    path = "/admin/specializations"
    open_button_text = "Thêm chuyên khoa"

    def key(self, row):
        return row["code"]

    def seed_batch(self, ui, rows):
        row = rows[0]
        self.open_create_modal(ui)
        ui.set_value((By.ID, "spec-code"), row["code"])
        ui.set_value((By.ID, "spec-name"), row["name"])
        ui.set_value((By.ID, "spec-slug"), row["slug"])
        ui.set_value((By.ID, "spec-description"), row["description"])
        ui.set_value((By.ID, "spec-symptoms"), row["symptoms"])
        ui.set_value((By.ID, "spec-location"), row["location"])
        self.submit_modal(ui)


class DimensionSeeder(AdminModalSeeder):
    name = "assessment_dimensions"
    path = "/admin/dimensions"
    open_button_text = "Tạo khía cạnh mới"

    def key(self, row):
        return row["code"]

    def seed_batch(self, ui, rows):
        row = rows[0]
        self.open_create_modal(ui)
        ui.set_value((By.ID, "dimensions-code"), row["code"])
        ui.set_value((By.ID, "dimensions-name"), row["name"])
        ui.set_value((By.ID, "dimensions-description"), row["description"])
        self.submit_modal(ui)


class OptionGroupSeeder(AdminModalSeeder):
    name = "assessment_option_groups"
    path = "/admin/option-groups"
    open_button_text = "Tạo nhóm mới"

    LABEL_INPUTS = (By.XPATH, f"{DIALOG}//input[@placeholder='Nhãn phương án (e.g. Rất nhiều)']")

    def key(self, row):
        return row["group_code"]

    def seed_batch(self, ui, rows):
        row = rows[0]
        options = [opt.split(":") for opt in row["options"].split("|")]
        self.open_create_modal(ui)
        ui.set_value((By.ID, "option-groups-groupCode"), row["group_code"])
        ui.set_value((By.ID, "option-groups-groupName"), row["group_name"])
        ui.set_value((By.ID, "option-groups-description"), row["description"])

        # The form starts with two option rows; add more as needed.
        add_rows(ui, self.LABEL_INPUTS, len(options), button_with_text("Thêm tùy chọn", DIALOG))
        if len(ui.find_all(self.LABEL_INPUTS)) > len(options):
            raise ValueError("option groups need at least 2 options")

        def inputs(placeholder):
            return ui.find_all((By.XPATH, f"{DIALOG}//input[@placeholder='{placeholder}']"))

        for index, (label, value, score) in enumerate(options):
            ui.set_value(inputs("Nhãn phương án (e.g. Rất nhiều)")[index], label)
            ui.set_value(inputs("Value")[index], value)
            ui.set_value(inputs("Score")[index], score)
            ui.set_value(inputs("Order")[index], index + 1)
        self.submit_modal(ui)


class TemplateSeeder(AdminModalSeeder):
    name = "assessment_templates"
    path = "/admin/templates"
    open_button_text = "Tạo bài test mới"

    def key(self, row):
        return row["code"]

    def seed_batch(self, ui, rows):
        row = rows[0]
        self.open_create_modal(ui)
        ui.set_value((By.ID, "templatemodal-code"), row["code"])
        ui.set_value((By.ID, "templatemodal-title"), row["title"])
        ui.set_value((By.ID, "templatemodal-description"), row["description"])
        self.submit_modal(ui)


class QuestionSeeder(AdminModalSeeder):
    """One bulk submit per template: all CSV rows of a template go into one modal."""

    name = "assessment_questions"
    depends_on = ["assessment_templates", "assessment_option_groups", "assessment_dimensions"]
    api_cost = 6
    path = "/admin/questions"
    open_button_text = "Thêm câu hỏi (Bulk)"

    CONTENT_INPUTS = (By.XPATH, f"{DIALOG}//*[@placeholder='Nội dung câu hỏi...']")
    ORDER_INPUTS = (By.XPATH, f"{DIALOG}//input[@placeholder='Thứ tự']")
    DIMENSION_SELECTS = (By.XPATH, f"{DIALOG}//select[not(@id='questions-bulkGroupId')]")

    def key(self, row):
        return f"{row['template_code']}#{row['question_order']}"

    def batch_key(self, row):
        return row["template_code"]

    def seed_batch(self, ui, rows):
        ui.open(self.path)
        ui.select_by_text((By.ID, "questions-selectedTemplateSlug"), rows[0]["template_code"])
        ui.click(button_with_text(self.open_button_text))
        ui.find((By.XPATH, DIALOG))
        ui.select_by_text((By.ID, "questions-bulkGroupId"), rows[0]["group_code"])

        add_rows(ui, self.CONTENT_INPUTS, len(rows), button_with_text("Thêm câu", DIALOG))

        for index, row in enumerate(rows):
            ui.set_value(ui.find_all(self.CONTENT_INPUTS)[index], row["content"])
            ui.select_by_text(ui.find_all(self.DIMENSION_SELECTS)[index], row["dimension_code"])
            ui.set_value(ui.find_all(self.ORDER_INPUTS)[index], row["question_order"])
        self.submit_modal(ui)
