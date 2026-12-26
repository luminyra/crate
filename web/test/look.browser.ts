/*
 * Builds the console and opens it on the made-up data of look/, under the
 * policy it is served with: every page in both languages and schemes, at three
 * widths, through axe; its other states; how files are found, opened and
 * deleted; how the settings of apps are changed; and a walk by the keyboard.
 *
 *   pnpm exec playwright install chromium && pnpm test:browser
 */
import assert from "node:assert/strict";
import { mkdtemp, readFile, rm } from "node:fs/promises";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import path from "node:path";
import { after, before, describe, test } from "node:test";
import { type Browser, type BrowserContextOptions, chromium, type Locator, type Page } from "playwright";
import { build, preview, type PreviewServer, runnerImport } from "vite";

const axe = await readFile(createRequire(import.meta.url).resolve("axe-core/axe.min.js"), "utf8");
const shop = "01a2a202-8d43-7a49-bd6d-8588e016ad4d";
const notes = "01a2a202-8d51-76f5-a2d8-edf9261bb394";
const studio = "01a2a202-8d5b-7f81-9894-74224bdb64fe";
const harbor = "01a2a202-8d60-7a76-a67e-cdc8c056fd12";
const buyer = "01a2a202-8db2-72e1-b280-002527dc3780";
const { first, others, lab } = (await runnerImport<typeof import("../look/mock.ts")>(path.join(import.meta.dirname, "../look/mock.ts"))).module;
const at = (key: string) => `files/${shop}/${key}`;
const pages = ["", `?app=${shop}`, "files", `files?uploader=${buyer}`, "files?order=largest", at(first.key), at(others.pending.key), at(others.deleted.key), at(others.leftover.key), at("backend/NOSUCHFILENOSUCHFILE"), "purposes", `purposes/${shop}/review-photo`, `purposes/${studio}/proof`, `purposes/${notes}/+new`, `purposes/${shop}/nothing`, `settings?app=${shop}`, `settings?app=${studio}`, `settings?app=${harbor}`, "settings?app=nobody", "audit", "nowhere"];
const looks = [
  { locale: "en-US", colorScheme: "light", viewport: { width: 1440, height: 900 } },
  { locale: "zh-CN", colorScheme: "light", viewport: { width: 1024, height: 768 } },
  { locale: "zh-CN", colorScheme: "dark", viewport: { width: 390, height: 844 } },
  { locale: "en-US", colorScheme: "dark", viewport: { width: 1440, height: 900 } },
] satisfies BrowserContextOptions[];

let browser: Browser;
let server: PreviewServer;
let base: string;
let dist: string;
before(async () => {
  const configFile = path.join(import.meta.dirname, "../look/vite.config.ts");
  dist = await mkdtemp(path.join(tmpdir(), "crate-look-"));
  const options = { configFile, logLevel: "error", build: { outDir: dist, emptyOutDir: true, reportCompressedSize: false } } as const;
  await build(options);
  [browser, server] = await Promise.all([chromium.launch(), preview({ ...options, preview: { port: 0 } })]);
  base = `http://127.0.0.1:${(server.httpServer.address() as { port: number }).port}`;
});
after(async () => {
  await browser.close();
  await server.close();
  await rm(dist, { recursive: true });
});

// open is a new browser at a page of the console, signed in, with what went wrong.
async function open(address: string, look: BrowserContextOptions = {}, state = "") {
  const context = await browser.newContext({ locale: "en-US", reducedMotion: "reduce", ...look });
  if (state) await context.addCookies([{ name: "look", value: state, url: base }]);
  const page = await context.newPage();
  const problems: string[] = [];
  page.on("console", (m) => m.type() === "error" && !/status of [45]/.test(m.text()) && problems.push(m.text()));
  page.on("pageerror", (e) => problems.push(e.message));
  await page.addInitScript(() => sessionStorage.setItem("crate.session", JSON.stringify({ access_token: "look", id_token: "a.b.c", expires_at: Date.now() + 8e7, issuer: location.origin, client_id: "look" })));
  await page.goto(`${base}/#/${address}`);
  // The heading of the page itself: what stands in for it while it loads is a status.
  await page.locator(state === "slow" ? "[data-slot=sidebar-wrapper] h1" : "h1:not([role=status] *)").first().waitFor({ state: "attached" });
  return { page, problems, close: () => context.close() };
}

async function audit(page: Page): Promise<string[]> {
  await page.waitForFunction(() => document.getAnimations().every((a) => a.playState !== "running" || a.effect?.getTiming().iterations === Infinity));
  // Through the debugger, as the page's policy lets no other script in.
  await page.evaluate(axe);
  return page.evaluate(async () => {
    // @ts-expect-error axe is a global of the script above.
    const { violations } = await axe.run(document, {
      runOnly: ["wcag2a", "wcag2aa", "wcag21aa", "wcag22aa", "best-practice"],
      rules: { "target-size": { enabled: false }, region: { enabled: !document.querySelector("[role=menu],[role=listbox],[data-sonner-toast]") } },
    });
    // Scrolled out of sight in a dialog, a link to a page, whose address begins
    // with a hash, is taken for a skip link.
    const route = (v: { id: string }, n: { html: string }) => v.id === "skip-link" && /href="[^"]*#\//.test(n.html);
    return violations.flatMap((v: { id: string; nodes: { target: string[]; html: string; failureSummary: string }[] }) => v.nodes.filter((n) => !route(v, n)).map((n) => `${v.id} ${n.target}: ${n.failureSummary.split("\n")[1]}`));
  });
}

async function sound({ page, problems }: { page: Page; problems: string[] }) {
  // An address of a record opens it over its list.
  if (/#\/(files|purposes)\/[^/?]/.test(page.url())) await page.locator("[data-slot=record]").waitFor();
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), "nothing runs off the side");
  assert.equal(await page.locator("h1").count(), 1, "one h1");
  assert.deepEqual(await audit(page), []);
  assert.deepEqual(problems, []);
}

for (const look of looks) {
  describe(`${look.locale} ${look.colorScheme} ${look.viewport.width}`, { concurrency: 3 }, () => {
    for (const address of pages) {
      test(`/${address}`, async () => {
        const opened = await open(address, look);
        await opened.page.waitForLoadState("networkidle");
        await sound(opened);
        await opened.close();
      });
    }
    for (const state of ["empty", "error", "slow", "denied", "viewer", "none"]) {
      test(`when the API is ${state}`, async () => {
        for (const address of state === "denied" ? [""] : state === "none" ? ["", "files", "purposes", "settings"] : ["", "files", at(first.key), "purposes", `purposes/${shop}/avatar`, `settings?app=${shop}`, "audit"]) {
          const opened = await open(address, look, state);
          if (state !== "slow") await opened.page.waitForLoadState("networkidle");
          await sound(opened);
          await opened.close();
        }
      });
    }
  });
}

const button = (page: Page, name: string | RegExp) => page.getByRole("button", { name });

describe("the overview", { concurrency: 3 }, () => {
  test("says what needs a look, and leads there", async () => {
    const { page, close } = await open("");
    const todo = page.getByRole("region", { name: "Needs a look" });
    await todo.getByText(/of the last 7 days' uploads were never completed/).waitFor();
    assert.deepEqual(await todo.getByRole("link").evaluateAll((links) => links.map((a) => a.getAttribute("href"))), [`/#/settings?app=${harbor}`, "/#/files?state=pending", `/#/files?app=${shop}&purpose=home-banner`]);
    await close();
  });

  test("says that all is well when it is", async () => {
    const { page, close } = await open("", {}, "calm");
    await page.getByText("All is well. There is nothing to do.").waitFor();
    await close();
  });

  test("is of one app once that is picked", async () => {
    const { page, close } = await open("");
    await page.getByRole("region", { name: "Space by app" }).getByRole("button", { name: /Fieldnotes/ }).click();
    await page.waitForURL(/app=01a2a202-8d51/);
    await page.getByRole("table").getByText("attachment").waitFor();
    assert.equal(await page.getByRole("table").getByText("avatar").count(), 0);
    await close();
  });
});

describe("files", { concurrency: 3 }, () => {
  test("a pasted key opens the file, and an ID narrows the list", async () => {
    const { page, problems, close } = await open("files");
    const box = page.getByRole("textbox", { name: /paste a file's key/ });
    await box.fill(first.key);
    await page.getByRole("heading", { name: first.name, level: 2 }).waitFor();
    await page.goBack();
    await box.fill(buyer);
    await page.getByRole("region", { name: "What this uploader uses" }).waitFor();
    assert.deepEqual(problems, []);
    await close();
  });

  test("the largest first is not offered with an uploader", async () => {
    const asked: string[] = [];
    const { page, close } = await open("files?order=largest");
    page.on("request", (r) => r.url().includes("/files?") && asked.push(r.url()));
    await button(page, "Largest").waitFor();
    await page.getByRole("textbox", { name: /paste a file's key/ }).fill(buyer);
    await page.getByRole("region", { name: "What this uploader uses" }).waitFor();
    assert.equal(await button(page, "Largest").count(), 0);
    await page.goto(`${base}/#/files?uploader=${buyer}&order=largest`);
    await page.getByRole("table").getByText(first.name!).waitFor();
    assert.ok(asked.length > 0 && !asked.some((u) => u.includes("uploader=") && u.includes("order=")));
    await close();
  });

  test("pages that are empty before the last are passed over", async () => {
    const { page, close } = await open(`files?app=${shop}&purpose=home-banner&type=image`);
    await page.getByRole("table").getByText(others.leftover.name!).waitFor();
    await close();
  });

  test("back from a file is the list of its app", async () => {
    const { page, close } = await open("files?app=01a2a202-8d51-76f5-a2d8-edf9261bb394");
    await page.getByRole("link", { name: /Heron call/ }).click();
    await page.locator("[data-slot=record]").waitFor();
    await page.keyboard.press("Escape");
    await page.getByRole("link", { name: /Heron call/ }).waitFor();
    await close();
  });
});

describe("a file's content", { concurrency: 3 }, () => {
  test("is asked for only when an admin says so, with the reason", async () => {
    const { page, problems, close } = await open(at(first.key));
    const asked: string[] = [];
    page.on("request", (r) => /look-files|:open/.test(r.url()) && asked.push(`${r.url().replace(/.*(:open|look-files).*/, "$1")} ${r.postData() ?? ""}`));
    await page.getByText(/goes into the audit log/).waitFor();
    await page.getByLabel("Reason (optional)").fill(" A report ");
    assert.deepEqual(asked, []);
    await button(page, "Open and record").click();
    const image = page.getByRole("img", { name: /Content of the file/ });
    await image.waitFor();
    await page.waitForFunction(() => [...document.images].every((i) => i.complete && i.naturalWidth > 0));
    assert.equal(asked[0], ':open {"attachment":false,"reason":"A report"}');
    assert.deepEqual(await audit(page), []);
    await button(page, "thumb").click();
    assert.match((await image.getAttribute("src"))!, /thumb/);
    await page.locator("[data-slot=record]").getByRole("button", { name: "Close" }).click();
    assert.equal(await image.count(), 0);
    assert.deepEqual(problems, []);
    await close();
  });

  test("that cannot be shown here is said, with the way to a new tab", async () => {
    const { page, close } = await open(at(first.key), {}, "blocked");
    await button(page, "Open and record").click();
    await page.getByText(/cannot be shown here/).waitFor();
    assert.equal(await page.getByRole("link", { name: "Open in a new tab" }).or(button(page, "Open in a new tab")).count(), 1);
    assert.deepEqual(await audit(page), []);
    await close();
  });

  test("is downloaded as an attachment, and the page stays", async () => {
    const { page, close } = await open(at(first.key));
    await page.route("**/look-files/**", (r) => r.fulfill({ body: "x", headers: { "Content-Disposition": "attachment; filename=x.jpg" } }));
    const [download] = await Promise.all([page.waitForEvent("download"), button(page, "Download and record").click()]);
    assert.equal(download.suggestedFilename(), "x.jpg");
    await page.getByRole("heading", { name: first.name, level: 2 }).waitFor();
    await close();
  });

  test("and deleting are not offered to someone who may only read", async () => {
    const { page, close } = await open(at(first.key), {}, "viewer");
    await page.getByText("Only administrators can open or download files.").waitFor();
    for (const name of ["Open and record", "Download and record", "Delete"]) assert.equal(await button(page, name).count(), 0, name);
    await close();
  });
});

// exact is the button of just that name.
const exact = (page: Page | Locator, name: string) => page.getByRole("button", { name, exact: true });

// A crate of its own, whose settings no other test changes.
let tries = 0;
const alone = (address: string, look: BrowserContextOptions = {}) => {
  const state = `try${++tries}`;
  const elsewhere = async (method: string, path: string, data?: object) => {
    const res = await fetch(`${base}/look-${state}/v1/admin/${path}`, { method, body: data && JSON.stringify(data) });
    return res.json() as Promise<any>;
  };
  return open(address, look, state).then((opened) => ({ ...opened, elsewhere }));
};

// sentBy is what a change sends to crate.
async function sentBy(page: Page, method: string, path: RegExp, act: () => Promise<unknown>): Promise<any> {
  const [request] = await Promise.all([page.waitForRequest((r) => r.method() === method && path.test(new URL(r.url()).pathname)), act()]);
  return request.postDataJSON();
}

const pick = async (page: Page, select: string | RegExp, option: string | RegExp) => {
  await page.getByRole("combobox", { name: select }).click();
  await page.getByRole("option", { name: option }).click();
};
const asked = (page: Page) => page.getByRole("alertdialog");
const attachment = `purposes/${notes}/attachment`;

describe("a purpose", { concurrency: 3 }, () => {
  test("is saved with all of the app, the others as they were", async () => {
    const { page, problems, elsewhere, close } = await alone(attachment);
    const was = await elsewhere("GET", `apps/${notes}`);
    await page.getByRole("textbox", { name: "Largest size of PDF document" }).fill("1.5");
    assert.deepEqual(await audit(page), []);
    const sent = await sentBy(page, "PUT", /apps\/[^/]+$/, () => button(page, "Save").click());
    assert.equal(sent.revision, was.revision);
    assert.equal(sent.enabled, true);
    assert.deepEqual(sent.limits, was.app.limits);
    assert.deepEqual(sent.purposes[1], was.app.purposes[1]);
    assert.equal(sent.purposes[0].types.find((x: any) => x.contentType === "application/pdf").maxSize, String(1.5 * 1024 ** 3));
    assert.deepEqual(sent.purposes[0].types.filter((x: any) => x.contentType !== "application/pdf"), was.app.purposes[0].types.filter((x: any) => x.contentType !== "application/pdf"));
    assert.equal(sent.purposes[0].keepDeleted, true);
    await page.getByText("Saved", { exact: true }).waitFor();
    await button(page, "Save").waitFor({ state: "detached" });
    assert.deepEqual(problems, []);
    await close();
  });

  test("that has files can be closed, and neither removed, renamed nor opened to the app", async () => {
    const { page, close } = await alone(attachment);
    await page.getByText("It stays, because the purpose has 5,208 files.").waitFor();
    await page.getByText(/whoever has the key of a private file could read it/).waitFor();
    assert.equal(await page.getByRole("textbox", { name: "Name", exact: true }).count(), 0);
    assert.equal(await page.getByRole("combobox", { name: "Who can download" }).count(), 0);
    assert.equal(await exact(page, "Remove").count(), 0);
    await page.locator("[data-slot=record]").getByRole("button", { name: "Close" }).click();
    await asked(page).getByText(/New uploads for it are refused/).waitFor();
    assert.deepEqual(await audit(page), []);
    const sent = await sentBy(page, "PUT", /apps\/[^/]+$/, () => asked(page).getByRole("button", { name: "Close" }).click());
    assert.deepEqual(sent.purposes.map((p: any) => !!p.closed), [true, false]);
    await page.getByText("This purpose is closed").waitFor();
    await button(page, "Open again").click();
    await page.getByText("This purpose is closed").waitFor({ state: "detached" });
    await close();
  });

  test("asks before files are deleted by themselves or with their uploader", async () => {
    const { page, close } = await alone(attachment);
    await pick(page, "How long files are kept", /For a time/);
    await page.getByRole("textbox", { name: "Kept for" }).fill("0");
    await button(page, "Save").click();
    await page.getByText("Give a time above zero, 100 years at most.").waitFor();
    await page.getByRole("textbox", { name: "Kept for" }).fill("90");
    await pick(page, "When the uploader is deleted", "Their files are deleted too");
    await button(page, "Save").click();
    await asked(page).getByText(/deleted by themselves after 90 days, for good.*all of its files for this purpose are deleted with it/).waitFor();
    const sent = await sentBy(page, "PUT", /apps\/[^/]+$/, () => asked(page).getByRole("button", { name: "Save" }).click());
    assert.deepEqual([sent.purposes[0].retentionSeconds, sent.purposes[0].keepDeleted], [String(90 * 86_400), false]);
    await close();
  });

  test("is added, renamed while it has no files, and removed", async () => {
    const { page, problems, close } = await alone(`purposes?app=${notes}`);
    await page.getByRole("link", { name: /Add purpose/ }).click();
    await page.getByRole("heading", { level: 2, name: "New purpose" }).waitFor();
    await button(page, "Add purpose").click();
    await page.getByText("Add at least one kind of file.").waitFor();
    assert.deepEqual(await audit(page), []);
    await page.getByRole("textbox", { name: "Name", exact: true }).fill("cover");
    await pick(page, "Who can download", "Everyone in the app");
    await pick(page, "Add a kind of file…", /PNG image/);
    await pick(page, "Add a kind of file…", /Another kind/);
    await page.getByRole("textbox", { name: "Its content type" }).fill("image/svg+xml");
    await exact(page, "Add").click();
    await page.getByText(/they can run programs in a browser/).waitFor();
    await page.getByRole("textbox", { name: "Its content type" }).fill("image/bmp");
    await exact(page, "Add").click();
    await button(page, "Add a version").click();
    await page.getByRole("region", { name: "Version 1" }).getByRole("textbox", { name: "Name" }).fill("small");
    const sent = await sentBy(page, "PUT", /apps\/[^/]+$/, () => button(page, "Add purpose").click());
    assert.deepEqual(sent.purposes.map((p: any) => p.name), ["attachment", "export", "cover"]);
    assert.deepEqual(sent.purposes[2], {
      name: "cover", uploaders: ["users"], downloads: "DOWNLOADS_APP", types: [{ contentType: "image/png", maxSize: "10485760" }, { contentType: "image/bmp", maxSize: "10485760" }],
      retentionSeconds: "0", keepDeleted: false, variants: [{ name: "small", resize: "fit", width: 1600, height: 1600, format: "webp", quality: 0 }], bucket: "", closed: false,
    });
    await page.waitForURL(/purposes\/[^/]+\/cover$/);
    await page.getByRole("region", { name: "Name" }).getByRole("textbox").fill("covers");
    await button(page, "Save").click();
    await page.waitForURL(/purposes\/[^/]+\/covers$/);
    await exact(page, "Remove").click();
    await asked(page).getByRole("button", { name: "Remove" }).click();
    await page.waitForURL(/purposes\?app=/);
    await page.getByText("The purpose was removed").waitFor();
    assert.equal(await page.getByRole("heading", { name: "covers" }).count(), 0);
    assert.deepEqual(problems, []);
    await close();
  });

  test("that somebody else changed meanwhile keeps what was typed, and loads the newest", async () => {
    const { page, elsewhere, close } = await alone(attachment);
    const size = page.getByRole("textbox", { name: "Largest size of PDF document" });
    await size.fill("7");
    const { app, revision } = await elsewhere("GET", `apps/${notes}`);
    await elsewhere("PUT", `apps/${notes}`, { revision, enabled: true, limits: app.limits, purposes: app.purposes.map((p: any, i: number) => (i ? p : { ...p, types: p.types.map((x: any) => ({ ...x, maxSize: String(3 * 1024 ** 3) })) })) });
    await button(page, "Save").click();
    await page.getByText(/Somebody changed these settings/).waitFor();
    assert.equal(await size.inputValue(), "7");
    assert.deepEqual(await audit(page), []);
    await button(page, "Load the newest").click();
    await button(page, "Load the newest").waitFor({ state: "detached" });
    assert.equal(await size.inputValue(), "3");
    await size.fill("4");
    await button(page, "Save").click();
    await page.getByText("Saved", { exact: true }).waitFor();
    await close();
  });

  test("is not left with something unsaved without asking", async () => {
    const { page, close } = await alone(attachment);
    await page.getByRole("textbox", { name: "Largest size of PDF document" }).fill("7");
    await page.keyboard.press("Escape");
    await asked(page).getByRole("button", { name: "Cancel" }).click();
    assert.equal(await page.getByRole("textbox", { name: "Largest size of PDF document" }).inputValue(), "7");
    await page.keyboard.press("Escape");
    await asked(page).getByRole("button", { name: "Leave" }).click();
    await page.waitForURL(/purposes(\?|$)/);
    await page.locator("[data-slot=record]").waitFor({ state: "detached" });
    await close();
  });

  test("that has files and that the app lacks is put back, closed", async () => {
    const { page, elsewhere, close } = await alone(`purposes?app=${shop}`);
    const { app } = await elsewhere("GET", `apps/${shop}`);
    await button(page, "Put purposes back").click();
    const dialog = page.getByRole("dialog");
    await dialog.getByRole("button", { name: "Put back, closed" }).click();
    await dialog.getByText("Choose one.").first().waitFor();
    assert.deepEqual(await audit(page), []);
    await pick(page, "Who can download", "Whom the app's backend lets");
    await pick(page, "When the uploader is deleted", "Their files stay");
    const sent = await sentBy(page, "PUT", /apps\/[^/]+$/, () => dialog.getByRole("button", { name: "Put back, closed" }).click());
    assert.deepEqual(sent.purposes.slice(0, -1), app.purposes);
    assert.deepEqual([sent.purposes.at(-1).name, sent.purposes.at(-1).downloads, sent.purposes.at(-1).keepDeleted, sent.purposes.at(-1).closed], ["home-banner", "DOWNLOADS_BACKEND", true, true]);
    await button(page, "Put purposes back").waitFor({ state: "detached" });
    await close();
  });
});

describe("the settings of an app", { concurrency: 3 }, () => {
  test("have daily limits, which are typed in units", async () => {
    const { page, elsewhere, close } = await alone(`purposes?app=${notes}`);
    const { app } = await elsewhere("GET", `apps/${notes}`);
    await button(page, /Change limits/).click();
    const dialog = page.getByRole("dialog");
    await dialog.getByRole("textbox", { name: "Uploads a day" }).fill("0");
    await dialog.getByRole("button", { name: "Save" }).click();
    await dialog.getByText("Give a number above zero.").waitFor();
    assert.deepEqual(await audit(page), []);
    await dialog.getByRole("textbox", { name: "Uploads a day" }).fill("40");
    await dialog.getByRole("textbox", { name: "Data a day" }).fill("2.5");
    const sent = await sentBy(page, "PUT", /apps\/[^/]+$/, () => dialog.getByRole("button", { name: "Save" }).click());
    assert.deepEqual([sent.limits, sent.purposes], [{ dailyUploads: "40", dailyBytes: String(2.5 * 1024 ** 3) }, app.purposes]);
    await page.getByText("40 times, 2.5 GB in all").waitFor();
    await close();
  });

  test("turn it off once that is confirmed, and on again", async () => {
    const { page, elsewhere, close } = await alone(`settings?app=${notes}`);
    const { app } = await elsewhere("GET", `apps/${notes}`);
    await page.getByRole("region", { name: "Status" }).getByRole("button", { name: "Turn off" }).click();
    await asked(page).getByText(/can no longer upload or download/).waitFor();
    assert.deepEqual(await audit(page), []);
    const sent = await sentBy(page, "PUT", /apps\/[^/]+$/, () => asked(page).getByRole("button", { name: "Turn off" }).click());
    assert.deepEqual([sent.enabled, sent.purposes, sent.limits], [false, app.purposes, app.limits]);
    await page.getByText("Turned off", { exact: true }).waitFor();
    assert.equal((await sentBy(page, "PUT", /apps\/[^/]+$/, () => page.getByRole("region", { name: "Status" }).getByRole("button", { name: "Turn on" }).click())).enabled, true);
    await close();
  });

  test("show a new key once, and revoke one that is confirmed", async () => {
    const { page, problems, close } = await alone(`settings?app=${shop}`);
    await button(page, "New key").click();
    await page.getByRole("dialog").getByRole("textbox", { name: "Name" }).fill("reports");
    assert.deepEqual(await sentBy(page, "POST", /\/keys$/, () => button(page, "Create").click()), { name: "reports" });
    await page.getByRole("dialog").getByText(/^crate_sk_/).waitFor();
    // The shared dialog scrolls a key as long as crate's, and does not take the
    // focus there; the button beside it copies all of it.
    assert.deepEqual((await audit(page)).filter((x) => !x.startsWith("scrollable-region-focusable")), []);
    assert.equal(page.url().includes("crate_sk_"), false);
    assert.equal(await page.evaluate(() => JSON.stringify([{ ...localStorage }, { ...sessionStorage }]).includes("crate_sk_")), false);
    await button(page, "I've saved it").click();
    await page.getByRole("dialog").waitFor({ state: "detached" });
    await button(page, "Revoke reports").click();
    await asked(page).getByRole("button", { name: "Revoke" }).click();
    await button(page, "Revoke reports").waitFor({ state: "detached" });
    assert.deepEqual(problems, []);
    await close();
  });

  test("keep the webhook's secrets unless they are replaced", async () => {
    const { page, close } = await alone(`settings?app=${shop}`);
    const hook = page.getByRole("region", { name: "Webhook" });
    await hook.getByRole("checkbox", { name: /A file was completed/ }).click();
    const kept = await sentBy(page, "PUT", /\/webhook$/, () => exact(hook, "Save").click());
    assert.deepEqual(kept, { revision: "33", enabled: true, settings: {}, secrets: {}, keepSecrets: ["url", "secret"] });
    await exact(hook, "Save").waitFor({ state: "detached" });
    await hook.getByRole("button", { name: "Replace Address" }).click();
    await hook.getByRole("textbox", { name: "Address" }).fill("http://10.0.0.7/hook");
    await hook.getByRole("button", { name: "Replace Signing secret" }).click();
    await hook.getByRole("button", { name: "Generate" }).click();
    await exact(hook, "Save").click();
    await hook.getByText("This address is in an internal network, which crate does not call.", { exact: true }).waitFor();
    assert.deepEqual(await audit(page), []);
    await hook.getByRole("textbox", { name: "Address" }).fill("https://new.example.com/hook");
    const secret = await hook.getByRole("textbox", { name: "Signing secret", exact: true }).inputValue();
    const sent = await sentBy(page, "PUT", /\/webhook$/, () => exact(hook, "Save").click());
    assert.deepEqual([sent.secrets, sent.keepSecrets], [{ url: "https://new.example.com/hook", secret }, []]);
    await hook.getByText(/https:\/\/new\.example\.com/).waitFor();
    assert.equal((await page.content()).includes(secret), false);
    await hook.getByRole("button", { name: "Delete webhook" }).click();
    await asked(page).getByText(/what waits to be sent is dropped/).waitFor();
    await asked(page).getByRole("button", { name: "Delete webhook" }).click();
    await hook.getByText("Not set up").waitFor();
    await hook.getByRole("button", { name: "Set up and turn on" }).click();
    await hook.getByText("Fill this in.").first().waitFor();
    await close();
  });

  test("say at the field what ward says of a key", async () => {
    const { page, close } = await alone(`settings?app=${notes}`);
    await button(page, "Set key").click();
    const dialog = page.getByRole("dialog");
    const key = dialog.getByLabel("Secret key");
    assert.deepEqual([await key.getAttribute("type"), await key.getAttribute("autocomplete")], ["password", "new-password"]);
    await key.fill("nothing");
    await dialog.getByRole("button", { name: "Save" }).click();
    await dialog.getByText("This is no key of ward's. They begin with rk_ or sk_.").waitFor();
    await key.fill("rk_other");
    await dialog.getByRole("button", { name: "Save" }).click();
    await dialog.getByText("ward does not take this as a key of this app.", { exact: true }).waitFor();
    assert.deepEqual(await audit(page), []);
    await key.fill("rk_0123456789abcdef");
    await dialog.getByRole("button", { name: "Save" }).click();
    await page.getByText("Saved, ••••cdef").waitFor();
    await page.getByRole("region", { name: "ward key" }).getByRole("button", { name: "Remove" }).click();
    assert.deepEqual(await sentBy(page, "POST", /setWardKey$/, () => asked(page).getByRole("button", { name: "Remove" }).click()), { key: "" });
    await close();
  });

  test("that cannot be read are repaired with what has files", async () => {
    const { page, close } = await alone(`settings?app=${harbor}`);
    await page.getByText(/can neither upload nor download until they are saved anew/).waitFor();
    await button(page, "Save settings anew").click();
    const dialog = page.getByRole("dialog");
    for (const [name, who] of [["delivery-note", "Whom the app's backend lets"], ["shipment-photo", "Everyone in the app"]]) {
      const one = dialog.getByRole("region", { name });
      await one.getByRole("combobox", { name: "Who can download" }).click();
      await page.getByRole("option", { name: who }).click();
      await one.getByRole("combobox", { name: "When the uploader is deleted" }).click();
      await page.getByRole("option", { name: "Their files stay" }).click();
    }
    const sent = await sentBy(page, "PUT", /apps\/[^/]+$/, () => dialog.getByRole("button", { name: "Put back, closed" }).click());
    assert.deepEqual(sent.purposes.map((p: any) => [p.name, p.downloads, p.closed]).sort(), [["delivery-note", "DOWNLOADS_BACKEND", true], ["shipment-photo", "DOWNLOADS_APP", true]]);
    await page.getByText(/can neither upload nor download until/).waitFor({ state: "detached" });
    await page.getByText("2 purposes").waitFor();
    await close();
  });

  test("add an app of ward's, and delete it once its ID is typed", async () => {
    const { page, problems, close } = await alone("");
    await button(page, "Set up app").click();
    const dialog = page.getByRole("dialog");
    await dialog.getByRole("textbox", { name: "App ID" }).fill("look");
    await dialog.getByRole("button", { name: "Set up app" }).click();
    await dialog.getByText("Operators sign in to this app, so crate cannot serve it.").waitFor();
    await dialog.getByRole("textbox", { name: "App ID" }).fill("somebody");
    await dialog.getByRole("button", { name: "Set up app" }).click();
    await dialog.getByText("ward has no app with this ID.", { exact: true }).first().waitFor();
    assert.deepEqual(await audit(page), []);
    await dialog.getByRole("textbox", { name: "App ID" }).fill(lab);
    await dialog.getByRole("button", { name: "Set up app" }).click();
    await page.waitForURL(new RegExp(`settings\\?app=${lab}`));
    await page.getByText("0 purposes").waitFor();
    await button(page, "Delete app").click();
    await page.getByRole("dialog").getByRole("textbox").fill(shop);
    await page.getByRole("dialog").getByRole("button", { name: "Delete app" }).click();
    await page.getByText("This is not the ID of the app.").waitFor();
    assert.deepEqual(await audit(page), []);
    await page.getByRole("dialog").getByRole("textbox").fill(lab);
    await page.getByRole("dialog").getByRole("button", { name: "Delete app" }).click();
    await page.getByRole("heading", { level: 1, name: "Overview" }).waitFor();
    assert.equal(await page.getByText("内部实验台").count(), 0);
    assert.deepEqual(problems, []);
    await close();
  });

  test("are only read without the role, which is not that for files", async () => {
    for (const state of ["viewer", "admin"]) {
      for (const address of [`settings?app=${shop}`, `purposes?app=${shop}`, `purposes/${shop}/avatar`, `settings?app=${harbor}`, ""]) {
        const { page, close } = await open(address, {}, state);
        await page.waitForLoadState("networkidle");
        // A record covers the page under it.
        const record = page.locator("[data-slot=record]");
        const here = (await record.count()) ? record : page.getByRole("main");
        if (address) await here.getByText(/needs the role crate.settings/).waitFor();
        assert.equal(await here.getByRole("button", { name: /save|add|turn|change|replace|remove|revoke|new|delete|put|close/i }).count(), 0, `${state} ${address}`);
        await close();
      }
    }
    const { page, close } = await open(at(first.key), {}, "settings");
    await page.getByText("Only administrators can open or download files.").waitFor();
    await page.goto(`${base}/#/settings?app=${notes}`);
    await page.getByRole("region", { name: "Status" }).getByRole("button", { name: "Turn off" }).waitFor();
    await close();
  });

  test("are changed on a phone, with nothing off the side", async () => {
    const { page, close } = await alone(attachment, { viewport: { width: 390, height: 844 } });
    await page.getByRole("textbox", { name: "Largest size of PDF document" }).fill("0");
    await button(page, "Save").click();
    await page.getByText("Give a size above zero, 5 TB at most.").waitFor();
    await button(page, "Add a version").click();
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    assert.deepEqual(await audit(page), []);
    await close();
  });
});

describe("by the keyboard", { concurrency: 3 }, () => {
  test("a file is deleted for a reason alone, and the focus goes back", async () => {
    const { page, close } = await open(at(first.key));
    const sent: string[] = [];
    page.on("request", (r) => r.url().endsWith(":delete") && sent.push(r.postData() ?? ""));
    await button(page, "Delete").focus();
    await page.keyboard.press("Enter");
    const dialog = page.locator("[role=dialog][data-nested]");
    await dialog.getByText("This cannot be undone.").waitFor();
    await dialog.getByRole("button", { name: "Delete for good" }).press("Enter");
    await dialog.getByText("Say why. It goes into the audit log.").waitFor();
    assert.deepEqual(sent, []);
    assert.deepEqual(await audit(page), []);
    await dialog.getByLabel("Reason").fill("Spam");
    await dialog.getByRole("button", { name: "Delete for good" }).press("Enter");
    await dialog.waitFor({ state: "hidden" });
    assert.deepEqual(sent, ['{"reason":"Spam"}']);
    await page.waitForFunction(() => document.activeElement?.textContent === "Delete");
    await close();
  });

  test("every control of the files is reached in turn, and shows that it has the focus", async () => {
    const { page, close } = await open("files");
    await page.getByRole("link", { name: new RegExp(first.name!) }).waitFor();
    const reached: string[] = [];
    for (let i = 0; i < 40; i++) {
      await page.keyboard.press("Tab");
      const at = await page.evaluate(() => {
        const e = document.activeElement as HTMLElement;
        if (!e || e === document.body) return null;
        const s = getComputedStyle(e);
        const seen = (s.outlineStyle !== "none" && s.outlineWidth !== "0px") || s.boxShadow.replace(/rgba\(0, 0, 0, 0\)[^,]*,?/g, "").trim() !== "" || !!e.closest("[class*=focus-within],[class*=has-]");
        return { name: (e.getAttribute("aria-label") ?? e.textContent ?? "").trim() || e.id, seen };
      });
      if (!at) break;
      assert.ok(at.seen, `${at.name} shows the focus`);
      reached.push(at.name);
    }
    for (const name of ["Overview", "App settings", "Audit log", "Newest"]) assert.ok(reached.includes(name), `${name} is reached, of ${reached}`);
    assert.ok(reached.some((n) => n.includes(first.name!)));
    await close();
  });

  test("the search opens a file by its key, in the app that has it", async () => {
    const { page, close } = await open("");
    await page.keyboard.press("ControlOrMeta+k");
    await page.getByRole("dialog").getByRole("combobox").fill(first.key);
    await page.getByRole("option", { name: /Open this file in 山隅书店/ }).waitFor();
    assert.deepEqual(await audit(page), []);
    await page.keyboard.press("Enter");
    await page.getByRole("heading", { name: first.name, level: 2 }).waitFor();
    await close();
  });
});
