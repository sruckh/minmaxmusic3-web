"""Run against the isolated loopback fixture used by test-cover-browser.py.
No request for inference leaves the browser. Never use a deployed server.
"""

import os
from urllib.parse import urlparse

from playwright.sync_api import Browser, Route, expect, sync_playwright

BASE = os.environ.get("MM3_SMOKE_URL", "http://127.0.0.1:18089")
assert urlparse(BASE).hostname in {"127.0.0.1", "localhost"}
ABC = "X:1\nM:4/4\nK:C\nC D E F |"


def check_flash(browser: Browser, width: int) -> None:
    page = browser.new_page(
        viewport={"width": width, "height": 900},
        color_scheme="dark" if width > 500 else "light",
    )
    page.set_default_timeout(8000)
    errors, jobs = [], []
    page.on("pageerror", lambda error: errors.append(str(error)))
    page.route("https://fonts.gstatic.com/**", lambda route: route.abort())
    page.route("https://fonts.googleapis.com/**", lambda route: route.abort())
    page.route("**/flash/active", lambda route: route.fulfill(json=[]))
    page.route(
        "**/flash/score",
        lambda route: route.fulfill(json={"abc": ABC, "trimmed": True}),
    )

    def generate(route: Route) -> None:
        jobs.append(route.request.post_data_buffer or b"")
        route.fulfill(content_type="text/html", body="<p>Fixture take queued</p>")

    page.route("**/jobs", generate)
    page.goto(BASE + "/login", wait_until="domcontentloaded")
    page.locator("#username").fill("smoke")
    page.locator("#password").fill("fixture-only-password")
    page.locator("#login-form [type=submit]").click()
    page.wait_for_url(BASE + "/", wait_until="domcontentloaded")
    page.locator("#engine").select_option("ace_music_v1_flash")
    mode = page.locator("#ace-mode")
    mode.select_option("score/render")
    page.locator("#ace-abc").fill(ABC + " G")
    page.get_by_text("Validate score", exact=True).click()
    expect(page.locator("#ace-proposed")).to_have_value(ABC)
    expect(page.locator("#ace-abc")).to_have_value(ABC + " G")
    page.get_by_text("Use this score", exact=True).click()
    page.locator("#input").fill("Hidden lyric draft")
    page.locator("#instructions").fill("Warm piano")
    page.locator("#seed").fill("0")
    page.locator(".ace-controls [name=instrumental]").check()
    page.get_by_text("Advanced settings", exact=True).click()
    page.get_by_text("Music sampling", exact=True).click()
    page.locator("[name=music_window]").fill("0")
    page.locator("#generate").click()
    expect(page.locator("#job")).to_contain_text("Fixture take queued")
    assert (
        len(jobs) == 1
        and b'name="submission"' in jobs[0]
        and b"score/render" in jobs[0]
        and b"Hidden lyric draft" not in jobs[0]
    )
    assert b'name="music_window"' in jobs[0] and b'name="abc"' in jobs[0]
    page.locator(".ace-controls [name=instrumental]").uncheck()
    expect(page.locator("#input")).to_have_value("Hidden lyric draft")
    mode.select_option("cover")
    expect(page.locator("#generate-strength")).to_be_hidden()
    expect(page.get_by_text("Transcribe recording instead")).to_be_hidden()
    page.locator("#input").fill("")
    page.locator("#source-upload").set_input_files(
        {"name": "demo.wav", "mimeType": "audio/wav", "buffer": b"fixture"}
    )
    expect(page.locator("#generate")).to_be_disabled()
    page.locator(".ace-controls [name=instrumental]").check()
    expect(page.locator("#generate")).to_be_enabled()
    mode.select_option("score/transcribe")
    page.locator("#instructions").evaluate(
        '(el) => {el.value="";el.dispatchEvent(new Event("input"))}'
    )
    page.locator("#source-upload").set_input_files(
        {"name": "demo.wav", "mimeType": "audio/wav", "buffer": b"fixture"}
    )
    expect(page.locator("#generate")).to_be_enabled()
    mode.select_option("variations")
    expect(page.locator("[name=count]")).to_be_visible()
    assert page.locator("#gen").evaluate("el => el.scrollWidth <= el.clientWidth + 1")
    page.locator("#engine").select_option("minimax")
    expect(mode).to_have_count(0)
    page.route("**/flash/active", lambda route: route.fulfill(json=["demo"]))
    state: dict[str, object] = {
        "id": "demo",
        "state": "running",
        "count": 1,
        "preview": True,
        "live": {
            "Take": "demo",
            "Stage": "Rendering",
            "Controllable": True,
            "ABC": ABC,
        },
    }

    def monitor(route: Route) -> None:
        if route.request.method == "POST":
            assert "action=pause" in (route.request.post_data or "")
            state.update(state="paused", abc=ABC, live=None)
            return route.fulfill(status=202, body="")
        if "listen=1" in route.request.url:
            state["audio"] = [{"Start": 24000, "PCM": "AAAAAAAAAAA="}]
        route.fulfill(json=state)

    page.route("**/flash/jobs/demo*", monitor)
    page.goto(BASE + "/history", wait_until="domcontentloaded")
    page.get_by_text("Listen live", exact=True).click()
    expect(page.get_by_text("Joined mid-take.", exact=False)).to_be_visible()
    page.get_by_text("Pause", exact=True).click()
    expect(page.get_by_text("Resume", exact=True)).to_be_visible()
    page.get_by_text("Regenerate ending", exact=True).click()
    page.locator("[name=seconds]").fill("2")
    page.get_by_text("Create retake", exact=True).click()
    expect(page.locator(".retake-result")).to_contain_text("Fixture take queued")
    assert not errors, errors
    print(
        width,
        "Flash controls, score editing, engine switch, live audio, pause and retake passed",
    )
    page.context.close()


with sync_playwright() as p:
    browser = p.chromium.launch(
        args=["--disable-dev-shm-usage", "--disable-gpu", "--no-sandbox"]
    )
    for width in (1280, 390):
        check_flash(browser, width)
    browser.close()
