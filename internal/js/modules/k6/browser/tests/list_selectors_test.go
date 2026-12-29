// practically none of this work on windows
//go:build !windows

package tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/grafana/sobek"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPageListSelectors(t *testing.T) {
	t.Parallel()

	tb := newTestBrowser(t, withFileServer())
	tb.vu.ActivateVU()
	tb.vu.StartIteration(t)

	// For each entry, resolve both the raw selector and the locator code, and
	// record the data-check marker of the element they find.
	got := tb.vu.RunPromise(t, `
		const page = await browser.newPage();
		await page.goto('%s');

		const resolve = async (loc) => {
			const count = await loc.count();
			return { count, check: count ? await loc.first().getAttribute('data-check') : '' };
		};
		const result = {};
		for (const kind of ['interactive', 'content', 'all', 'text']) {
			result[kind] = [];
			for (const e of await page.listSelectors({ kind })) {
				const viaSelector = await resolve(page.locator(e.selector));
				const viaLocator = await resolve(new Function('page', 'return ' + e.locator)(page));
				result[kind].push({ ...e, keys: Object.keys(e), viaSelector, viaLocator });
			}
		}
		result.defaultKind = (await page.listSelectors()).map((e) => e.selector);
		result.inTotal = (await page.getByTestId('cart-total').listSelectors({ kind: 'text' })).map((e) => e.text);
		try {
			await page.listSelectors({ kind: 'nope' });
		} catch (e) {
			result.badKindError = String(e);
		}
		return JSON.stringify(result);
	`, tb.staticURL("list_selectors.html"))
	require.Equal(t, sobek.PromiseStateFulfilled, got.State(), "%v", got.Result())

	type resolved struct {
		Count int    `json:"count"`
		Check string `json:"check"`
	}
	type entry struct {
		Kind        string   `json:"kind"`
		Role        string   `json:"role"`
		Name        string   `json:"name"`
		Text        string   `json:"text"`
		Checked     any      `json:"checked"`
		Placeholder string   `json:"placeholder"`
		Locator     string   `json:"locator"`
		Selector    string   `json:"selector"`
		Keys        []string `json:"keys"`
		ViaSelector resolved `json:"viaSelector"`
		ViaLocator  resolved `json:"viaLocator"`
	}
	var result struct {
		Interactive  []entry  `json:"interactive"`
		Content      []entry  `json:"content"`
		All          []entry  `json:"all"`
		TextKind     []entry  `json:"text"`
		InTotal      []string `json:"inTotal"`
		DefaultKind  []string `json:"defaultKind"`
		BadKindError string   `json:"badKindError"`
	}
	require.NoError(t, json.Unmarshal([]byte(got.Result().String()), &result))

	marks := func(entries []entry) []string {
		var marks []string
		for _, e := range entries {
			assert.Equal(t, 1, e.ViaSelector.Count, "selector %s", e.Selector)
			assert.Equal(t, e.ViaSelector, e.ViaLocator, "locator %s", e.Locator)
			// The fields are always in the same order, without the optional
			// ones that don't apply.
			keys := []string{"kind", "role", "name"}
			if e.Text != "" {
				keys = append(keys, "text")
			}
			if e.Checked != nil {
				keys = append(keys, "checked")
			}
			if e.Placeholder != "" {
				keys = append(keys, "placeholder")
			}
			keys = append(keys, "locator", "selector")
			assert.Equal(t, keys, e.Keys, "fields of %s", e.Selector)
			marks = append(marks, e.ViaSelector.Check)
		}
		return marks
	}
	// A label with its own pointer cursor isn't listed, only its control.
	interactive := []string{
		"email", "search", "remember", "subscribe", "select-all", "size", "notes", "dark-mode", "coupon", "newsletter",
		"sign-in", "help", "add-margherita", "add-pepperoni",
		"apostrophe", "quotes", "chevrons", "backslash", "percent", "tab", "promo", "editor",
	}
	content := []string{"heading", "paragraph", "terms", "logo", "unlinked-label", "cart-total", "status", "margherita", "pepperoni", "cell"}
	assert.Equal(t, interactive, marks(result.Interactive))
	assert.Equal(t, content, marks(result.Content))
	assert.Equal(t, []string{
		"heading", "paragraph", "terms", "logo", "email", "search", "remember", "subscribe", "select-all",
		"size", "notes", "dark-mode", "unlinked-label", "coupon", "newsletter", "sign-in", "help", "cart-total", "status",
		"margherita", "add-margherita", "pepperoni", "add-pepperoni", "apostrophe", "quotes", "chevrons", "backslash",
		"percent", "tab", "promo", "editor", "cell",
	}, marks(result.All))

	byCheck := make(map[string]entry)
	for _, e := range result.All {
		byCheck[e.ViaSelector.Check] = e
	}
	for _, check := range content {
		assert.Equal(t, "content", byCheck[check].Kind, check)
	}
	for _, check := range interactive {
		assert.Equal(t, "interactive", byCheck[check].Kind, check)
	}

	signIn := byCheck["sign-in"]
	assert.Equal(t, "button", signIn.Role)
	assert.Equal(t, "Sign in", signIn.Name)
	assert.Equal(t, "page.getByRole('button', { name: 'Sign in' })", signIn.Locator)
	assert.Equal(t, `internal:role=button[name="Sign in"i]`, signIn.Selector)
	assert.Nil(t, signIn.Checked)
	assert.Empty(t, signIn.Text, "an entry with a name has no text")
	assert.Equal(t, "page.getByRole('link', { name: 'Help' })", byCheck["help"].Locator)
	assert.Equal(t, "page.getByRole('textbox', { name: 'Email' })", byCheck["email"].Locator)
	// A placeholder hints at the value or its format, beyond what the name says.
	assert.Equal(t, "name@example.com", byCheck["email"].Placeholder)
	assert.Equal(t, "Search", byCheck["search"].Placeholder)
	assert.Empty(t, byCheck["sign-in"].Placeholder)
	assert.Equal(t, "page.getByRole('heading', { name: 'Pizza shop' })", byCheck["heading"].Locator)
	assert.Equal(t, "page.getByTestId('cart-total')", byCheck["cart-total"].Locator)

	assert.Equal(t, false, byCheck["remember"].Checked)
	assert.Equal(t, true, byCheck["subscribe"].Checked)
	assert.Equal(t, "mixed", byCheck["select-all"].Checked)
	assert.Equal(t, "Remember me", byCheck["remember"].Name)

	assert.Empty(t, byCheck["promo"].Role)
	assert.Empty(t, byCheck["promo"].Name)

	// Names that need escaping in selectors and in locator code. The loop
	// above checks that both find the element.
	for check, name := range map[string]string{
		"apostrophe": "Don't stop",
		"quotes":     `Say "hi"`,
		"chevrons":   "a >> b",
		"backslash":  `back\slash`,
		"percent":    "50% off (today)",
		"tab":        "tab and spaces",
	} {
		assert.Equal(t, name, byCheck[check].Name, check)
	}

	// Entries with no accessible name have their visible text, cut to 200 characters.
	assert.Equal(t, "Free delivery", byCheck["paragraph"].Text)
	assert.Equal(t, "Deal of the day", byCheck["promo"].Text)
	assert.Equal(t, "Margherita Add", byCheck["margherita"].Text)
	terms := byCheck["terms"].Text
	assert.True(t, strings.HasPrefix(terms, "Delivery is free for every order over twenty pounds"), terms)
	assert.True(t, strings.HasSuffix(terms, "…"), terms)
	assert.LessOrEqual(t, utf8.RuneCountInString(terms), 201, terms)

	// A label that isn't linked to a control is the only place its text shows up.
	assert.Equal(t, "Coupon (hint: PIZZA)", byCheck["unlinked-label"].Text)
	assert.Equal(t, "page.locator('#coupon')", byCheck["coupon"].Locator)

	// A label whose control is hidden, such as a custom-styled checkbox, is what users click.
	assert.Equal(t, "Send me the newsletter", byCheck["newsletter"].Text)
	assert.Equal(t, "page.getByText('Send me the newsletter')", byCheck["newsletter"].Locator)

	// Plain text that no listed element contains, such as a toast; not punctuation,
	// linked labels or text inside listed elements. "all" doesn't include it.
	assert.Equal(t, []string{"toast", "age", "source", "no-pointer", "focusable"}, marks(result.TextKind))
	for _, e := range result.TextKind {
		assert.Equal(t, "text", e.Kind, e.ViaSelector.Check)
	}
	assert.Equal(t, "Saved 3 items to your basket", result.TextKind[0].Text)
	assert.Equal(t, []string{"£12.50"}, result.InTotal, "inside a listed element, its own text is listed")

	var interactiveSelectors []string
	for _, e := range result.Interactive {
		interactiveSelectors = append(interactiveSelectors, e.Selector)
	}
	assert.Equal(t, interactiveSelectors, result.DefaultKind, "the default kind is interactive")
	assert.Contains(t, result.BadKindError, "kind")
}

// Listing items that share a name mustn't re-run the same queries for every
// item: the DOM queries should grow in step with the number of items.
func TestPageListSelectorsRepeatedNames(t *testing.T) {
	t.Parallel()

	tb := newTestBrowser(t)
	tb.vu.ActivateVU()
	tb.vu.StartIteration(t)

	got := tb.vu.RunPromise(t, `
		// Counts the DOM queries that listing n items takes, each with an
		// "Add" button. A new context each time, so that counters don't stack.
		const list = async (n) => {
			const context = await browser.newContext();
			const page = await context.newPage();
			let items = '';
			for (let i = 0; i < n; i++) {
				items += '<li><span>Item ' + i + '</span><button>Add</button></li>';
			}
			await page.setContent('<ul>' + items + '</ul>');
			await page.evaluate(() => {
				window.queries = 0;
				for (const proto of [Element.prototype, Document.prototype, DocumentFragment.prototype]) {
					const querySelectorAll = proto.querySelectorAll;
					proto.querySelectorAll = function (...args) {
						window.queries++;
						return querySelectorAll.apply(this, args);
					};
				}
			});
			const entries = await page.listSelectors();
			const queries = await page.evaluate(() => window.queries);
			await context.close();
			return { entries: entries.length, queries };
		};
		return JSON.stringify([await list(20), await list(80)]);
	`)
	require.Equal(t, sobek.PromiseStateFulfilled, got.State(), "%v", got.Result())

	var result []struct {
		Entries int `json:"entries"`
		Queries int `json:"queries"`
	}
	require.NoError(t, json.Unmarshal([]byte(got.Result().String()), &result))

	small, big := result[0], result[1]
	assert.Equal(t, 20, small.Entries)
	assert.Equal(t, 80, big.Entries)
	require.Positive(t, small.Queries, "the listing should query the page")
	// Four times the items: about four times the queries. Re-running the
	// queries for each item took about ten times as many.
	assert.LessOrEqual(t, big.Queries, 5*small.Queries,
		"four times the items took %d queries instead of %d", big.Queries, small.Queries)
}

func TestListSelectorsFrames(t *testing.T) {
	t.Parallel()

	tb := newTestBrowser(t, withFileServer())
	tb.vu.ActivateVU()
	tb.vu.StartIteration(t)

	got := tb.vu.RunPromise(t, `
		const page = await browser.newPage();
		await page.goto('%s');
		await page.frameLocator('iframe[title="Payment"]').frameLocator('iframe[title="Nested"]').getByRole('button').waitFor();

		const resolve = async (loc) => {
			const count = await loc.count();
			return { count, check: count ? await loc.first().getAttribute('data-check') : '' };
		};
		const withResolved = async (entries) => {
			const out = [];
			for (const e of entries) {
				const viaSelector = await resolve(page.locator(e.selector));
				const viaLocator = await resolve(new Function('page', 'return ' + e.locator)(page));
				out.push({ ...e, viaSelector, viaLocator });
			}
			return out;
		};

		const result = {};
		result.page = await withResolved(await page.listSelectors());
		const payment = page.frames().find((f) => f.name() === '__privateFrame5');
		result.payment = await withResolved(await payment.listSelectors());
		result.paymentURL = payment.url();
		const hidden = page.frames().find((f) => f.name() === 'hidden');
		result.hidden = await hidden.listSelectors();
		await page.evaluate(() => document.querySelector('iframe[name="hidden"]').remove());
		try {
			await hidden.listSelectors();
		} catch (e) {
			result.detachedError = String(e);
		}
		return JSON.stringify(result);
	`, tb.staticURL("list_selectors_frames.html"))
	require.Equal(t, sobek.PromiseStateFulfilled, got.State(), "%v", got.Result())

	type resolved struct {
		Count int    `json:"count"`
		Check string `json:"check"`
	}
	type entry struct {
		Locator     string   `json:"locator"`
		Selector    string   `json:"selector"`
		ViaSelector resolved `json:"viaSelector"`
		ViaLocator  resolved `json:"viaLocator"`
	}
	var result struct {
		Page          []entry `json:"page"`
		Payment       []entry `json:"payment"`
		PaymentURL    string  `json:"paymentURL"`
		Hidden        []any   `json:"hidden"`
		DetachedError string  `json:"detachedError"`
	}
	require.NoError(t, json.Unmarshal([]byte(got.Result().String()), &result))

	marks := func(entries []entry) []string {
		var marks []string
		for _, e := range entries {
			assert.Equal(t, 1, e.ViaSelector.Count, "selector %s", e.Selector)
			assert.Equal(t, e.ViaSelector, e.ViaLocator, "locator %s", e.Locator)
			marks = append(marks, e.ViaSelector.Check)
		}
		return marks
	}
	// A frame's entries go where its iframe is, and the hidden iframe is skipped.
	require.Equal(t, []string{"before", "card", "pay", "after"}, marks(result.Page))

	// The iframe is found by its title, not by its generated-looking name.
	card, pay := result.Page[1], result.Page[2]
	assert.Equal(t, `page.frameLocator('iframe[title="Payment"]').getByRole('textbox', { name: 'Card number' })`, card.Locator)
	assert.Equal(t, `iframe[title="Payment"] >> internal:control=enter-frame >> internal:role=textbox[name="Card number"i]`, card.Selector)
	assert.Equal(t,
		`page.frameLocator('iframe[title="Payment"]').frameLocator('iframe[title="Nested"]').getByRole('button', { name: 'Pay' })`,
		pay.Locator)
	assert.Equal(t,
		`iframe[title="Payment"] >> internal:control=enter-frame >> iframe[title="Nested"] >> internal:control=enter-frame >> internal:role=button[name="Pay"i]`,
		pay.Selector)

	assert.Contains(t, result.PaymentURL, "localhost", "the payment frame should come from another site")

	// frame.listSelectors() lists that frame, with locators starting from the page.
	assert.Equal(t, []string{"card", "pay"}, marks(result.Payment))
	assert.Equal(t, []entry{card, pay}, result.Payment)

	assert.Empty(t, result.Hidden, "elements in a hidden iframe aren't visible")
	assert.NotEmpty(t, result.DetachedError, "listing a detached frame should fail")
}

func TestLocatorListSelectors(t *testing.T) {
	t.Parallel()

	tb := newTestBrowser(t, withFileServer())
	tb.vu.ActivateVU()
	tb.vu.StartIteration(t)

	got := tb.vu.RunPromise(t, `
		const page = await browser.newPage();
		await page.goto('%s');
		await page.frameLocator('iframe[title="Promo"]').getByRole('link').waitFor();

		const resolve = async (loc) => {
			const count = await loc.count();
			return { count, check: count ? await loc.first().getAttribute('data-check') : '' };
		};
		const withResolved = async (entries) => {
			const out = [];
			for (const e of entries) {
				const viaSelector = await resolve(page.locator(e.selector));
				const viaLocator = await resolve(new Function('page', 'return ' + e.locator)(page));
				out.push({ ...e, viaSelector, viaLocator });
			}
			return out;
		};

		const result = {};
		result.dialog = await withResolved(await page.getByRole('dialog').listSelectors());
		result.iframe = await withResolved(await page.locator('iframe[title="Promo"]').listSelectors());
		result.inFrameLocator = await withResolved(await page.frameLocator('iframe[title="Promo"]').locator('body').listSelectors());
		const promo = page.frames().find((f) => f.url() === 'about:srcdoc');
		result.inFrame = await withResolved(await promo.locator('body').listSelectors());
		page.setDefaultTimeout(500);
		for (const [key, selector] of [['strictError', 'section'], ['missingError', '#missing']]) {
			try {
				await page.locator(selector).listSelectors();
			} catch (e) {
				result[key] = String(e);
			}
		}
		return JSON.stringify(result);
	`, tb.staticURL("list_selectors_scoped.html"))
	require.Equal(t, sobek.PromiseStateFulfilled, got.State(), "%v", got.Result())

	type resolved struct {
		Count int    `json:"count"`
		Check string `json:"check"`
	}
	type entry struct {
		Locator     string   `json:"locator"`
		Selector    string   `json:"selector"`
		ViaSelector resolved `json:"viaSelector"`
		ViaLocator  resolved `json:"viaLocator"`
	}
	var result struct {
		Dialog         []entry `json:"dialog"`
		Iframe         []entry `json:"iframe"`
		InFrameLocator []entry `json:"inFrameLocator"`
		InFrame        []entry `json:"inFrame"`
		StrictError    string  `json:"strictError"`
		MissingError   string  `json:"missingError"`
	}
	require.NoError(t, json.Unmarshal([]byte(got.Result().String()), &result))

	marks := func(entries []entry) []string {
		var marks []string
		for _, e := range entries {
			assert.Equal(t, 1, e.ViaSelector.Count, "selector %s", e.Selector)
			assert.Equal(t, e.ViaSelector, e.ViaLocator, "locator %s", e.Locator)
			marks = append(marks, e.ViaSelector.Check)
		}
		return marks
	}

	// Only what's inside the dialog, with the dialog's own locator in front.
	require.Equal(t, []string{"close", "checkout", "promo"}, marks(result.Dialog))
	assert.Equal(t, "page.getByRole('dialog').getByRole('button', { name: 'Close' })", result.Dialog[0].Locator)
	assert.Equal(t, `internal:role=dialog >> internal:role=button[name="Close"i]`, result.Dialog[0].Selector)
	assert.Equal(t,
		`page.getByRole('dialog').frameLocator('iframe[title="Promo"]').getByRole('link', { name: 'Promo' })`,
		result.Dialog[2].Locator)

	// A locator that points at an iframe lists the iframe's content.
	require.Equal(t, []string{"promo"}, marks(result.Iframe))
	assert.Equal(t, `page.frameLocator('iframe[title="Promo"]').getByRole('link', { name: 'Promo' })`, result.Iframe[0].Locator)

	// Inside a frame locator, and from a child frame, entries start from the page.
	require.Equal(t, []string{"promo"}, marks(result.InFrameLocator))
	assert.Equal(t,
		`page.frameLocator('iframe[title="Promo"]').locator('body').getByRole('link', { name: 'Promo' })`,
		result.InFrameLocator[0].Locator)
	assert.Equal(t,
		`iframe[title="Promo"] >> internal:control=enter-frame >> body >> internal:role=link[name="Promo"i]`,
		result.InFrameLocator[0].Selector)
	assert.Equal(t, result.InFrameLocator, result.InFrame)

	assert.Contains(t, result.StrictError, "strict")
	assert.NotEmpty(t, result.MissingError, "a locator that matches nothing should fail")
}

func TestListSelectorsWaitForStable(t *testing.T) {
	t.Parallel()

	tb := newTestBrowser(t, withHTTPServer())
	serve := func(path, body string) {
		tb.withHandler(path, func(w http.ResponseWriter, _ *http.Request) {
			_, err := fmt.Fprint(w, body)
			require.NoError(t, err)
		})
	}
	// The status changes every 100 ms for 1.5 s, then a button appears.
	serve("/ticking", `<!DOCTYPE html><p id="status">Loading</p><script>
		let n = 0;
		const tick = setInterval(() => {
			document.getElementById('status').textContent = 'Loading ' + ++n;
			if (n === 15) {
				clearInterval(tick);
				document.body.insertAdjacentHTML('beforeend', '<button>Ticked</button>');
			}
		}, 100);
	</script>`)
	// Nothing changes while a slow request is in flight, then a button appears.
	serve("/fetching", `<!DOCTYPE html><p>Loading</p><script>
		fetch('/slow').then(() => document.body.insertAdjacentHTML('beforeend', '<button>Fetched</button>'));
	</script>`)
	tb.withHandler("/slow", func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(time.Second)
		_, err := fmt.Fprint(w, "ok")
		require.NoError(t, err)
	})
	// Like a game revealing tiles, an ARIA name keeps changing for a while, and a
	// spinner keeps changing its style for ever.
	serve("/revealing", `<!DOCTYPE html><body><div role="img" aria-label="Tile, hidden" id="tile">A</div>
		<div id="spinner">*</div><script>
		let n = 0;
		const reveal = setInterval(() => {
			n++;
			document.getElementById('tile').setAttribute('aria-label', n < 12 ? 'Tile, flipping ' + n : 'Tile, revealed');
			if (n === 12) clearInterval(reveal);
		}, 100);
		let deg = 0;
		setInterval(() => { document.getElementById('spinner').style.transform = 'rotate(' + (deg += 10) + 'deg)'; }, 50);
	</script></body>`)
	// Like some shops, the page reloads itself just after it loads.
	serve("/reloading", `<!DOCTYPE html><body><script>
		if (sessionStorage.getItem('reloaded')) {
			document.body.insertAdjacentHTML('beforeend', '<button>Reloaded</button>');
		} else {
			sessionStorage.setItem('reloaded', '1');
			setTimeout(() => location.reload(), 300);
		}
	</script></body>`)
	tb.vu.ActivateVU()
	tb.vu.StartIteration(t)

	got := tb.vu.RunPromise(t, `
		const page = await browser.newPage();
		const names = async (list) => (await list).map((e) => e.name);
		const result = {};
		for (const [path, url] of [['ticking', '%s'], ['fetching', '%s']]) {
			await page.goto(url);
			result[path] = {
				now: await names(page.listSelectors()),
				stable: await names(page.listSelectors({ waitForStable: true })),
			};
		}
		const started = Date.now();
		result.inLocator = await names(page.locator('body').listSelectors({ waitForStable: true }));
		result.quietMs = Date.now() - started;
		await page.goto('%s');
		result.reloaded = await names(page.listSelectors({ waitForStable: true }));
		await page.goto('%s');
		const revealStarted = Date.now();
		result.revealed = await names(page.listSelectors({ kind: 'content', waitForStable: true }));
		result.revealMs = Date.now() - revealStarted;
		return JSON.stringify(result);
	`, tb.url("/ticking"), tb.url("/fetching"), tb.url("/reloading"), tb.url("/revealing"))
	require.Equal(t, sobek.PromiseStateFulfilled, got.State(), "%v", got.Result())

	var result struct {
		Ticking   struct{ Now, Stable []string } `json:"ticking"`
		Fetching  struct{ Now, Stable []string } `json:"fetching"`
		InLocator []string                       `json:"inLocator"`
		QuietMs   int                            `json:"quietMs"`
		Reloaded  []string                       `json:"reloaded"`
		Revealed  []string                       `json:"revealed"`
		RevealMs  int                            `json:"revealMs"`
	}
	require.NoError(t, json.Unmarshal([]byte(got.Result().String()), &result))

	assert.NotContains(t, result.Ticking.Now, "Ticked", "without waiting, the listing comes before the button")
	assert.Contains(t, result.Ticking.Stable, "Ticked", "waits while the DOM keeps changing")
	assert.NotContains(t, result.Fetching.Now, "Fetched")
	assert.Contains(t, result.Fetching.Stable, "Fetched", "waits while a request is in flight")
	assert.Equal(t, []string{"Fetched"}, result.InLocator, "locator.listSelectors waits too")
	assert.Less(t, result.QuietMs, 2000, "on a quiet page, the wait ends well before its 5 s limit")
	assert.Equal(t, []string{"Reloaded"}, result.Reloaded, "follows the page to its new document when it navigates")
	assert.Equal(t, []string{"Tile, revealed"}, result.Revealed, "waits while an ARIA name keeps changing")
	assert.Less(t, result.RevealMs, 3000, "style changes don't keep the page busy")
}

// waitForStable watches the DOM only while it waits, so that listing a
// container again and again doesn't pile up observers and keep detached
// containers alive.
func TestListSelectorsWaitForStableStopsWatching(t *testing.T) {
	t.Parallel()

	tb := newTestBrowser(t)
	tb.vu.ActivateVU()
	tb.vu.StartIteration(t)

	got := tb.vu.RunPromise(t, `
		const page = await browser.newPage();
		await page.setContent('<div id="list"><button>Add</button></div>');
		await page.evaluate(() => {
			window.observing = 0;
			const Native = window.MutationObserver;
			window.MutationObserver = class extends Native {
				observe(...args) {
					window.observing++;
					return super.observe(...args);
				}
				disconnect() {
					window.observing--;
					return super.disconnect();
				}
			};
		});
		const result = { names: [] };
		for (let i = 0; i < 3; i++) {
			result.names.push(...(await page.listSelectors({ waitForStable: true })).map((e) => e.name));
			result.names.push(...(await page.locator('#list').listSelectors({ waitForStable: true })).map((e) => e.name));
		}
		result.observing = await page.evaluate(() => window.observing);
		return JSON.stringify(result);
	`)
	require.Equal(t, sobek.PromiseStateFulfilled, got.State(), "%v", got.Result())

	var result struct {
		Names     []string `json:"names"`
		Observing int      `json:"observing"`
	}
	require.NoError(t, json.Unmarshal([]byte(got.Result().String()), &result))

	assert.Equal(t, []string{"Add", "Add", "Add", "Add", "Add", "Add"}, result.Names)
	assert.Zero(t, result.Observing, "observers still watching the page after the listings")
}
