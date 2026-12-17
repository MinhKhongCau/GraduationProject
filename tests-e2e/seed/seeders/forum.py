"""Community forum posts and comments, written by seeded patients/experts (UC-13)."""
from selenium.common.exceptions import TimeoutException
from selenium.webdriver.common.by import By
from selenium.webdriver.common.keys import Keys

from seed.seeders.base import Seeder
from seed.ui import MissingDependencyError, SeedUI

EDITOR = (By.CSS_SELECTOR, ".mdxeditor [contenteditable='true']")
TAG_INPUT = (By.CSS_SELECTOR, "input[placeholder='Type # to add a tag']")
COMMENT_BOX = (By.CSS_SELECTOR, "textarea[aria-label='Write a comment...']")


def forum_base(ui: SeedUI) -> str:
    return "/expert/forum" if "/expert" in ui.driver.current_url else "/patient/forum"


class ForumPostSeeder(Seeder):
    name = "forum_posts"
    depends_on = ["patients", "experts"]
    api_cost = 8

    def key(self, row):
        return row["post_key"]

    def login_key(self, row):
        return row["author_email"]

    def seed_batch(self, ui: SeedUI, rows):
        row = rows[0]
        base = forum_base(ui)
        ui.open(f"{base}/new")
        ui.select_by_text((By.ID, "post-category"), row["category"])
        ui.set_value((By.ID, "post-title"), row["title"])
        ui.set_value((By.ID, "post-summary"), row["summary"])
        ui.type_rich_text(EDITOR, row["content"])

        tag_input = ui.find(TAG_INPUT)
        for tag in row["tags"].split():
            tag_input.send_keys(f"#{tag}", Keys.SPACE)

        ui.click((By.XPATH, "//button[@type='submit' and contains(., 'Publish post')]"))
        try:
            ui.wait().until(lambda d: f"{base}/" in d.current_url and not d.current_url.endswith("/new"))
        except TimeoutException:
            ui.raise_page_errors("post was not published")
        # Info = slug, used by the comment seeder to find the post.
        return ui.driver.current_url.split(f"{base}/", 1)[1].split("?")[0]


class ForumCommentSeeder(Seeder):
    name = "forum_comments"
    depends_on = ["forum_posts"]
    api_cost = 7

    def __init__(self):
        self.post_slugs = {}

    def key(self, row):
        return row["comment_key"]

    def login_key(self, row):
        return row["author_email"]

    def prepare(self, state):
        self.post_slugs = state.infos("forum_posts")

    def seed_batch(self, ui: SeedUI, rows):
        row = rows[0]
        slug = self.post_slugs.get(row["post_key"])
        if not slug:
            raise MissingDependencyError(f"post {row['post_key']} has not been seeded yet")

        ui.open(f"{forum_base(ui)}/{slug}")
        box = ui.find(COMMENT_BOX)
        ui.set_value(box, row["content"])
        ui.click((By.XPATH, "//textarea[@aria-label='Write a comment...']/following::button[normalize-space(.)='Post'][1]"))
        try:
            # The composer clears itself once the comment is saved.
            ui.wait().until(lambda _: ui.find(COMMENT_BOX).get_attribute("value") == "")
        except TimeoutException:
            ui.raise_page_errors("comment was not posted")
        return slug
