"""Thin Selenium wrapper used by every seeder: browser setup, React-safe input, login, toasts."""
import time

from selenium import webdriver
from selenium.common.exceptions import TimeoutException
from selenium.webdriver.chrome.options import Options
from selenium.webdriver.chrome.service import Service
from selenium.webdriver.common.by import By
from selenium.webdriver.support import expected_conditions as EC
from selenium.webdriver.support.ui import WebDriverWait

from seed.config import SeedConfig

# Sets a value through the native setter so React (controlled inputs and
# react-hook-form) sees the change, then fires the events React listens to.
_SET_VALUE_JS = """
const el = arguments[0], value = arguments[1];
const proto = el.tagName === 'TEXTAREA' ? HTMLTextAreaElement.prototype
            : el.tagName === 'SELECT' ? HTMLSelectElement.prototype
            : HTMLInputElement.prototype;
Object.getOwnPropertyDescriptor(proto, 'value').set.call(el, value);
el.dispatchEvent(new Event('input', { bubbles: true }));
el.dispatchEvent(new Event('change', { bubbles: true }));
"""

# Picks the <option> whose text equals `text` or ends with "(text)" (admin selects
# render "Name (CODE)"). Returns false when no option matches.
_SELECT_BY_TEXT_JS = """
const select = arguments[0], text = arguments[1];
const option = Array.from(select.options).find(o => {
  const t = o.text.trim();
  return t === text || t.endsWith('(' + text + ')');
});
if (!option) return false;
Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value').set.call(select, option.value);
select.dispatchEvent(new Event('change', { bubbles: true }));
return true;
"""

SUCCESS_TOAST = (By.XPATH, "//div[@role='status' and contains(@class,'border-l-success')]")
ERROR_TOAST = (By.XPATH, "//div[@role='alert' and contains(@class,'border-l-danger')]")
DISMISS_TOAST = (By.CSS_SELECTOR, "div[role='status'] button[aria-label='Dismiss'], div[role='alert'] button[aria-label='Dismiss']")
FIELD_ERROR = (By.CSS_SELECTOR, "p.text-danger, .text-red-500")


class SeedError(Exception):
    """A row failed in a way the runner may retry."""


class MissingDependencyError(SeedError):
    """The row needs data from another feature that is not seeded yet; not retried."""


class DuplicateError(SeedError):
    """The row already exists on the server; the runner records it as done."""


DUPLICATE_HINTS = ("exist", "đã tồn tại", "already", "duplicate", "trùng", "409", "conflict", "đã được sử dụng")


def raise_for_message(message: str):
    if any(hint in message.lower() for hint in DUPLICATE_HINTS):
        raise DuplicateError(message)
    raise SeedError(message)


def create_driver(config: SeedConfig) -> webdriver.Chrome:
    options = Options()
    if config.headless:
        options.add_argument("--headless=new")
    options.add_argument("--window-size=1920,1080")
    options.add_argument("--disable-gpu")
    options.add_argument("--lang=en-US")
    if config.chrome_binary:
        options.binary_location = config.chrome_binary
    service = Service(executable_path=config.chromedriver_path) if config.chromedriver_path else Service()
    driver = webdriver.Chrome(options=options, service=service)
    driver.set_page_load_timeout(config.page_timeout * 3)
    return driver


class SeedUI:
    def __init__(self, driver: webdriver.Chrome, config: SeedConfig):
        self.driver = driver
        self.config = config
        self.timeout = config.page_timeout
        self.current_user = None

    # ---------- navigation & element helpers ----------
    def open(self, path: str):
        self.driver.get(f"{self.config.base_url}{path}")

    def wait(self, timeout=None) -> WebDriverWait:
        return WebDriverWait(self.driver, timeout or self.timeout)

    def find(self, locator, timeout=None):
        return self.wait(timeout).until(EC.visibility_of_element_located(locator))

    def find_all(self, locator):
        return self.driver.find_elements(*locator)

    def click(self, locator, timeout=None):
        element = self.wait(timeout).until(EC.element_to_be_clickable(locator))
        self.driver.execute_script("arguments[0].scrollIntoView({block: 'center'});", element)
        try:
            element.click()
        except Exception:
            self.driver.execute_script("arguments[0].click();", element)

    def set_value(self, target, value):
        element = self.find(target) if isinstance(target, tuple) else target
        self.driver.execute_script(_SET_VALUE_JS, element, str(value))

    def select_by_text(self, target, text, timeout=None):
        """Waits until the <select> has an option matching `text` (options load async)."""
        element = self.find(target) if isinstance(target, tuple) else target
        try:
            self.wait(timeout).until(lambda _: self.driver.execute_script(_SELECT_BY_TEXT_JS, element, text))
        except TimeoutException:
            raise SeedError(f"option '{text}' not found in select")

    def type_rich_text(self, editor_root_locator, text):
        """MDXEditor (Lexical) only reacts to real key events, so type into its contenteditable."""
        editable = self.find(editor_root_locator)
        editable.click()
        editable.send_keys(text)

    def url_contains(self, fragment, timeout=None) -> bool:
        try:
            self.wait(timeout).until(EC.url_contains(fragment))
            return True
        except TimeoutException:
            return False

    # ---------- toast handling ----------
    def dismiss_toasts(self):
        for button in self.find_all(DISMISS_TOAST):
            try:
                button.click()
            except Exception:
                pass

    def expect_success_toast(self, timeout=None):
        """Waits for the app's success toast; raises with the error toast/field error text otherwise."""
        end = time.time() + (timeout or self.timeout)
        while time.time() < end:
            if self.find_all(SUCCESS_TOAST):
                self.dismiss_toasts()
                return
            errors = [e.text for e in self.find_all(ERROR_TOAST) if e.text.strip()]
            if errors:
                self.dismiss_toasts()
                raise_for_message(errors[0])
            time.sleep(0.2)
        self.raise_page_errors("no success toast")

    def raise_page_errors(self, fallback: str):
        errors = [e.text for e in self.find_all(ERROR_TOAST) + self.find_all(FIELD_ERROR) if e.text.strip()]
        raise_for_message(errors[0] if errors else fallback)

    # ---------- auth ----------
    def logout(self):
        self.open("/auth/login")
        self.driver.delete_all_cookies()
        self.driver.execute_script("window.localStorage.clear(); window.sessionStorage.clear();")
        self.current_user = None

    def login(self, email: str, password: str):
        if self.current_user == email:
            return
        self.logout()
        self.open("/auth/login")
        self.set_value((By.CSS_SELECTOR, "input[name='email']"), email)
        self.set_value((By.CSS_SELECTOR, "input[name='password']"), password)
        self.click((By.CSS_SELECTOR, "button[type='submit']"))
        try:
            self.wait().until(lambda d: any(p in d.current_url for p in ("/patient", "/expert", "/admin")))
        except TimeoutException:
            self.raise_page_errors(f"login failed for {email}")
        self.current_user = email

    def login_admin(self):
        self.login(self.config.admin_email, self.config.admin_password)
