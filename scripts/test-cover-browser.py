"""Drive an isolated local app; all lookup, assistant and generation calls are mocked.
Run with a test-only app on port 18089 and Playwright installed in a separate venv.
Screenshots go to /tmp/mm3-cover-browser. Never point this at production.
"""
import json
import os
from pathlib import Path
from urllib.parse import parse_qs, urlparse

from playwright.sync_api import expect, sync_playwright


def shot(page, path):
    try:
        page.screenshot(path=str(path), full_page=True, animations='disabled', caret='hide', timeout=30000)
    except Exception as error:
        print('screenshot skipped:', path.name, type(error).__name__, flush=True)

BASE = os.environ.get('MM3_SMOKE_URL', 'http://127.0.0.1:18089')
assert urlparse(BASE).hostname in {'127.0.0.1', 'localhost'}, 'Use an isolated loopback app only'
OUT = Path('/tmp/mm3-cover-browser')
OUT.mkdir(exist_ok=True)
REFERENCE = '[Verse]\nThe original first phrase\nAnother original line'
PROPOSAL = '[Verse]\nA new beginning calls\nI leave the past behind'

with sync_playwright() as p:
    # Low-memory flags: the shared test host has little free RAM.
    browser = p.chromium.launch(args=['--no-sandbox', '--disable-gpu', '--disable-dev-shm-usage', '--renderer-process-limit=1', '--single-process', '--no-zygote', '--js-flags=--max-old-space-size=256'])
    sizes = [('desktop', 1280, 900, 'dark'), ('phone', 390, 844, 'light')]
    only = os.environ.get('MM3_VIEWPORT')
    for name, width, height, theme in [v for v in sizes if not only or v[0] == only]:
        context = browser.new_context(viewport={'width': width, 'height': height}, color_scheme=theme)
        # The sandbox cannot reach Google Fonts; a hanging stylesheet blocks load.
        context.route('https://fonts.googleapis.com/**', lambda route: route.abort())
        context.route('https://fonts.gstatic.com/**', lambda route: route.abort())
        page = context.new_page()
        page.set_default_timeout(45000)
        errors = []
        page.on('pageerror', lambda error: errors.append(str(error)))
        fits, jobs = [], []

        def lookup(route):
            route.fulfill(json={'candidates': [{'title': 'Reference song', 'artist': 'Fixture artist', 'lyrics': REFERENCE, 'instrumental': False}], 'autoSelect': -1, 'warnings': []})

        def assistant(route):
            fields = parse_qs(route.request.post_data or '', keep_blank_values=True)
            fits.append(fields)
            route.fulfill(json={'input': PROPOSAL, 'instructions': 'English, piano', 'notes': ['Shortened the first phrase.']})

        def generate(route):
            jobs.append(route.request.post_data or '')
            route.fulfill(content_type='text/html', body='<p>Fixture cover queued</p>')

        page.route('**/lyrics/lookup', lookup)
        page.route('**/assistant', assistant)
        page.route('**/jobs', generate)
        try:
            print(name + ': opening app', flush=True)
            page.goto(BASE + '/login', wait_until='domcontentloaded')
            page.locator('#username').fill('smoke')
            page.locator('#password').fill('fixture-only-password')
            page.locator('#login-form [type=submit]').click()
            page.wait_for_url(BASE + '/', timeout=30000, wait_until='domcontentloaded')
            expect(page.get_by_label('Model', exact=True)).to_be_visible()
            # The test host lacks fpcalc, so the server reports lookup as off;
            # the lookup route itself is mocked above.
            page.evaluate("Alpine.$data(document.querySelector('.shell')).lookupAvailable = true")
            page.get_by_label('Model', exact=True).select_option('yue2')
            page.get_by_label('Cover a recording', exact=True).check()
            upload = page.get_by_label('Reference recording', exact=True)
            expect(upload).to_be_visible()
            expect(page.locator('.assistant-panel')).to_be_hidden()
            print(name + ': cover workspace visible', flush=True)
            upload.set_input_files({'name': 'reference.wav', 'mimeType': 'audio/wav', 'buffer': b'RIFF-fixture-only'})
            shot(page, OUT / (name + '-start.png'))
            page.get_by_role('button', name='Find original lyrics', exact=True).click()
            expect(page.get_by_label('Is this your song?', exact=True)).to_be_visible()
            page.get_by_role('button', name='Use this song', exact=True).click()
            expect(page.get_by_label('Original words', exact=True)).to_be_hidden()
            page.get_by_label('What should the new lyrics be about?', exact=True).fill('Starting over after a long winter')
            page.locator('#input').fill('An earlier draft to protect')
            page.get_by_role('button', name='Draft lyrics', exact=True).click()
            expect(page.get_by_label('Proposed lyrics', exact=True)).to_have_value(PROPOSAL)
            assert fits[-1]['lyrics'] == [''], 'A new draft must not become a rewrite of old lyrics'
            assert page.locator('#input').input_value() == 'An earlier draft to protect'
            shot(page, OUT / (name + '-proposal.png'))
            page.get_by_role('button', name='Keep mine', exact=True).click()
            expect(page.locator('#input')).to_have_value('An earlier draft to protect')
            page.get_by_label('Use my lyrics', exact=True).check()
            page.get_by_role('button', name='Adjust phrasing', exact=True).click()
            expect(page.get_by_label('Proposed lyrics', exact=True)).to_be_visible()
            assert fits[-1]['lyrics'] == ['An earlier draft to protect'] and fits[-1]['idea'] == ['']
            page.get_by_role('button', name='Use draft', exact=True).click()
            expect(page.locator('#input')).to_have_value(PROPOSAL)
            page.get_by_label('Keep original', exact=True).check()
            page.get_by_role('button', name='Use original lyrics', exact=True).click()
            expect(page.locator('#input')).to_have_value(REFERENCE)
            page.get_by_label('Use my lyrics', exact=True).check()
            page.locator('#input').fill(PROPOSAL)
            page.locator('#instructions').fill('English, piano, warm vocals')
            shot(page, OUT / (name + '-ready.png'))
            # The shared top bar overflows at phone width in every mode; check this form only.
            wide = page.evaluate("[...document.querySelectorAll('#gen *')].filter(e => e.getBoundingClientRect().right > innerWidth + 1 && e.offsetParent).slice(0, 5).map(e => e.tagName + '#' + e.id + ' ' + Math.round(e.getBoundingClientRect().right))")
            assert not wide, 'Form overflows the viewport: ' + repr(wide)
            page.get_by_role('button', name='Generate cover', exact=True).click()
            expect(page.get_by_text('Fixture cover queued', exact=True)).to_be_visible()
            assert len(jobs) == 1 and 'reference_lyrics' not in jobs[0] and 'reference_confirmed' not in jobs[0]
            page.get_by_label('New song', exact=True).check()
            expect(page.get_by_role('button', name='Draft lyrics', exact=True)).to_be_hidden()
            assert not errors, errors
            print(name + ': passed lookup, single confirmation, draft/rewrite separation, keep/apply, original words, generation and new-song isolation')
        except Exception as error:
            print('Browser failure:', str(error), flush=True)
            print('Browser errors:', json.dumps(errors), flush=True)
            try:
                page.screenshot(path=str(OUT / (name + '-failure.png')), full_page=True, timeout=5000)
            except Exception:
                pass
            raise
        finally:
            context.close()
    browser.close()
print('Screenshots:', OUT)
