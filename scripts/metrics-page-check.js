#!/usr/bin/env node
//
// The numbers page, opened for real: does every chart draw, and does the page
// say anything on the console while it does?
//
// The page has no unit test and cannot have one here — it is one HTML file
// with no build step, and what it does is measure the box it is in and put
// SVG in it, which needs a browser with a layout. So this is the check: drive
// a real Chromium at a running server, click through every view, and print
// how many marks each chart drew and every error the page or the browser
// said.
//
// It is not in `make test`. `make test` runs with no network and starts no
// browser; this needs a server that is already up and a Chromium on disk.
//
//   node scripts/metrics-page-check.js <url> <token> [--playwright <path>]
//
//   node scripts/metrics-page-check.js http://127.0.0.1:3839 errata-dev \
//     --playwright /path/to/node_modules/playwright-core
//
// playwright-core is taken from `--playwright`, or from
// ERRATA_PLAYWRIGHT_CORE, or resolved the ordinary way if this tree happens
// to have one. It exits non-zero when a view threw, when the page logged an
// error, or when a chart that had data drew nothing.

"use strict";

const path = require("node:path");

// The views, and what each has to have drawn once it settles. A view is asked
// for by clicking its tab, which is what a person does — the check is that
// the page works, not that its functions do.
const VIEWS = [
  { tab: "tab-tasks", name: "Tasks", wants: ["table"] },
  { tab: "tab-spread", name: "Spread", wants: ["svg", "rect", "circle"] },
  { tab: "tab-trends", name: "Trends", wants: ["svg", "rect", "path"] },
  { tab: "tab-waste", name: "Do-overs", wants: ["svg"] },
  // Uses has three tables that are always there — the credentials read, the
  // words spelled a key at a time, and what each task declared it would reach
  // for against what it did — so a run of this against a server with tasks on
  // it says how many rows each of them had.
  { tab: "tab-uses", name: "Uses", wants: ["svg", "rect", "table"], tables: 3 },
  { tab: "tab-trials", name: "Trials", wants: [] },
  { tab: "tab-compare", name: "Compare", wants: [] },
];

function usage(why) {
  console.error(why);
  console.error("usage: node scripts/metrics-page-check.js <url> <token> " +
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

// chromium is playwright-core's, from wherever it was said to be. It is a
// path argument rather than a dependency because this repository has no
// node_modules and is not going to grow one for a smoke check.
function chromiumFrom(where) {
  if (where) {
    const at = path.resolve(where);
    // eslint-disable-next-line
    return require(at).chromium;
  }
  // eslint-disable-next-line
  return require("playwright-core").chromium;
}

// count is what one chart drew, by tag: the marks, not the frame. A chart
// that drew an axis and nothing else is a chart that drew nothing.
const COUNTING = `(() => {
  const out = [];
  for (const card of document.querySelectorAll(".card")) {
    const head = card.querySelector(".chart-head h3");
    const plot = card.querySelector(".plot");
    if (!plot) continue;
    const svg = plot.querySelector("svg");
    const marks = (tag) => svg
      ? svg.querySelectorAll("g:not(.axis):not(.grid) > " + tag).length : 0;
    out.push({
      chart: head ? head.textContent.trim() : (plot.id || "(unnamed)"),
      id: plot.id || "",
      note: (card.querySelector(".chart-head .n") || {}).textContent || "",
      svg: svg ? 1 : 0,
      rect: marks("rect"), circle: marks("circle"), path: marks("path"),
      empty: !!plot.querySelector(".empty"),
      says: (plot.querySelector(".empty") || {}).textContent || "",
    });
  }
  return {
    charts: out,
    tables: document.querySelectorAll("#view table").length,
    rows: document.querySelectorAll("#view tbody tr").length,
    error: (document.getElementById("error") || {}).textContent || "",
    counts: (document.getElementById("counts") || {}).textContent || "",
    authed: !!(document.getElementById("app") && !document.getElementById("app").hidden),
  };
})()`;

async function main() {
  const { url, token, playwright } = args(process.argv.slice(2));
  const chromium = chromiumFrom(playwright);

  const said = [];
  const browser = await chromium.launch();
  const context = await browser.newContext({ viewport: { width: 1280, height: 900 } });
  // The token is the one the approval page keeps, in the browser this check
  // owns: the page asks the browser for it and never the other way round, so
  // it is put there before the page loads.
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
    await page.goto(url + "/metrics.html", { waitUntil: "networkidle", timeout: 30000 });
    // D3 comes off a CDN and the first fetch of /metrics.json follows it, so
    // the page is given a moment to have finished both before anything is
    // counted.
    await page.waitForFunction("typeof d3 !== 'undefined'", null, { timeout: 20000 })
      .catch(() => said.push("d3 never loaded — the CDN is not reachable from here"));

    for (const view of VIEWS) {
      await page.click("#" + view.tab);
      await page.waitForTimeout(400);
      const seen = await page.evaluate(COUNTING);
      if (!seen.authed) {
        console.error(`\n${view.name}: the page is asking for a token — is ${
          token.slice(0, 3)}… the server's?`);
        failed = true;
        break;
      }
      console.log(`\n${view.name} — ${seen.counts}`);
      if (seen.error) {
        console.log(`  error on the page: ${seen.error}`);
        failed = true;
      }
      if (seen.tables) console.log(`  tables ${seen.tables} · rows ${seen.rows}`);
      for (const chart of seen.charts) {
        const marks = chart.rect + chart.circle + chart.path;
        const line = chart.empty
          ? `nothing drawn — "${chart.note ? chart.note + " · " : ""}${chart.says.trim()}"`
          : `${marks} marks (rect ${chart.rect}, circle ${chart.circle}, ` +
            `path ${chart.path})${chart.note ? " · " + chart.note.trim() : ""}`;
        console.log(`  ${chart.chart}: ${line}`);
        // A chart that drew a frame and no marks and did not say why is the
        // failure this check exists to catch.
        if (!chart.empty && chart.svg && marks === 0) {
          console.log("    ^ an SVG with no marks in it");
          failed = true;
        }
      }
      if (view.wants.includes("table") && !seen.tables) {
        console.log("  ^ this view has no table");
        failed = true;
      }
      // A view that gained a table and did not draw it looks exactly like a
      // view that drew all of them, unless somebody counts.
      if (view.tables && seen.tables < view.tables) {
        console.log(`  ^ this view drew ${seen.tables} tables, and has ${view.tables}`);
        failed = true;
      }
    }

    // And one task opened, which is where the timeline is.
    await page.click("#tab-tasks");
    await page.waitForTimeout(200);
    const row = page.locator("#view tbody tr.click").first();
    if (await row.count()) {
      await row.click();
      await page.waitForTimeout(400);
      const opened = await page.evaluate(COUNTING);
      const timeline = opened.charts.find((c) => /^timeline-/.test(c.id) ||
        /when it ran/i.test(c.chart));
      console.log("\nOne task opened");
      console.log(timeline
        ? `  timeline: ${timeline.empty ? `nothing drawn — "${timeline.says.trim()}"`
          : `${timeline.rect + timeline.path} marks`}`
        : "  no timeline on the opened task");
    } else {
      console.log("\nOne task opened\n  no tasks on this server to open");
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
  // A page that logged an error is a page that is broken even if it drew.
  if (said.some((line) => /page threw|console.error/.test(line))) failed = true;

  console.log(failed ? "\nFAILED" : "\nOK");
  process.exit(failed ? 1 : 0);
}

main().catch((err) => {
  console.error(err && err.stack ? err.stack : String(err));
  console.error("\n(if this is a module-resolution error, pass --playwright " +
    "<path to a playwright-core directory>)");
  process.exit(2);
});
