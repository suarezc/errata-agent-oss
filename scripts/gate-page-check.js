#!/usr/bin/env node
//
// The gate page, opened for real: does it list the runs, read one back
// against another, and say anything on the console while it does?
//
// The page has no unit test and cannot have one here — it is one HTML file
// with no build step, and what it does is fetch and draw. So this is the
// check: drive a real Chromium at a running server that holds gate runs,
// click through both views, and print what each drew and everything the page
// said.
//
// It is not in `make test`. `make test` runs with no network and starts no
// browser; this needs a server that is already up and a Chromium on disk.
//
//   node scripts/gate-page-check.js <url> <token> [--playwright <path>]
//
// playwright-core is taken from `--playwright`, or ERRATA_PLAYWRIGHT_CORE, or
// resolved the ordinary way. It exits non-zero when the page threw, logged an
// error, or drew nothing where the server had runs.

"use strict";

const path = require("node:path");

function usage(why) {
  console.error(why);
  console.error("usage: node scripts/gate-page-check.js <url> <token> " +
    "[--playwright <path to playwright-core>]");
  process.exit(2);
}

function args(argv) {
  const rest = [];
  let playwright = process.env.ERRATA_PLAYWRIGHT_CORE || "";
  for (let i = 0; i < argv.length; i++) {
    if (argv[i] === "--playwright") {
      playwright = argv[++i] || "";
      continue;
    }
    rest.push(argv[i]);
  }
  if (rest.length < 2) usage("a server URL and a token are both needed");
  return { url: rest[0].replace(/\/+$/, ""), token: rest[1], playwright };
}

function chromiumFrom(where) {
  if (where) return require(path.resolve(where)).chromium;
  return require("playwright-core").chromium;
}

// What the page is showing, counted off the DOM: the runs it listed, the
// conditions it drew, the checks under them by verdict, and the numbers table.
const SEEN = `(() => {
  const text = (id) => (document.getElementById(id) || {}).textContent || "";
  const tally = {};
  for (const check of document.querySelectorAll(".check")) {
    tally[check.dataset.state] = (tally[check.dataset.state] || 0) + 1;
  }
  return {
    authed: !!(document.getElementById("app") && !document.getElementById("app").hidden),
    counts: text("counts"), pin: text("pin-line"), picked: text("picked"),
    error: text("error"),
    runs: document.querySelectorAll("#runs tbody tr").length,
    conditions: document.querySelectorAll(".cond").length,
    checks: document.querySelectorAll(".check").length,
    tally,
    chips: [...document.querySelectorAll(".chip")].map((c) => c.textContent.trim()),
    numbers: document.querySelectorAll("#numbers tbody tr").length,
    deltas: document.querySelectorAll("#numbers .up, #numbers .down").length,
    options: [...document.querySelectorAll("#base option")].map((o) => o.value),
  };
})()`;

async function main() {
  const { url, token, playwright } = args(process.argv.slice(2));
  const chromium = chromiumFrom(playwright);

  const said = [];
  const browser = await chromium.launch();
  const context = await browser.newContext({ viewport: { width: 1400, height: 1000 } });
  // The token is the one the approval page keeps, in the browser this check
  // owns: the page asks the browser for it and never the other way round.
  await context.addInitScript(`localStorage.setItem("errata-agent-token", ${
    JSON.stringify(token)});`);
  const page = await context.newPage();
  page.on("console", (message) => {
    if (message.type() === "error" || message.type() === "warning") {
      said.push(`console.${message.type()}: ${message.text()}`);
    }
  });
  page.on("pageerror", (err) => said.push(`page threw: ${err.message}`));
  page.on("requestfailed", (request) =>
    said.push(`request failed: ${request.url()} — ${request.failure()?.errorText}`));

  let failed = false;
  try {
    await page.goto(url + "/gate.html", { waitUntil: "networkidle", timeout: 30000 });
    await page.waitForTimeout(600);
    let seen = await page.evaluate(SEEN);
    if (!seen.authed) {
      console.error(`the page is asking for a token — is ${token.slice(0, 3)}… the server's?`);
      process.exit(1);
    }
    console.log(`The runs — ${seen.counts}`);
    console.log("  " + seen.pin);
    console.log(`  ${seen.runs} rows, ${seen.conditions} conditions drawn, ` +
      `${seen.checks} checks shown`);
    console.log("  " + seen.picked);
    console.log("  chips: " + (seen.chips.join(" · ") || "none"));
    if (seen.error) { console.log("  error on the page: " + seen.error); failed = true; }
    if (!seen.runs) { console.log("  ^ the server holds no runs to list"); failed = true; }

    // One run against another, which is where the numbers come from: the pin
    // carries verdicts and no cost, so a second run is what a delta needs.
    const other = seen.options.find((value) => value !== "pin");
    if (other) {
      await page.selectOption("#base", other);
      await page.waitForTimeout(800);
      seen = await page.evaluate(SEEN);
      console.log(`\nAgainst ${other}`);
      console.log("  " + seen.picked);
      console.log(`  ${seen.conditions} conditions, ${seen.checks} checks: ` +
        JSON.stringify(seen.tally));
      if (seen.error) { console.log("  error on the page: " + seen.error); failed = true; }
      if (!seen.checks) { console.log("  ^ nothing moved between two runs"); failed = true; }
    } else {
      console.log("\nAgainst another run\n  only one run on this server");
    }

    // And one check opened: a failure is clicked and the run behind it —
    // the steps it ran, what it said, the whole record — comes back.
    const opener = page.locator(".check [data-open]").first();
    if (await opener.count()) {
      await opener.click();
      await page.waitForTimeout(900);
      const opened = await page.evaluate(`(() => {
        const panel = document.querySelector(".context:not([hidden])");
        if (!panel) return null;
        return {
          steps: panel.querySelectorAll(".step").length,
          heads: [...panel.querySelectorAll("h4")].map((h) => h.textContent),
          whole: !!panel.querySelector("[data-record]"),
          chars: (panel.querySelector("[data-record]") || {}).textContent?.length || 0,
          error: !!panel.querySelector(".error"),
        };
      })()`);
      console.log("\nOne failure opened");
      if (!opened || opened.error) {
        console.log("  the panel came back empty or errored");
        failed = true;
      } else {
        console.log(`  ${opened.steps} steps · ${opened.heads.join(" · ") || "no sections"}`);
        console.log(`  the whole record: ${opened.whole ? opened.chars + " chars" : "missing"}`);
        if (!opened.whole) failed = true;
      }
    } else {
      console.log("\nOne failure opened\n  no check on the page to open");
    }

    await page.selectOption("#view", "numbers");
    await page.waitForTimeout(400);
    seen = await page.evaluate(SEEN);
    console.log(`\nWhat it cost\n  ${seen.numbers} rows, ${seen.deltas} of them moved`);
    if (!seen.numbers) { console.log("  ^ the numbers view drew nothing"); failed = true; }
    if (other && !seen.deltas) {
      console.log("  ^ two runs and not one condition moved by anything");
      failed = true;
    }
  } catch (err) {
    console.error("\nthe check itself failed: " + err.message);
    failed = true;
  } finally {
    await browser.close();
  }

  console.log("\nWhat the page said");
  if (!said.length) console.log("  nothing — no console errors, no failed requests");
  for (const line of said) console.log("  " + line);
  if (said.some((line) => /page threw|console.error/.test(line))) failed = true;

  console.log(failed ? "\nFAILED" : "\nOK");
  process.exit(failed ? 1 : 0);
}

main().catch((err) => {
  console.error(err && err.stack ? err.stack : String(err));
  process.exit(2);
});
