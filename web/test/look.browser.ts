/*
 * Builds the console and opens it on the made-up data of look/, under the
 * policy it is served with: every page in both languages and schemes, at three
 * widths, through axe; its other states; how files are found, opened and
 * deleted; and a walk by the keyboard.
 *
 *   pnpm exec playwright install chromium && pnpm test:browser
 */
import assert from "node:assert/strict";
import { mkdtemp, readFile, rm } from "node:fs/promises";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import path from "node:path";
import { after, before, describe, test } from "node:test";
import { type Browser, type BrowserContextOptions, chromium, type Page } from "playwright";
import { build, preview, type PreviewServer, runnerImport } from "vite";

const axe = await readFile(createRequire(import.meta.url).resolve("axe-core/axe.min.js"), "utf8");
const shop = "01a2a202-8d43-7a49-bd6d-8588e016ad4d";
const buyer = "01a2a202-8db2-72e1-b280-002527dc3780";
const { first, others } = (await runnerImport<typeof import("../look/mock.ts")>(path.join(import.meta.dirname, "../look/mock.ts"))).module;
const at = (key: string) => `files/${shop}/${key}`;
const pages = ["", `?app=${shop}`, "files", `files?uploader=${buyer}`, "files?order=largest", at(first.key), at(others.pending.key), at(others.deleted.key), at(others.leftover.key), at("backend/NOSUCHFILENOSUCHFILE"), "purposes", "audit", "nowhere"];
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
    return violations.flatMap((v: { id: string; nodes: { target: string[]; failureSummary: string }[] }) => v.nodes.map((n) => `${v.id} ${n.target}: ${n.failureSummary.split("\n")[1]}`));
  });
}

async function sound({ page, problems }: { page: Page; problems: string[] }) {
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
    for (const state of ["empty", "error", "slow", "denied"]) {
      test(`when the API is ${state}`, async () => {
        for (const address of state === "denied" ? [""] : ["", "files", at(first.key), "purposes", "audit"]) {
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
    assert.deepEqual(await todo.getByRole("link").evaluateAll((links) => links.map((a) => a.getAttribute("href"))), ["/#/files?state=pending", `/#/files?app=${shop}&purpose=home-banner`]);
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
    await page.getByRole("heading", { name: first.name, level: 1 }).waitFor();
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
    await page.getByRole("navigation", { name: "Breadcrumb" }).getByRole("link", { name: "Files" }).click();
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
    await button(page, "Close").click();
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
    await page.getByRole("heading", { name: first.name, level: 1 }).waitFor();
    await close();
  });

  test("and deleting are not offered to someone who may only read", async () => {
    const { page, close } = await open(at(first.key), {}, "viewer");
    await page.getByText("Only administrators can open or download files.").waitFor();
    for (const name of ["Open and record", "Download and record", "Delete"]) assert.equal(await button(page, name).count(), 0, name);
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
    const dialog = page.getByRole("dialog");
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
    for (const name of ["Overview", "Audit log", "Newest"]) assert.ok(reached.includes(name), `${name} is reached, of ${reached}`);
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
    await page.getByRole("heading", { name: first.name, level: 1 }).waitFor();
    await close();
  });
});
