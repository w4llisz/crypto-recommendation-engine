"""Browser smoke test for the synthetic local recommendation feed."""

import os
import socket
import subprocess
import time
from contextlib import contextmanager
from pathlib import Path
from urllib.error import URLError
from urllib.request import ProxyHandler, build_opener

from playwright.sync_api import expect, sync_playwright


FRONTEND = Path(__file__).resolve().parents[2]
API_ORIGIN = "http://127.0.0.1:8080"
UI_ORIGIN = "http://127.0.0.1:5173"
COLD_TITLE = "Wallet security fundamentals"
BITCOIN_TITLE = "Bitcoin: how transactions work"
OPENER = build_opener(ProxyHandler({}))


def require_free_port(port):
    # The development proxy has a fixed upstream; never test an existing server.
    with socket.socket() as listener:
        listener.bind(("127.0.0.1", port))


@contextmanager
def running(command, *, env=None, clean_exit=False):
    process = subprocess.Popen(command, cwd=FRONTEND, env=env)
    try:
        yield process
    finally:
        if process.poll() is None:
            process.terminate()
        try:
            code = process.wait(timeout=15)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait(timeout=3)
            raise RuntimeError("Server did not stop on SIGTERM")
        if clean_exit and code != 0:
            raise RuntimeError(f"API exited with code {code}")


def wait_http(process, url):
    deadline = time.monotonic() + 20
    while time.monotonic() < deadline:
        if process.poll() is not None:
            raise RuntimeError(f"Server exited before readiness: {url}")
        try:
            with OPENER.open(url, timeout=1) as response:
                if response.status == 200 and process.poll() is None:
                    return
        except (URLError, TimeoutError):
            pass
        time.sleep(0.1)
    raise RuntimeError(f"Server readiness timed out: {url}")


def check_superseded_request(page, first, bitcoin):
    # Hold exactly one real response at the browser fetch boundary. Ignore its
    # transport abort deliberately, so a late response can still reach the client.
    page.evaluate("""() => {
        const original = window.fetch;
        const held = window.__heldFeed = {};
        const gate = new Promise(resolve => { held.release = resolve; });
        window.fetch = async (input, init) => {
            if (input !== "/v1/recommendations") {
                return original.call(window, input, init);
            }
            window.fetch = original;
            held.signal = init.signal;
            const response = await original.call(window, input, {
                ...init, signal: undefined
            });
            held.title = (await response.clone().json()).items[0].title;
            held.ready = true;
            await gate;
            held.returned = true;
            return response;
        };
    }""")

    page.keyboard.press("Space")
    expect(bitcoin).to_be_checked()
    page.wait_for_function("window.__heldFeed.ready === true")
    assert page.evaluate("window.__heldFeed.title") == BITCOIN_TITLE
    assert page.evaluate("window.__heldFeed.signal.aborted") is False
    expect(page.get_by_role("status")).to_have_text("Loading recommendations...")

    # A newer cold-start request must finish while the personalized one is held.
    page.keyboard.press("Space")
    expect(bitcoin).not_to_be_checked()
    expect(first).to_have_text(COLD_TITLE)
    assert page.evaluate("window.__heldFeed.signal.aborted") is True
    assert page.evaluate("window.__heldFeed.returned !== true")

    # Release the real but obsolete response, then allow browser promise and
    # rendering work to run before checking the current feed.
    page.evaluate("window.__heldFeed.release()")
    page.wait_for_function("window.__heldFeed.returned === true")
    page.evaluate("""() => new Promise(resolve =>
        requestAnimationFrame(() => requestAnimationFrame(resolve)))""")
    expect(first).to_have_text(COLD_TITLE)
    expect(bitcoin).not_to_be_checked()
    expect(bitcoin).to_be_focused()
    expect(page.get_by_role("alert")).to_have_count(0)


def check_feed():
    with sync_playwright() as playwright:
        executable = os.environ.get("BROWSER_EXECUTABLE")
        launch_options = (
            {"executable_path": executable} if executable else {"channel": "chrome"}
        )
        with playwright.chromium.launch(headless=True, **launch_options) as browser:
            page = browser.new_page()
            page.set_default_timeout(8000)
            errors = []
            page.on("pageerror", lambda error: errors.append(str(error)))
            page.goto(UI_ORIGIN, wait_until="domcontentloaded", timeout=10000)
            ranked = page.get_by_role("list", name="Ranked recommendations")
            first = ranked.get_by_role("heading").first
            bitcoin = page.get_by_role("checkbox", name="bitcoin", exact=True)
            expect(first).to_have_text(COLD_TITLE, timeout=8000)
            expect(ranked.get_by_role("listitem")).to_have_count(4)
            expect(bitcoin).not_to_be_checked()

            # Native tab/space navigation must update the real API-backed feed.
            page.keyboard.press("Tab")
            expect(bitcoin).to_be_focused()
            page.keyboard.press("Space")
            expect(bitcoin).to_be_checked()
            expect(first).to_have_text(BITCOIN_TITLE, timeout=8000)
            expect(ranked.get_by_role("listitem").first).to_contain_text(
                "Score: 91.50 / 100"
            )
            expect(bitcoin).to_be_focused()

            page.keyboard.press("Space")
            expect(bitcoin).not_to_be_checked()
            expect(first).to_have_text(COLD_TITLE, timeout=8000)

            check_superseded_request(page, first, bitcoin)

            # Inject one synthetic failure at the browser boundary, then retry
            # through the unmodified Vite proxy and real Go API.
            page.route(
                "**/v1/recommendations",
                lambda route: route.fulfill(
                    status=503,
                    content_type="application/json",
                    body='{"error":"synthetic_test_failure"}',
                ),
                times=1,
            )
            page.keyboard.press("Space")
            expect(bitcoin).to_be_checked()
            expect(page.get_by_role("alert")).to_have_text(
                "Recommendations are temporarily unavailable.", timeout=8000
            )
            expect(page.get_by_text("synthetic_test_failure")).to_have_count(0)
            page.get_by_role("button", name="Retry", exact=True).click()
            expect(first).to_have_text(BITCOIN_TITLE, timeout=8000)
            expect(page.get_by_role("alert")).to_have_count(0)
            expect(bitcoin).to_be_checked()
            if errors:
                raise AssertionError(f"Unhandled browser errors: {errors}")


def main():
    binary = Path(os.environ["RECOMMENDATION_API_BINARY"])
    if not binary.is_absolute() or not binary.is_file():
        raise ValueError("RECOMMENDATION_API_BINARY must point to a compiled API")
    require_free_port(8080)
    require_free_port(5173)
    with running(
        [str(binary)],
        env={"HTTP_ADDR": "127.0.0.1:8080", "STORAGE_MODE": "memory", "SYNTHETIC_EVENTS": "0"},
        clean_exit=True,
    ) as api:
        wait_http(api, API_ORIGIN + "/healthz")
        with running(
            ["node", "node_modules/vite/bin/vite.js", "--port", "5173"]
        ) as vite:
            wait_http(vite, UI_ORIGIN)
            check_feed()
    print("Browser smoke passed: cold start, keyboard selection, score, supersession, and retry")


if __name__ == "__main__":
    main()
